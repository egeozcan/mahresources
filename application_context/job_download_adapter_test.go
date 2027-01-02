package application_context

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mahresources/auth"
	"mahresources/constants"
	"mahresources/download_queue"
	"mahresources/jobs"
	"mahresources/models"
	"mahresources/models/query_models"
	"mahresources/plugin_system"

	"github.com/spf13/afero"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/jmoiron/sqlx"
	"gorm.io/driver/sqlite"
)

// This file drives the download Kind adapter end to end: a submission that becomes
// a durable Job before anything is dispatched, a transfer that publishes its whole
// lifecycle into that Job through the execution token that owns it, and the control
// surface the Job advertises.
//
// It is driven through the same seam the HTTP layer uses — the context's own
// submission method, a real queue, a real running runtime — because the properties
// worth pinning are about the chain, and a fake at any link would let the test pass
// while a download ran unmirrored.

// newDownloadJobContext builds a context that can run one download from submission
// to a created Resource: the resource tables the library writes, the durable job
// core, a replay keyring so a Job's input can be sealed, a control plane with this
// context's Kinds registered, and a running runtime — which is what adopts a
// submitted transfer and lets it publish.
func newDownloadJobContext(t *testing.T) *MahresourcesContext {
	t.Helper()
	return newJobHarnessContext(t, true)
}

// newJobHarnessContext builds the same context, with the dispatch loop optional.
//
// The loop is what a test needs when it is about work being *run*; a test about what
// happens to work nobody is running — reconciliation, above all — needs the Job to stay
// exactly as it was left, and a running loop would adopt it a tick later and finish it
// first. One harness with one switch, rather than two fixtures that drift.
func newJobHarnessContext(t *testing.T, withRuntime bool) *MahresourcesContext {
	t.Helper()

	dsn := filepath.Join(t.TempDir(), "download-jobs.db")
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("underlying database: %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	t.Cleanup(func() { _ = sqlDB.Close() })

	if err := db.AutoMigrate(
		&models.Resource{}, &models.ResourceVersion{}, &models.ResourceCategory{},
		&models.Series{}, &models.Tag{}, &models.Group{}, &models.Note{}, &models.NoteType{}, &models.TemplateRevision{},
		&models.Category{}, &models.Preview{}, &models.ImageHash{}, &models.GroupRelation{},
		&models.GroupRelationType{}, &models.NoteBlock{}, &models.User{}, &models.LogEntry{},
		&models.PluginKV{}, &models.PluginState{}, &models.RuntimeSetting{}, &models.DownloadHistoryEntry{}, &models.ScheduledDownload{},
		&models.Query{}, &models.SavedMRQLQuery{}, &models.SavedSearch{}, &models.AssistantChat{}, &models.AssistantMessage{}, &models.AssistantAccess{}, &models.AssistantFile{}, &models.AssistantRequest{}, &models.UserSetting{}, &models.Session{}, &models.ApiToken{}, &models.TemplatePartial{}, &models.ResourceSimilarity{},
		&models.PluginSchedule{}, &models.PluginCommandRun{}, &models.PluginCommandImport{}, &models.ResourceReduction{},
		&models.ReductionClusterRow{}, &models.ReductionMemberRow{}, &models.ReductionExtentResource{}, &models.ReductionExtentGroup{}, &models.ReductionExtentRow{}, &models.ReductionSeed{}, &models.ReductionDeletedID{}, &models.ResourceCleanupManifest{}, &models.ReductionMigrationRow{}, &models.ReductionMigration{},
		&models.Job{}, &models.JobResourceReceipt{}, &models.JobEvent{}, &models.JobEventSequence{}, &models.JobLink{},
		&models.JobOutput{}, &models.JobReplayEnvelope{}, &models.JobClaim{},
		&models.JobCapacityLease{}, &models.JobPreference{}, &models.JobPinGuard{},
		&models.JobCommandRequest{}, &models.JobLegacyHandle{}, &models.JobImportCommandFact{},
		&models.JobWriterEpoch{}, &models.JobSourceMapping{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := models.EnsureJobWriterEpoch(db); err != nil {
		t.Fatalf("seed writer epoch: %v", err)
	}
	// A compute is refused until the similarity distance indexes exist.
	if err := models.EnsureSimilarityDistanceIndexes(db); err != nil {
		t.Fatalf("similarity distance indexes: %v", err)
	}

	// One plugin the deferred tests can schedule through: a deferred download
	// always names the plugin that asked for it, and its egress policy is what the
	// transfer runs under, so the dispatch path cannot be exercised without one.
	//
	// A second plugin declares the things the plugin-action Kind runs — an async
	// action, a failing action, an action that starts a child job, and a schedule —
	// because none of that can be exercised through a plugin that declares none.
	// Neither is enabled by the harness: a test says which one it needs, and a
	// disabled plugin must not be reachable by accident.
	pluginDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(pluginDir, downloadTestPlugin), 0o755); err != nil {
		t.Fatalf("mkdir plugin: %v", err)
	}
	pluginSource := `
plugin = { name = "` + downloadTestPlugin + `", version = "1.0", api_version = 1,
           capabilities = { "db:write" },
           network = { "127.0.0.1" } }
function init() end
`
	if err := os.WriteFile(filepath.Join(pluginDir, downloadTestPlugin, "plugin.lua"), []byte(pluginSource), 0o644); err != nil {
		t.Fatalf("write plugin: %v", err)
	}

	if err := os.MkdirAll(filepath.Join(pluginDir, pluginActionTestPlugin), 0o755); err != nil {
		t.Fatalf("mkdir action plugin: %v", err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, pluginActionTestPlugin, "plugin.lua"), []byte(pluginActionTestSource), 0o644); err != nil {
		t.Fatalf("write action plugin: %v", err)
	}

	cfg := &MahresourcesConfig{
		DbType:     constants.DbTypeSqlite,
		PluginPath: pluginDir,
		// An httptest server binds to loopback, which the host fetch policy denies
		// by default — that deny is the point of -allow-private-fetch. A test that
		// fetches from its own server declares it, exactly as a deployment fetching
		// from a LAN service would.
		AllowPrivateFetch: []string{"127.0.0.1", "::1"},
	}
	ctx := NewMahresourcesContext(afero.NewMemMapFs(), db, sqlx.NewDb(sqlDB, "sqlite3"), cfg)
	cleanupMahresourcesTestContext(t, ctx)

	ring, err := jobs.LoadReplayKeyring(jobs.ReplayKeyConfig{Dialect: constants.DbTypeSqlite, Ephemeral: true})
	if err != nil {
		t.Fatalf("build replay keyring: %v", err)
	}
	ctx.SetJobReplayKeyring(ring)

	service := jobs.NewService()
	ctx.SetJobService(service)

	if !withRuntime {
		return ctx
	}
	// 50ms rather than 20ms, for the reason the api_tests harness gives: one claim query
	// per registered Kind per tick against a shared-cache in-memory database, where a
	// reader and a writer of one table can collide in a way the production DSN does not.
	runtime := NewJobRuntime(ctx, service, JobRuntimeConfig{
		Claimant: "download-adapter-test",
		Interval: 50 * time.Millisecond,
	})
	runtime.Start()
	t.Cleanup(runtime.Stop)
	return ctx
}

// downloadTestPlugin is the plugin the deferred tests schedule through.
const downloadTestPlugin = "planner-plugin"

// enableDownloadTestPlugin enables that plugin, which is what makes its network
// policy resolvable: a deferred Job's transfer runs under the policy of the plugin
// that asked for it, and an unresolvable policy is a refusal.
func enableDownloadTestPlugin(t *testing.T, ctx *MahresourcesContext) {
	t.Helper()
	pm := ctx.PluginManager()
	if pm == nil {
		t.Fatal("the download test context has no plugin manager")
	}
	if err := pm.EnablePlugin(downloadTestPlugin); err != nil {
		t.Fatalf("enable %s: %v", downloadTestPlugin, err)
	}
}

// plainContentServer serves one file, so a download has something to fetch.
func plainContentServer(t *testing.T, body string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server
}

// waitForSnapshot polls one Job until cond holds.
func waitForSnapshot(t *testing.T, ctx *MahresourcesContext, jobID string, what string, cond func(jobs.Snapshot) bool) jobs.Snapshot {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	var last jobs.Snapshot
	for time.Now().Before(deadline) {
		snap, err := ctx.JobService().Get(ctx.jobDeps(), jobs.Access{Administrator: true}, jobID)
		if err == nil {
			last = snap
			if cond(snap) {
				return snap
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s; the job is %s/%s", what, last.State, last.Phase)
	return last
}

// TestASubmissionAcceptsADurableJobBeforeDispatchAndRunsItToSuccess is the whole
// dual-publication contract for a fresh download: the Job exists durably with a
// sanitized summary and a sealed input before the transfer is dispatched, the
// transfer publishes into it, and the outcome points at the Resource it created.
func TestASubmissionAcceptsADurableJobBeforeDispatchAndRunsItToSuccess(t *testing.T) {
	ctx := newDownloadJobContext(t)
	server := plainContentServer(t, "canonical download body")
	actor, err := ctx.CreateUser(&UserInput{Username: "download-owner", Password: "password1", Role: models.RoleUser})
	if err != nil {
		t.Fatalf("create download actor: %v", err)
	}

	creator := &query_models.ResourceFromRemoteCreator{
		URL:     server.URL + "/clip.mp4?token=super-secret#frag",
		Headers: map[string]string{"Referer": "https://internal.example/secret-page"},
	}
	submissions := ctx.SubmitRemoteDownloads(creator, &actor.ID, "", "api")
	if len(submissions) != 1 {
		t.Fatalf("%d submissions, want one", len(submissions))
	}
	if submissions[0].Err != nil {
		t.Fatalf("submit: %v", submissions[0].Err)
	}
	if submissions[0].Job == nil {
		t.Fatalf("no queue entry was created")
	}
	canonicalID := submissions[0].CanonicalJobID
	if canonicalID == "" {
		t.Fatalf("the submission created no durable job")
	}
	if submissions[0].Job.CanonicalJobID != canonicalID {
		t.Fatalf("the queue entry names %q, want %q", submissions[0].Job.CanonicalJobID, canonicalID)
	}

	// The Job exists, is sanitized, and is already reachable by the legacy id.
	accepted, err := ctx.GetJob(canonicalID)
	if err != nil {
		t.Fatalf("read the accepted job: %v", err)
	}
	if accepted.Kind != JobKindRemoteDownload || accepted.KindVersion != jobDownloadKindVersion {
		t.Fatalf("the job is %s v%d, want %s v%d", accepted.Kind, accepted.KindVersion,
			JobKindRemoteDownload, jobDownloadKindVersion)
	}
	summary := string(accepted.Summary)
	for _, secret := range []string{"super-secret", "token=", "frag", "internal.example", "Referer"} {
		if strings.Contains(summary, secret) {
			t.Fatalf("the searchable summary leaks %q: %s", secret, summary)
		}
	}
	if !strings.Contains(summary, "127.0.0.1") {
		t.Fatalf("the summary does not name the host it fetches: %s", summary)
	}
	if _, err := ctx.ResolveJobHandle(DownloadHandleNamespace, submissions[0].Job.ID); err != nil {
		t.Fatalf("the legacy id does not resolve to its job: %v", err)
	}

	// And the transfer runs to a success that points at what it created.
	succeeded := waitForSnapshot(t, ctx, canonicalID, "the download to succeed",
		func(snap jobs.Snapshot) bool { return snap.State.Terminal() })
	if succeeded.State != jobs.StateSucceeded {
		t.Fatalf("the download ended %s (%+v)", succeeded.State, succeeded.Failure)
	}
	outputs, err := ctx.GetJobOutputs(canonicalID)
	if err != nil {
		t.Fatalf("outputs: %v", err)
	}
	var resourceID uint
	for _, output := range outputs {
		if output.Key != jobDownloadResourceOutput {
			continue
		}
		var reference struct {
			ResourceID uint `json:"resourceId"`
		}
		if err := json.Unmarshal(output.Reference, &reference); err != nil {
			t.Fatalf("output reference: %v", err)
		}
		resourceID = reference.ResourceID
	}
	if resourceID == 0 {
		t.Fatalf("a succeeded download published no resource output: %+v", outputs)
	}
	var receipt models.JobResourceReceipt
	if err := ctx.db.First(&receipt, "job_id = ?", canonicalID).Error; err != nil {
		t.Fatalf("the queue did not commit the canonical resource receipt: %v", err)
	}
	if receipt.ResourceID != resourceID {
		t.Fatalf("receipt names resource %d, output names %d", receipt.ResourceID, resourceID)
	}
	if receipt.ActorUserID == nil || *receipt.ActorUserID != actor.ID {
		t.Fatalf("receipt actor is %v, want %d; the actor-bound resource creator must keep the canonical capability", receipt.ActorUserID, actor.ID)
	}
	var stored models.Resource
	if err := ctx.db.Where("id = ?", resourceID).First(&stored).Error; err != nil {
		t.Fatalf("the output names resource %d, which does not exist: %v", resourceID, err)
	}
	if !strings.HasPrefix(stored.Name, "clip.mp4") {
		t.Fatalf("created resource is named %q, want the submitted file's name", stored.Name)
	}

	// Progress is a snapshot rather than an event, so it is asserted where it lives —
	// and the timeline is asserted for what it must not contain.
	timeline, err := ctx.GetJobTimeline(canonicalID, 0, 0)
	if err != nil {
		t.Fatalf("timeline: %v", err)
	}
	if len(timeline) == 0 {
		t.Fatalf("the job has no timeline at all")
	}
	for _, event := range timeline {
		if strings.Contains(string(event.Detail), "super-secret") {
			t.Fatalf("a job event leaked the URL's query: %s", event.Detail)
		}
	}
}

func TestARecoveredDownloadJobPublishesAResourceCommittedBeforeQueueAcknowledgement(t *testing.T) {
	ctx := newJobHarnessContext(t, false)
	const body = "durable resource created before the queue stamped its id"
	var fetches atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fetches.Add(1)
		http.Error(w, "expired", http.StatusNotFound)
	}))
	t.Cleanup(server.Close)
	creator := &query_models.ResourceFromRemoteCreator{
		ResourceQueryBase: query_models.ResourceQueryBase{Name: "crash-window.txt"},
		URL:               server.URL + "/crash-window.txt",
	}
	input, err := remoteDownloadInputJSON(creator, "")
	if err != nil {
		t.Fatalf("encode download input: %v", err)
	}
	accepted, err := ctx.JobService().Accept(ctx.jobDeps(), jobs.Acceptance{
		Kind: JobKindRemoteDownload, KindVersion: jobDownloadKindVersion,
		State: jobs.StateQueued, Origin: "api", Title: "crash-window.txt",
		Replay: jobs.ReplayInput{Input: input},
	})
	if err != nil {
		t.Fatalf("accept canonical download: %v", err)
	}

	// Model process death after AddResource commits its transaction and before
	// the queue stamps ResourceID: deliberately discard the only process-local
	// return value, leaving just the transactional receipt.
	created, err := ctx.AddResourceForJob(accepted.ID, nil, newBytesFile([]byte(body)), "crash-window.txt",
		&query_models.ResourceCreator{ResourceQueryBase: query_models.ResourceQueryBase{Name: "crash-window.txt"}})
	if err != nil {
		t.Fatalf("commit resource before simulated crash: %v", err)
	}
	resourceID := created.ID
	created = nil

	_, claimed, err := ctx.JobService().Claim(context.Background(), ctx.jobDeps(), jobs.ClaimRequest{
		Kind: JobKindRemoteDownload, KindVersion: jobDownloadKindVersion, JobID: accepted.ID,
		Claimant: goneRuntimeIdentityForTest(), Lease: 20 * time.Millisecond,
	})
	if err != nil || !claimed {
		t.Fatalf("claim before simulated process loss: claimed=%v err=%v", claimed, err)
	}
	if err := ctx.db.Model(&models.JobClaim{}).Where("job_id = ?", accepted.ID).
		UpdateColumn("lease_expires_at", time.Now().UTC().Add(-time.Hour)).Error; err != nil {
		t.Fatalf("expire crashed execution claim: %v", err)
	}
	// Resource.Hash describes its current version and may change after an
	// upload; the Job receipt still identifies the Resource created by this
	// execution and remains authoritative for outcome recovery.
	if err := ctx.db.Model(&models.Resource{}).Where("id = ?", resourceID).Update("hash", "a-later-version-hash").Error; err != nil {
		t.Fatalf("change current Resource hash: %v", err)
	}

	// A fresh runtime sees no queue entry in memory. Reconciliation proves the
	// previous process gone and publishes the Resource from its receipt, so it
	// never replays the now-expired URL.
	restarted := NewJobRuntime(ctx, ctx.JobService(), JobRuntimeConfig{
		Claimant: "download-recovery-runtime", GlobalCapacity: 4,
	})
	t.Cleanup(restarted.Stop)
	report, err := ctx.JobService().ReconcileExpired(context.Background(), ctx.jobDeps(), "download-recovery-runtime", 32)
	if err != nil {
		t.Fatalf("reconcile crashed download: %v", err)
	}
	if len(report.Outcomes) != 1 || report.Outcomes[0].JobID != accepted.ID || report.Outcomes[0].Decision != jobs.ReconcileSucceed {
		t.Fatalf("crashed download reconciliation = %+v, want the Job succeeded from its receipt", report)
	}
	if got := fetches.Load(); got != 0 {
		t.Fatalf("recovery fetched the expired URL %d times, want no fetch", got)
	}
	succeeded := waitForSnapshot(t, ctx, accepted.ID, "the replayed download to publish its resource", func(s jobs.Snapshot) bool {
		return s.State.Terminal()
	})
	if succeeded.State != jobs.StateSucceeded {
		t.Fatalf("replayed download ended %s (%+v)", succeeded.State, succeeded.Failure)
	}
	outputs, err := ctx.GetJobOutputs(accepted.ID)
	if err != nil {
		t.Fatalf("read replayed outputs: %v", err)
	}
	var outputResourceID uint
	for _, output := range outputs {
		if output.Key != jobDownloadResourceOutput {
			continue
		}
		var reference struct {
			ResourceID uint `json:"resourceId"`
		}
		if err := json.Unmarshal(output.Reference, &reference); err != nil {
			t.Fatalf("decode replayed resource output: %v", err)
		}
		outputResourceID = reference.ResourceID
	}
	if outputResourceID != resourceID {
		t.Fatalf("replayed Job output names resource %d, want committed resource %d", outputResourceID, resourceID)
	}
	var receipt models.JobResourceReceipt
	if err := ctx.db.First(&receipt, "job_id = ?", accepted.ID).Error; err != nil {
		t.Fatalf("read replayed receipt: %v", err)
	}
	var resources int64
	if err := ctx.db.Model(&models.Resource{}).Where("id = ?", receipt.ResourceID).Count(&resources).Error; err != nil {
		t.Fatalf("count replayed resources: %v", err)
	}
	if resources != 1 {
		t.Fatalf("the replay left %d resources for the same payload, want 1", resources)
	}
}

// TestAMultiURLSubmissionAcceptsEachURLIndependently proves the per-URL shape: one
// refused line does not take the accepted ones with it, and the refusal is reported
// against its own URL.
func TestAMultiURLSubmissionAcceptsEachURLIndependently(t *testing.T) {
	ctx := newDownloadJobContext(t)
	server := plainContentServer(t, "multi body")

	creator := &query_models.ResourceFromRemoteCreator{
		URL: server.URL + "/one.txt\n\n" + server.URL + "/two.txt",
	}
	submissions := ctx.SubmitRemoteDownloads(creator, nil, "", "api")
	if len(submissions) != 2 {
		t.Fatalf("%d submissions, want one per non-empty URL", len(submissions))
	}
	for i, submission := range submissions {
		if submission.Err != nil {
			t.Fatalf("URL %d was refused: %v", i, submission.Err)
		}
		if submission.CanonicalJobID == "" {
			t.Fatalf("URL %d created no durable job", i)
		}
	}

	labels := map[string]bool{}
	for _, submission := range submissions {
		labels[submission.URL] = true
	}
	if !labels[server.URL+"/one.txt"] || !labels[server.URL+"/two.txt"] {
		t.Fatalf("the submissions name %v, want both URLs", labels)
	}

	// A submission the queue refuses is reported for its own URL, and the Job that
	// was accepted for it does not linger claiming work nothing will dispatch.
	refused := ctx.submitRemoteDownload(&query_models.ResourceFromRemoteCreator{
		URL: server.URL + "/three.txt",
		Headers: map[string]string{
			"Content-Length": "12",
		},
	}, nil, "", "api")
	if refused.Err == nil {
		t.Fatalf("a refused header was accepted")
	}
	if refused.CanonicalJobID == "" {
		t.Fatalf("the refusal left no durable record to inspect")
	}
	failed := waitForSnapshot(t, ctx, refused.CanonicalJobID, "the refused submission to be recorded",
		func(snap jobs.Snapshot) bool { return snap.State.Terminal() })
	if failed.State != jobs.StateFailed || failed.Failure == nil || failed.Failure.Code != "submission-refused" {
		t.Fatalf("the refused submission was left as %s (%+v)", failed.State, failed.Failure)
	}
}

// TestAPauseIsPausedAndResumedThroughTheCanonicalSurface pins what a person's pause
// of a download is: the Job offers Pause while the transfer runs, the executor
// confirms the hold and the Job is `paused`, not blocked, since nothing is wrong with
// it and nobody but the person who paused it has to act. Its row says what Resume
// does, because this queue keeps no partial bytes: Resume starts the transfer again.
func TestAPauseIsPausedAndResumedThroughTheCanonicalSurface(t *testing.T) {
	ctx := newDownloadJobContext(t)

	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
		_, _ = w.Write([]byte("slow body"))
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(release) })

	submissions := ctx.SubmitRemoteDownloads(&query_models.ResourceFromRemoteCreator{
		URL: server.URL + "/slow.bin",
	}, nil, "", "api")
	if len(submissions) != 1 || submissions[0].Err != nil {
		t.Fatalf("submit: %+v", submissions)
	}
	jobID := submissions[0].CanonicalJobID

	running := waitForSnapshot(t, ctx, jobID, "the transfer to start",
		func(snap jobs.Snapshot) bool { return snap.State == jobs.StateRunning })

	commands, err := ctx.AdvertisedJobCommands(context.Background(), jobID)
	if err != nil {
		t.Fatalf("advertised commands: %v", err)
	}
	if !hasCommand(commands, jobs.CommandPause) {
		t.Fatalf("a running download offers no pause: %+v", commands)
	}
	for _, command := range commands {
		if command.Key == jobs.CommandPause && !strings.Contains(command.Confirmation, "Resume starts it again from the beginning") {
			t.Fatalf("Pause does not say what Resume will do before it is used: %q", command.Confirmation)
		}
	}
	if hasCommand(commands, jobs.CommandResume) {
		t.Fatalf("a running download offers resume: %+v", commands)
	}

	result, err := ctx.ExecuteJobCommand(context.Background(), jobs.CommandRequest{
		JobID: jobID, Key: jobs.CommandPause, IdempotencyKey: "pause-1", ExpectedVersion: running.Version,
	})
	if err != nil {
		t.Fatalf("pause: %v", err)
	}
	if result.Status != jobs.CommandStatusSucceeded || result.Code != jobs.CommandCodeApplied || result.Message != jobDownloadPausedMessage {
		t.Fatalf("pause answered %s/%s: %s, want it applied and saying what Resume does", result.Status, result.Code, result.Message)
	}
	held := waitForSnapshot(t, ctx, jobID, "the pause to be confirmed",
		func(snap jobs.Snapshot) bool { return snap.State != jobs.StateRunning })
	if held.State != jobs.StatePaused {
		t.Fatalf("a paused download is %s/%s, want paused", held.State, held.Phase)
	}
	if held.ControlIntent != "" {
		t.Fatalf("the confirmed pause left the control intent %q outstanding", held.ControlIntent)
	}
	if held.Progress.Message != jobDownloadPausedMessage {
		t.Fatalf("the paused row says %q, want it to say what Resume does", held.Progress.Message)
	}
	if entry, found := ctx.DownloadManager().GetJobByCanonicalJobID(jobID); !found || entry.GetStatus() != download_queue.JobStatusPaused {
		t.Fatalf("the executor did not hold the transfer: %v", entry)
	}

	commands, err = ctx.AdvertisedJobCommands(context.Background(), jobID)
	if err != nil {
		t.Fatalf("advertised commands after the pause: %v", err)
	}
	if !hasCommand(commands, jobs.CommandResume) || hasCommand(commands, jobs.CommandPause) {
		t.Fatalf("a paused download offers %+v, want resume and no pause", commands)
	}

	result, err = ctx.ExecuteJobCommand(context.Background(), jobs.CommandRequest{
		JobID: jobID, Key: jobs.CommandResume, IdempotencyKey: "resume-1", ExpectedVersion: held.Version,
	})
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	if result.Status != jobs.CommandStatusSucceeded {
		t.Fatalf("resume answered %s/%s: %s", result.Status, result.Code, result.Message)
	}
	waitForSnapshot(t, ctx, jobID, "the resumed transfer to run again",
		func(snap jobs.Snapshot) bool { return snap.State == jobs.StateRunning })
}

// TestALegacyPauseIsPaused is the compatibility route's side of the same rule: the
// queue's own pause is confirmed by the executor, so the Job it mirrors into is
// paused, and a legacy reader still reads the status it always did.
func TestALegacyPauseIsPaused(t *testing.T) {
	ctx := newDownloadJobContext(t)
	server, _, _ := heldTransferServer(t)
	submissions := ctx.SubmitRemoteDownloads(&query_models.ResourceFromRemoteCreator{URL: server.URL + "/legacy-pause.bin"}, nil, "", "api")
	if len(submissions) != 1 || submissions[0].Err != nil || submissions[0].Job == nil {
		t.Fatalf("submit: %+v", submissions)
	}
	jobID := submissions[0].CanonicalJobID
	waitForSnapshot(t, ctx, jobID, "the transfer to start",
		func(snap jobs.Snapshot) bool { return snap.State == jobs.StateRunning })

	if err := ctx.DownloadManager().Pause(submissions[0].Row.ID); err != nil {
		t.Fatalf("pause: %v", err)
	}
	held := waitForSnapshot(t, ctx, jobID, "the hold to be mirrored",
		func(snap jobs.Snapshot) bool { return snap.State != jobs.StateRunning })
	if held.State != jobs.StatePaused || held.Phase != "" {
		t.Fatalf("a download paused through the queue is %s/%s, want paused", held.State, held.Phase)
	}
	if status := downloadStatusFromState(held.State); status != download_queue.JobStatusPaused {
		t.Fatalf("the legacy status of a paused Job is %s, want paused", status)
	}
}

// TestAPauseAfterACancellationWonEndsTheJobCancelled: a cancellation already
// recorded against the Job owns its outcome, so a hold the queue confirms after
// it ends the Job cancelled rather than leaving it paused behind a Resume the
// cancellation refuses.
func TestAPauseAfterACancellationWonEndsTheJobCancelled(t *testing.T) {
	ctx := newDownloadJobContext(t)
	server, _, _ := heldTransferServer(t)
	submissions := ctx.SubmitRemoteDownloads(&query_models.ResourceFromRemoteCreator{URL: server.URL + "/cancel-then-pause.bin"}, nil, "", "api")
	if len(submissions) != 1 || submissions[0].Err != nil || submissions[0].Job == nil {
		t.Fatalf("submit: %+v", submissions)
	}
	jobID := submissions[0].CanonicalJobID
	waitForSnapshot(t, ctx, jobID, "the transfer to start",
		func(snap jobs.Snapshot) bool { return snap.State == jobs.StateRunning })
	if err := ctx.db.Model(&models.Job{}).Where("id = ?", jobID).
		Update("control_intent", jobs.ControlIntentCancel).Error; err != nil {
		t.Fatalf("record the cancellation: %v", err)
	}
	if err := ctx.DownloadManager().Pause(submissions[0].Row.ID); err != nil {
		t.Fatalf("pause: %v", err)
	}
	ended := waitForSnapshot(t, ctx, jobID, "the Job to end",
		func(snap jobs.Snapshot) bool { return snap.State != jobs.StateRunning })
	if ended.State != jobs.StateCancelled {
		t.Fatalf("a hold confirmed after a cancellation won left the Job %s, want cancelled", ended.State)
	}
}

// TestAPauseAskedOfAnotherProcessIsDeliveredToTheTransfer is the pause half of a
// control intent crossing processes: the process that receives the command has no
// transfer to hold, so it records the request, and the process fetching the file
// holds it when it next reads the Job.
func TestAPauseAskedOfAnotherProcessIsDeliveredToTheTransfer(t *testing.T) {
	first := newJobHarnessContext(t, true)
	key := sharedReplayKey(t)
	holdJobReplayKey(t, first, key)
	other, _ := newSecondProcessJobContext(t, first, key)

	server, _, _ := heldTransferServer(t)
	submissions := first.SubmitRemoteDownloads(&query_models.ResourceFromRemoteCreator{URL: server.URL + "/elsewhere.bin"}, nil, "", "api")
	if len(submissions) != 1 || submissions[0].Err != nil || submissions[0].Job == nil {
		t.Fatalf("submit: %+v", submissions)
	}
	jobID := submissions[0].CanonicalJobID
	running := waitForSnapshot(t, first, jobID, "the transfer to start",
		func(snap jobs.Snapshot) bool { return snap.State == jobs.StateRunning })

	result, err := other.ExecuteJobCommand(context.Background(), jobs.CommandRequest{
		JobID: jobID, Key: jobs.CommandPause, IdempotencyKey: "pause-elsewhere", ExpectedVersion: running.Version,
	})
	if err != nil {
		t.Fatalf("pause from the other process: %v", err)
	}
	if result.Status != jobs.CommandStatusSucceeded || result.Code != jobs.CommandCodeRequested ||
		result.Message != jobDownloadPauseRequestedMessage {
		t.Fatalf("the other process answered %s/%s: %s, want the pause requested", result.Status, result.Code, result.Message)
	}
	if requested := jobSnapshot(t, other.JobService(), other, jobID); requested.State != jobs.StateRunning && requested.State != jobs.StatePaused {
		t.Fatalf("a requested pause left the Job %s", requested.State)
	}
	held := waitForSnapshot(t, first, jobID, "the owning process to hold the transfer",
		func(snap jobs.Snapshot) bool { return snap.State != jobs.StateRunning })
	if held.State != jobs.StatePaused {
		t.Fatalf("the paused download is %s/%s, want paused", held.State, held.Phase)
	}
	if entry, found := first.DownloadManager().GetJobByCanonicalJobID(jobID); !found || entry.GetStatus() != download_queue.JobStatusPaused {
		t.Fatalf("the owning process did not hold the transfer: %v", entry)
	}
}

// hasCommand reports whether one advertised set contains a key.
func hasCommand(commands []jobs.Command, key string) bool {
	for _, command := range commands {
		if command.Key == key {
			return true
		}
	}
	return false
}

// TestADownloadClassifiesItsFailureWithoutCarryingTheURL: the Job records why the
// transfer failed, because that is the one thing the person reading the Jobs
// drawer needs. An HTTP status's error names no URL, so what this pins is the
// reason and the classification; its URL assertions guard against the URL
// arriving some other way. TestARefusedConnectionSaysSoWithoutItsURL is the
// failure whose own text names the URL, and the one that shows it is kept out.
func TestADownloadClassifiesItsFailureWithoutCarryingTheURL(t *testing.T) {
	ctx := newDownloadJobContext(t)
	// A server that fails every request: the transfer fails for a reason only the
	// queue can explain, and that explanation has to reach the Job.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no", http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)

	secret := server.URL + "/secret-path.bin?signature=do-not-store"
	submissions := ctx.SubmitRemoteDownloads(&query_models.ResourceFromRemoteCreator{URL: secret}, nil, "", "api")
	if len(submissions) != 1 || submissions[0].Err != nil {
		t.Fatalf("submit: %+v", submissions)
	}
	failed := waitForSnapshot(t, ctx, submissions[0].CanonicalJobID, "the download to fail",
		func(snap jobs.Snapshot) bool { return snap.State.Terminal() })
	if failed.State != jobs.StateFailed {
		t.Fatalf("the failed transfer ended %s", failed.State)
	}
	if failed.Failure == nil || failed.Failure.Code == "" || failed.Failure.Class == "" {
		t.Fatalf("the failure is not classified: %+v", failed.Failure)
	}
	if strings.Contains(failed.Failure.Message, "signature") || strings.Contains(failed.Failure.Message, "secret-path") {
		t.Fatalf("the failure message carries the URL: %q", failed.Failure.Message)
	}
	if !strings.Contains(failed.Failure.Message, "HTTP 500") {
		t.Fatalf("the failure message does not say why the download failed: %q", failed.Failure.Message)
	}
	timeline, err := ctx.GetJobTimeline(submissions[0].CanonicalJobID, 0, 0)
	if err != nil {
		t.Fatalf("timeline: %v", err)
	}
	for _, event := range timeline {
		if strings.Contains(string(event.Detail), "signature") {
			t.Fatalf("an event carries the URL's query: %s", event.Detail)
		}
	}
}

// TestARefusedConnectionSaysSoWithoutItsURL is the failure whose own text names
// the URL: net/http reports a refused connection as `Get "<url>": dial tcp …`. The
// Job gets the reason and the legacy entry keeps the text it always had.
func TestARefusedConnectionSaysSoWithoutItsURL(t *testing.T) {
	ctx := newDownloadJobContext(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedPort := listener.Addr().String()
	_ = listener.Close()

	secret := "http://" + closedPort + "/secret-path.bin?signature=do-not-store"
	submissions := ctx.SubmitRemoteDownloads(&query_models.ResourceFromRemoteCreator{URL: secret}, nil, "", "api")
	if len(submissions) != 1 || submissions[0].Err != nil {
		t.Fatalf("submit: %+v", submissions)
	}
	failed := waitForSnapshot(t, ctx, submissions[0].CanonicalJobID, "the download to fail",
		func(snap jobs.Snapshot) bool { return snap.State.Terminal() })
	if failed.State != jobs.StateFailed || failed.Failure == nil {
		t.Fatalf("the refused transfer ended %s (%+v)", failed.State, failed.Failure)
	}
	message := failed.Failure.Message
	if !strings.Contains(message, "connection refused") {
		t.Fatalf("the failure message does not say why the download failed: %q", message)
	}
	if strings.Contains(message, "signature") || strings.Contains(message, "secret-path") {
		t.Fatalf("the failure message carries the URL: %q", message)
	}

	entry, found := ctx.downloadManager.GetJobByCanonicalJobID(submissions[0].CanonicalJobID)
	if !found {
		t.Fatal("the queue entry is gone")
	}
	if !strings.Contains(entry.GetError(), "secret-path") {
		t.Fatalf("the legacy entry lost the error's own text: %q", entry.GetError())
	}
}

// TestADuplicateDownloadIsAConflictThatPointsAtTheResourceItCollidedWith: bytes
// the library already holds are not an internal fault, and the person reading the
// failure needs the resource that holds them, not only its number in a sentence.
// The Job is classed a conflict and publishes that resource as an output, which
// the Job page renders as a link that re-checks the viewer may open it.
func TestADuplicateDownloadIsAConflictThatPointsAtTheResourceItCollidedWith(t *testing.T) {
	ctx := newDownloadJobContext(t)
	server := plainContentServer(t, "the same bytes twice")

	var jobIDs []string
	for i := 0; i < 2; i++ {
		submissions := ctx.SubmitRemoteDownloads(&query_models.ResourceFromRemoteCreator{
			URL: server.URL + "/clip-" + strconv.Itoa(i) + ".mp4",
		}, nil, "", "api")
		if len(submissions) != 1 || submissions[0].Err != nil {
			t.Fatalf("submit %d: %+v", i, submissions)
		}
		waitForSnapshot(t, ctx, submissions[0].CanonicalJobID, "the download to finish",
			func(snap jobs.Snapshot) bool { return snap.State.Terminal() })
		jobIDs = append(jobIDs, submissions[0].CanonicalJobID)
	}

	firstOutputs, err := ctx.GetJobOutputs(jobIDs[0])
	if err != nil {
		t.Fatalf("outputs of the first download: %v", err)
	}
	original := outputResourceID(t, firstOutputs, jobDownloadResourceOutput)
	if original == 0 {
		t.Fatalf("the first download created nothing: %+v", firstOutputs)
	}

	duplicate, err := ctx.GetJob(jobIDs[1])
	if err != nil {
		t.Fatalf("read the duplicate: %v", err)
	}
	if duplicate.State != jobs.StateFailed || duplicate.Failure == nil {
		t.Fatalf("the duplicate ended %s (%+v)", duplicate.State, duplicate.Failure)
	}
	if duplicate.Failure.Class != jobs.FailureClassConflict || duplicate.Failure.Code != "resource-exists" {
		t.Fatalf("the duplicate is classed %q/%q, want %q/%q", duplicate.Failure.Code, duplicate.Failure.Class,
			"resource-exists", jobs.FailureClassConflict)
	}
	if !strings.Contains(duplicate.Failure.Message, "already exists") {
		t.Fatalf("the failure does not say why: %q", duplicate.Failure.Message)
	}

	outputs, err := ctx.GetJobOutputs(jobIDs[1])
	if err != nil {
		t.Fatalf("outputs of the duplicate: %v", err)
	}
	if got := outputResourceID(t, outputs, JobDownloadExistingResourceOutput); got != original {
		t.Fatalf("the duplicate points at resource %d, want %d: %+v", got, original, outputs)
	}
	if got := outputResourceID(t, outputs, jobDownloadResourceOutput); got != 0 {
		t.Fatalf("a failed download claims to have created resource %d", got)
	}
	for _, output := range outputs {
		if output.Required {
			t.Fatalf("the existing resource is published as required: %+v", output)
		}
	}
}

// TestARefusedLinkPublicationDoesNotEndTheDuplicateWithoutIt: a terminal Job takes
// no more outputs, so a duplicate that ended while the link's write was refused
// would never get the link. The refusal holds the outcome back, and the retried
// publication ends the Job with both.
func TestARefusedLinkPublicationDoesNotEndTheDuplicateWithoutIt(t *testing.T) {
	ctx := newDownloadJobContext(t)
	server := plainContentServer(t, "the same bytes, the link refused once")

	first := ctx.SubmitRemoteDownloads(&query_models.ResourceFromRemoteCreator{URL: server.URL + "/a.bin"}, nil, "", "api")
	if len(first) != 1 || first[0].Err != nil {
		t.Fatalf("submit the first: %+v", first)
	}
	waitForSnapshot(t, ctx, first[0].CanonicalJobID, "the first download to finish",
		func(snap jobs.Snapshot) bool { return snap.State.Terminal() })

	ctx.jobFaults = &jobDurabilityFaults{}
	ctx.jobFaults.failOutputPublication.Store(true)
	second := ctx.SubmitRemoteDownloads(&query_models.ResourceFromRemoteCreator{URL: server.URL + "/b.bin"}, nil, "", "api")
	if len(second) != 1 || second[0].Err != nil {
		t.Fatalf("submit the duplicate: %+v", second)
	}
	waitForQueueEntryTerminal(t, ctx, second[0].Job.ID)

	// The queue stamps its own terminal state before the outcome is published, so
	// the wait above does not mean a publication was attempted. Only a counted
	// refusal does, and without one this test would pass having refused nothing.
	deadline := time.Now().Add(15 * time.Second)
	for ctx.jobFaults.outputPublicationsRefused.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the link's publication was never attempted")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if snap := jobSnapshot(t, ctx.JobService(), ctx, second[0].CanonicalJobID); snap.State.Terminal() {
		t.Fatalf("the duplicate ended %s while its link could not be published (%+v)", snap.State, snap.Failure)
	}

	ctx.jobFaults.failOutputPublication.Store(false)
	failed := waitForSnapshot(t, ctx, second[0].CanonicalJobID, "the duplicate to end",
		func(snap jobs.Snapshot) bool { return snap.State.Terminal() })
	if failed.State != jobs.StateFailed || failed.Failure == nil || failed.Failure.Class != jobs.FailureClassConflict {
		t.Fatalf("the duplicate ended %s (%+v)", failed.State, failed.Failure)
	}
	outputs, err := ctx.GetJobOutputs(failed.ID)
	if err != nil {
		t.Fatalf("outputs: %v", err)
	}
	if outputResourceID(t, outputs, JobDownloadExistingResourceOutput) == 0 {
		t.Fatalf("the duplicate ended without its link: %+v", outputs)
	}
}

// TestTheCollisionLinkIsOfferedOnlyWithTheFailureItBelongsTo: an output cannot be
// withdrawn, so a download whose claim expired after the link was published is
// replayed with it still attached, and the replay may fail differently or succeed.
// The link is then hidden from the listing the Job page reads and refused when
// opened: it says what the collision was about, and the Job no longer reports a
// collision. Driven through both public paths on a persisted Job, since the
// policy is only as good as the two places that must consult it.
func TestTheCollisionLinkIsOfferedOnlyWithTheFailureItBelongsTo(t *testing.T) {
	ctx := newDownloadJobContext(t)
	server := plainContentServer(t, "the same bytes, then a replay")
	var jobIDs []string
	for _, name := range []string{"a.bin", "b.bin"} {
		submissions := ctx.SubmitRemoteDownloads(&query_models.ResourceFromRemoteCreator{URL: server.URL + "/" + name}, nil, "", "api")
		if len(submissions) != 1 || submissions[0].Err != nil {
			t.Fatalf("submit %s: %+v", name, submissions)
		}
		waitForSnapshot(t, ctx, submissions[0].CanonicalJobID, "the download to finish",
			func(snap jobs.Snapshot) bool { return snap.State.Terminal() })
		jobIDs = append(jobIDs, submissions[0].CanonicalJobID)
	}
	duplicateID := jobIDs[1]
	admin := ctx.WithPrincipal(&auth.Principal{UserID: 1, Role: models.RoleAdmin})

	listed := func() bool {
		t.Helper()
		outputs, err := admin.GetOpenableJobOutputs(duplicateID)
		if err != nil {
			t.Fatalf("list the outputs: %v", err)
		}
		_, found := findJobOutput(outputs, JobDownloadExistingResourceOutput)
		return found
	}
	open := func() error {
		_, err := admin.OpenJobOutput(context.Background(), duplicateID, JobDownloadExistingResourceOutput)
		return err
	}

	if !listed() {
		t.Fatal("the collision's own failure does not list its link")
	}
	content, err := admin.OpenJobOutput(context.Background(), duplicateID, JobDownloadExistingResourceOutput)
	if err != nil || !strings.HasPrefix(content.Location, "/resource?id=") {
		t.Fatalf("the collision's own failure did not open its link: %+v, %v", content, err)
	}

	// What a replay leaves behind: the same output, under an outcome that is no
	// longer the collision.
	for _, outcome := range []map[string]any{
		{"state": string(jobs.StateFailed), "failure_code": "download-failed", "failure_class": jobs.FailureClassInternal},
		{"state": string(jobs.StateSucceeded), "failure_code": "", "failure_class": "", "failure_message": ""},
	} {
		if err := ctx.db.Model(&models.Job{}).Where("id = ?", duplicateID).Updates(outcome).Error; err != nil {
			t.Fatalf("rewrite the outcome: %v", err)
		}
		if listed() {
			t.Fatalf("a Job now %v still lists the collision's link", outcome)
		}
		if err := open(); !errors.Is(err, ErrJobOutputForbidden) {
			t.Fatalf("a Job now %v still opens the collision's link: %v", outcome, err)
		}
	}

	firstOutputs, err := admin.GetOpenableJobOutputs(jobIDs[0])
	if err != nil {
		t.Fatalf("list the first download's outputs: %v", err)
	}
	if _, found := findJobOutput(firstOutputs, jobDownloadResourceOutput); !found {
		t.Fatalf("the created resource is no longer listed: %+v", firstOutputs)
	}
}

// outputResourceID is the resource an entity output names, or zero when the Job
// published no output under that key.
func outputResourceID(t *testing.T, outputs []jobs.Output, key string) uint {
	t.Helper()
	for _, output := range outputs {
		if output.Key != key {
			continue
		}
		var reference struct {
			ResourceID uint `json:"resourceId"`
		}
		if err := json.Unmarshal(output.Reference, &reference); err != nil {
			t.Fatalf("output %q reference: %v", key, err)
		}
		return reference.ResourceID
	}
	return 0
}

// TestTheLegacyQueueStillRunsWithoutAControlPlane is the compatibility half: a
// context whose deployment installed no control plane submits exactly as it did
// before, and nothing is mirrored.
func TestTheLegacyQueueStillRunsWithoutAControlPlane(t *testing.T) {
	ctx := newDownloadJobContext(t)
	ctx.SetJobService(nil)

	server := plainContentServer(t, "legacy body")
	submissions := ctx.SubmitRemoteDownloads(&query_models.ResourceFromRemoteCreator{
		URL: server.URL + "/plain.txt",
	}, nil, "", "api")
	if len(submissions) != 1 || submissions[0].Err != nil {
		t.Fatalf("submit: %+v", submissions)
	}
	if submissions[0].CanonicalJobID != "" {
		t.Fatalf("a deployment with no control plane reported canonical job %q", submissions[0].CanonicalJobID)
	}
	entry := submissions[0].Job
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if snap := entry.Snapshot(); snap.Status == download_queue.JobStatusCompleted {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("the legacy transfer never completed: %s", entry.GetStatus())
}

// TestADeferredDownloadIsAcceptedAsAScheduledJob pins the deferred half of the
// contract: one-off deferred work names one concrete execution, so it is a
// `scheduled` Job immediately rather than a definition that materializes later —
// and the row the plugin management surfaces list is its handle.
func TestADeferredDownloadIsAcceptedAsAScheduledJob(t *testing.T) {
	ctx := newDownloadJobContext(t)

	actor, err := ctx.CreateUser(&UserInput{Username: "planner", Password: "password1", Role: models.RoleUser})
	if err != nil {
		t.Fatalf("create the acting user: %v", err)
	}

	due := time.Now().Add(2 * time.Hour).UTC().Truncate(time.Second)
	row, err := ctx.CreateScheduledDownload(downloadTestPlugin, actor.ID,
		&query_models.ResourceFromRemoteCreator{URL: "https://example.invalid/later.bin"}, due)
	if err != nil {
		t.Fatalf("create the deferred download: %v", err)
	}

	job, err := ctx.ResolveJobHandle(ScheduledDownloadHandleNamespace, strconv.FormatUint(uint64(row.ID), 10))
	if err != nil {
		t.Fatalf("resolve the row's handle: %v", err)
	}
	if job.Kind != JobKindDeferredDownload {
		t.Fatalf("the deferred job is %s, want %s", job.Kind, JobKindDeferredDownload)
	}
	if job.State != jobs.StateScheduled {
		t.Fatalf("the deferred job is %s, want scheduled", job.State)
	}
	if job.ScheduledFor == nil || !job.ScheduledFor.Equal(due) {
		t.Fatalf("the deferred job is scheduled for %v, want %v", job.ScheduledFor, due)
	}
	if job.OwnerUserID == nil || *job.OwnerUserID != actor.ID {
		t.Fatalf("the deferred job's owner is %v, want %d", job.OwnerUserID, actor.ID)
	}
	if job.ActorUserID == nil || *job.ActorUserID != actor.ID {
		t.Fatalf("the deferred job's actor is %v, want %d", job.ActorUserID, actor.ID)
	}

	// Nothing has been dispatched, and the queue knows nothing about it: a
	// deferred download is durable work that has not started, not a queued
	// transfer waiting for a worker.
	if entries := ctx.DownloadManager().GetJobs(); len(entries) != 0 {
		t.Fatalf("%d queue entries exist for work that is not due yet", len(entries))
	}
}

// TestDueDeferredWorkRunsAsTheSameJob is the "no second execution" property: the
// Job accepted for the future is the Job that runs, and its due time is what makes
// it claimable.
// TestMaterializingADeferredJobThatMovedMeanwhileIsNotAFailure pins the race the
// due sweep loses to the dispatch loop: it reads the Job as scheduled, the loop
// promotes it, and the sweep's own conditional transition then conflicts. The
// Job is materialized either way, which is what the function's contract says of
// a Job no longer scheduled, so the answer is success and not an error. An error
// here marks the scheduled row failed while the download it asked for runs.
//
// The interleave is injected, not left to timing: a callback on the sweep's read
// of the Job commits the loop's promotion right after it, through the service,
// on its own connection and transaction — as the loop's would be. (Injecting it
// inside the sweep's own transition shares that transaction's rollback, which
// no real race does.)
func TestMaterializingADeferredJobThatMovedMeanwhileIsNotAFailure(t *testing.T) {
	ctx := newJobHarnessContext(t, false)
	enableDownloadTestPlugin(t, ctx)
	actor, err := ctx.CreateUser(&UserInput{Username: "planner-race", Password: "password1", Role: models.RoleUser})
	if err != nil {
		t.Fatalf("create the acting user: %v", err)
	}
	row, err := ctx.CreateScheduledDownload(downloadTestPlugin, actor.ID,
		&query_models.ResourceFromRemoteCreator{URL: "http://example.invalid/later.txt"},
		time.Now().Add(-time.Second))
	if err != nil {
		t.Fatalf("create the deferred download: %v", err)
	}
	accepted, err := ctx.ResolveJobHandle(ScheduledDownloadHandleNamespace, strconv.FormatUint(uint64(row.ID), 10))
	if err != nil {
		t.Fatalf("resolve the row's handle: %v", err)
	}

	var promoted atomic.Bool
	var promoteErr error
	callbackName := "test:promote-after-materialize-read:" + accepted.ID
	if err := ctx.db.Callback().Query().After("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement.Table != "jobs" || tx.Error != nil || !promoted.CompareAndSwap(false, true) {
			return
		}
		current, err := ctx.JobService().Get(ctx.jobDeps(), jobs.Access{Administrator: true}, accepted.ID)
		if err == nil {
			_, err = ctx.JobService().Transition(ctx.jobDeps(), jobs.Transition{
				JobID: accepted.ID, ExpectedVersion: current.Version, To: jobs.StateQueued,
			})
		}
		promoteErr = err
	}); err != nil {
		t.Fatalf("register the promotion callback: %v", err)
	}
	t.Cleanup(func() { _ = ctx.db.Callback().Query().Remove(callbackName) })

	jobID, materialized, err := ctx.materializeDeferredDownloadJob(row.ID)
	if !promoted.Load() || promoteErr != nil {
		t.Fatalf("setup: the concurrent promotion did not land (%v), so no race was exercised", promoteErr)
	}
	if err != nil || !materialized || jobID != accepted.ID {
		t.Fatalf("materialize after a concurrent promotion = (%q, %v, %v), want (%s, true, nil)", jobID, materialized, err, accepted.ID)
	}
}

func TestDueDeferredWorkRunsAsTheSameJob(t *testing.T) {
	ctx := newDownloadJobContext(t)
	server := plainContentServer(t, "deferred body")

	enableDownloadTestPlugin(t, ctx)

	actor, err := ctx.CreateUser(&UserInput{Username: "planner", Password: "password1", Role: models.RoleUser})
	if err != nil {
		t.Fatalf("create the acting user: %v", err)
	}
	row, err := ctx.CreateScheduledDownload(downloadTestPlugin, actor.ID,
		&query_models.ResourceFromRemoteCreator{URL: server.URL + "/later.txt"},
		time.Now().Add(-time.Second))
	if err != nil {
		t.Fatalf("create the deferred download: %v", err)
	}
	accepted, err := ctx.ResolveJobHandle(ScheduledDownloadHandleNamespace, strconv.FormatUint(uint64(row.ID), 10))
	if err != nil {
		t.Fatalf("resolve the row's handle: %v", err)
	}

	// The row's own fire path materializes it, and the Job it materializes is the
	// one that was accepted.
	jobID, materialized, err := ctx.materializeDeferredDownloadJob(row.ID)
	if err != nil {
		t.Fatalf("materialize the deferred job: %v", err)
	}
	if !materialized || jobID != accepted.ID {
		t.Fatalf("the due time materialized %q (%v), want the accepted job %s", jobID, materialized, accepted.ID)
	}

	// The transfer is dispatched as the accepted Job and runs to an outcome, which is
	// what "the same execution" means here: the Job that was accepted for the future
	// is the Job that ran. (The plugin that asked for it confines its fetches to its
	// own declared hosts, and every plugin's policy denies loopback outright, so the
	// transfer itself fails — that is the egress layer working, not this test's
	// subject.)
	ran := waitForSnapshot(t, ctx, accepted.ID, "the deferred download to be dispatched",
		func(snap jobs.Snapshot) bool { return snap.State.Terminal() })
	if ran.ID != accepted.ID {
		t.Fatalf("the deferred download ran as %s, want the accepted job", ran.ID)
	}
	if _, ok := ctx.DownloadManager().GetJobByCanonicalJobID(accepted.ID); !ok {
		t.Fatalf("the accepted job was never dispatched to the queue as one execution")
	}
	// Exactly one Job of the deferred Kind exists: a materialization that created a
	// second execution would be visible right here.
	page, err := ctx.ListJobs(jobs.Filter{Kinds: []string{JobKindDeferredDownload}}, jobs.Cursor{}, 0)
	if err != nil {
		t.Fatalf("list deferred jobs: %v", err)
	}
	if len(page.Jobs) != 1 {
		t.Fatalf("%d deferred jobs exist, want one execution", len(page.Jobs))
	}
}

// TestDeferredWorkWithADeletedActorFailsAndNeverRunsAsTheHost is acceptance
// property: a scheduled Job whose actor is gone never falls back to root or the
// host, because the principal a deferred command would act as is the one that
// asked for it and that identity cannot be substituted. Nothing can ever run it,
// so it ends failed and says why rather than blocking with a Resume.
func TestDeferredWorkWithADeletedActorFailsAndNeverRunsAsTheHost(t *testing.T) {
	ctx := newDownloadJobContext(t)

	actor, err := ctx.CreateUser(&UserInput{Username: "departing", Password: "password1", Role: models.RoleUser})
	if err != nil {
		t.Fatalf("create the acting user: %v", err)
	}
	row, err := ctx.CreateScheduledDownload(downloadTestPlugin, actor.ID,
		&query_models.ResourceFromRemoteCreator{URL: "https://example.invalid/orphan.bin"},
		time.Now().Add(-time.Second))
	if err != nil {
		t.Fatalf("create the deferred download: %v", err)
	}
	accepted, err := ctx.ResolveJobHandle(ScheduledDownloadHandleNamespace, strconv.FormatUint(uint64(row.ID), 10))
	if err != nil {
		t.Fatalf("resolve the row's handle: %v", err)
	}
	if err := ctx.DeleteUser(actor.ID); err != nil {
		t.Fatalf("delete the acting user: %v", err)
	}

	ended := waitForSnapshot(t, ctx, accepted.ID, "the orphaned deferred work to end",
		func(snap jobs.Snapshot) bool { return snap.State.Terminal() })
	if ended.State != jobs.StateFailed || ended.Failure == nil || ended.Failure.Code != "principal-missing" {
		t.Fatalf("the orphaned deferred job is %s with %+v, want failed as principal-missing", ended.State, ended.Failure)
	}
	if entries := ctx.DownloadManager().GetJobs(); len(entries) != 0 {
		t.Fatalf("work whose actor is gone was dispatched anyway: %d queue entries", len(entries))
	}
}

// TestAPluginsImmediateDownloadIsADurableJob pins the one production Lua surface
// that used to bypass durable acceptance: mah.download.submit.
//
// It reaches the queue through SubmitDownload, and going straight to
// SubmitForPlugin made its work memory-only — no canonical Job, nothing in the Job
// Center, and nothing left of it but a legacy history row once the process moved
// on. It goes through the same funnel every other remote download does instead,
// and answers the plugin the shape it always has.
func TestAPluginsImmediateDownloadIsADurableJob(t *testing.T) {
	ctx := newDownloadJobContext(t)
	enableDownloadTestPlugin(t, ctx)

	// A reserved, never-resolving host: a plugin's transfer is policed by its own
	// egress list, which denies the loopback address a test server would use, and
	// what is under test here is the durable acceptance rather than the transfer.
	response, err := ctx.SubmitDownload(downloadTestPlugin, 0, "https://example.invalid/plugin.bin", nil)
	if err != nil {
		t.Fatalf("submit the plugin's download: %v", err)
	}
	legacyID, _ := response["id"].(string)
	if legacyID == "" {
		t.Fatalf("the plugin was answered %+v", response)
	}

	// The id the plugin holds is the legacy handle of a canonical Job, and the
	// queue entry it names is that Job's execution.
	resolved, err := ctx.ResolveJobHandle(DownloadHandleNamespace, legacyID)
	if err != nil {
		t.Fatalf("the answered id resolves to no durable job: %v", err)
	}
	if resolved.Kind != JobKindRemoteDownload {
		t.Fatalf("the plugin's download is a %s job, want %s", resolved.Kind, JobKindRemoteDownload)
	}
	entry, ok := ctx.DownloadManager().GetJob(legacyID)
	if !ok {
		t.Fatalf("no queue entry carries the answered id")
	}
	if entry.CanonicalJobID != resolved.ID {
		t.Fatalf("the queue entry names job %q, want %q", entry.CanonicalJobID, resolved.ID)
	}
	summary := string(resolved.Summary)
	if !strings.Contains(summary, downloadTestPlugin) {
		t.Fatalf("the durable record does not name the plugin that asked: %s", summary)
	}

	// The transfer itself fails — the host does not resolve — and that failure is
	// the Job's, recorded on the durable record rather than only in the queue's
	// memory.
	finished := waitForSnapshot(t, ctx, resolved.ID, "the download to finish",
		func(snap jobs.Snapshot) bool { return snap.State.Terminal() })
	if finished.State != jobs.StateFailed {
		t.Fatalf("the download ended %s (%+v), want the transfer's failure", finished.State, finished.Failure)
	}
}

// TestAPluginsImmediateDownloadReportsAnAcceptanceFailure is the other half: when
// the Job cannot be accepted at all, the plugin is told and the queue is left
// alone. A submission that started a transfer nothing durable had agreed to is the
// failure this path exists to make impossible.
func TestAPluginsImmediateDownloadReportsAnAcceptanceFailure(t *testing.T) {
	ctx := newDownloadJobContext(t)
	enableDownloadTestPlugin(t, ctx)

	// No replay key: a download Job whose input must be sealed cannot be accepted,
	// and the refusal has to reach the caller rather than the queue.
	ctx.SetJobReplayKeyring(nil)
	before := len(ctx.DownloadManager().GetJobs())

	if _, err := ctx.SubmitDownload(downloadTestPlugin, 0, "https://example.invalid/unsealed.bin", nil); err == nil {
		t.Fatalf("a submission with no replay key was accepted")
	}
	if after := len(ctx.DownloadManager().GetJobs()); after != before {
		t.Fatalf("the refused submission left %d queue entries behind", after-before)
	}
}

// TestAQueueBackedReconcileNeedsProofTheExecutorIsGone is §3's rule for a Kind whose
// executor is one process's memory.
//
// The queue is not a database: an entry this process cannot see may be running
// perfectly well in another one, so "no entry here" is not "nobody is running it",
// and queuing the work again on that absence starts a second transfer of a URL a
// live process is already fetching. What decides is the claim's own runtime
// identity — the process that took the Job when it was dispatched — and until that
// process is proved gone the Job stays nonterminal and blocked with its claim and
// its capacity held.
func TestAQueueBackedReconcileNeedsProofTheExecutorIsGone(t *testing.T) {
	ctx := newJobHarnessContext(t, false)
	input, err := json.Marshal(downloadJobInput{
		Creator: &query_models.ResourceFromRemoteCreator{URL: "https://example.invalid/x.bin"},
	})
	if err != nil {
		t.Fatalf("encode the input: %v", err)
	}

	claimDownloadForTest := func(t *testing.T, jobID, claimant string) {
		t.Helper()
		_, claimed, err := ctx.JobService().Claim(context.Background(), ctx.jobDeps(), jobs.ClaimRequest{
			Kind: JobKindRemoteDownload, KindVersion: jobDownloadKindVersion,
			JobID: jobID, Claimant: claimant, Lease: 20 * time.Millisecond,
		})
		if err != nil || !claimed {
			t.Fatalf("claim %s as %q: claimed=%v err=%v", jobID, claimant, claimed, err)
		}
	}

	acceptDownloadForTest := func(t *testing.T) jobs.Snapshot {
		t.Helper()
		return acceptJobFor(t, ctx, jobs.Acceptance{
			Kind: JobKindRemoteDownload, KindVersion: jobDownloadKindVersion,
			State: jobs.StateQueued, Origin: "api",
			Replay: jobs.ReplayInput{Input: input},
		})
	}

	// A process that is still running — this one — holds the transfer. Re-queuing it
	// would start a second one, so the Job stays blocked with its claim held.
	live := acceptDownloadForTest(t)
	claimDownloadForTest(t, live.ID, plugin_system.CurrentRuntimeIdentity().String())
	time.Sleep(40 * time.Millisecond)
	if decision := reconcileOnce(t, ctx, live.ID); decision != jobs.ReconcileExternalWorkUnproven {
		t.Fatalf("a transfer whose runtime is alive was decided %q, want it left unresolved", decision)
	}
	held, err := ctx.JobService().Get(ctx.jobDeps(), jobs.Access{Administrator: true}, live.ID)
	if err != nil {
		t.Fatalf("read the held job: %v", err)
	}
	if held.State != jobs.StateBlocked {
		t.Fatalf("the job is %s, want blocked while its runtime may still be running it", held.State)
	}
	if claim := storedClaim(t, ctx, live.ID); claim.State == models.JobClaimStateReleased {
		t.Fatalf("the claim was released, so a replacement could be dispatched over live work")
	}

	// A process that cannot exist any more: the work may be queued again, and the
	// next runtime starts it.
	goneUntil := goneRuntimeIdentityForTest()
	gone := acceptDownloadForTest(t)
	claimDownloadForTest(t, gone.ID, goneUntil)
	time.Sleep(40 * time.Millisecond)
	if decision := reconcileOnce(t, ctx, gone.ID); decision != jobs.ReconcileQueue {
		t.Fatalf("a transfer whose runtime is proved gone was decided %q, want it queued again", decision)
	}
}

// TestAResumeQueuesWorkRatherThanStartingAnUnbudgetedTransfer is the admission half
// of releasing a hold.
//
// A held download has already given its claim and its capacity back, so a resume that
// started a worker from inside the command would run unowned and unbudgeted — and a
// runtime would be entitled to claim the queued Job in the same instant, giving one
// transfer two executors. The command therefore only records the release: it queues the
// Job, and the executor starts inside a fresh claim with that claim's token and the
// deployment's budget.
func TestAResumeQueuesWorkRatherThanStartingAnUnbudgetedTransfer(t *testing.T) {
	ctx := newDownloadJobContextWithBudget(t, 1)

	server, requests, unblock := heldTransferServer(t)
	submissions := ctx.SubmitRemoteDownloads(&query_models.ResourceFromRemoteCreator{URL: server.URL + "/held.bin"}, nil, "", "api")
	if len(submissions) != 1 || submissions[0].Err != nil || submissions[0].Job == nil {
		t.Fatalf("submit: %+v", submissions)
	}
	jobID := submissions[0].CanonicalJobID
	handle := submissions[0].Row.ID

	if snap := waitForSnapshot(t, ctx, jobID, "the transfer to start", func(s jobs.Snapshot) bool {
		return s.State == jobs.StateRunning
	}); snap.State != jobs.StateRunning {
		t.Fatalf("the transfer is %s, want running", snap.State)
	}

	// A person holds it. The queue's own pause is the executor's side of that, and the
	// durable Job is paused once the mirror has recorded it.
	if err := ctx.DownloadManager().Pause(handle); err != nil {
		t.Fatalf("pause the transfer: %v", err)
	}
	held := waitForSnapshot(t, ctx, jobID, "the hold to be recorded", func(s jobs.Snapshot) bool {
		return s.State == jobs.StatePaused
	})
	if storedCapacity(t, ctx, jobs.CapacityGroupGlobal) != 0 {
		t.Fatalf("a held transfer still occupies the deployment budget")
	}

	// The deployment's one slot is taken by something else, so there is no room for the
	// transfer to start again in.
	holder := holdTheDeploymentBudgetIn(t, ctx)
	unblock() // the held transfer's own request may return; it is paused, so nothing reads it

	before := requests.Load()
	result, err := ctx.ExecuteJobCommand(context.Background(), jobs.CommandRequest{
		JobID: jobID, Key: jobs.CommandResume, IdempotencyKey: "resume-unbudgeted",
		ExpectedVersion: held.Version,
	})
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	if result.Status != jobs.CommandStatusSucceeded {
		t.Fatalf("the resume answered %s: %s", result.Status, result.Message)
	}

	// Queued, and running nowhere: no worker was started by the command.
	if snap := jobSnapshot(t, ctx.JobService(), ctx, jobID); snap.State != jobs.StateQueued {
		t.Fatalf("the resumed job is %s, want queued for a claim", snap.State)
	}
	if entry, found := ctx.DownloadManager().GetJob(handle); !found || entry.GetStatus() != download_queue.JobStatusPaused {
		t.Fatalf("the resume started an executor directly: the queue entry is %v", entry)
	}
	if got := requests.Load(); got != before {
		t.Fatalf("the resumed transfer fetched %d more times before any claim admitted it", got-before)
	}
	if held := storedCapacity(t, ctx, jobs.CapacityGroupGlobal); held != 1 {
		t.Fatalf("the deployment budget holds %d slots, want only the other execution's one", held)
	}

	// The slot frees, a runtime claims the queued Job with its capacity, and the paused
	// entry is resumed inside that claim.
	//
	// The holder is ended rather than released back to the queue. This context's loop
	// runs its Kind too, so a queued holder is work it may claim the moment the transfer
	// frees the slot — and its adapter never finishes, so that claim would hold the slot
	// through the budget assertion below. Under load it did, about one run in ten.
	finishForTest(t, holder, jobs.StateSucceeded)

	finished := waitForSnapshot(t, ctx, jobID, "the resumed transfer to finish", func(s jobs.Snapshot) bool {
		return s.State.Terminal()
	})
	if finished.State != jobs.StateSucceeded {
		t.Fatalf("the resumed transfer ended %s (%+v)", finished.State, finished.Failure)
	}
	if got := requests.Load(); got != before+1 {
		t.Fatalf("the resumed transfer fetched %d times, want once: %d", got-before, got)
	}
	if storedCapacity(t, ctx, jobs.CapacityGroupGlobal) != 0 {
		t.Fatalf("the deployment budget still holds slots after the resumed transfer ended")
	}
}

// newDownloadJobContextWithBudget is the download harness with a deployment budget and
// a running loop.
//
// The budget has to be the deployment's own *before* the runtime is built — a runtime
// reads it once, at construction — and the loop has to exist for the second half of the
// admission contract: work the command only queued is claimed by whatever process has a
// free slot.
func newDownloadJobContextWithBudget(t *testing.T, budget int) *MahresourcesContext {
	t.Helper()
	ctx := newJobHarnessContext(t, false)
	ctx.Config.MaxJobConcurrency = budget
	runtime := NewJobRuntime(ctx, ctx.JobService(), JobRuntimeConfig{
		Claimant: "download-budget-test",
		Interval: 25 * time.Millisecond,
	})
	runtime.Start()
	t.Cleanup(runtime.Stop)
	return ctx
}

// TestACancellationRecordedByAnotherProcessStopsTheTransferItOwns is the delivery half
// of §4's cancellation, across the gap a process boundary opens.
//
// The intent is durable, so it survives an executor that stops answering — but
// recording it is only half the contract. A cancellation routed to a runtime that does
// not hold the transfer reaches no executor at all: the process running the work keeps
// running it, and its eventual success is refused by an intent it never saw, which
// leaves the Job nonterminal and the side effects already made. The execution reads the
// intent for itself, and that is what this test drives: one context submits and runs,
// another cancels, and nothing carries the request between them but the row.
func TestACancellationRecordedByAnotherProcessStopsTheTransferItOwns(t *testing.T) {
	first := newJobHarnessContext(t, false)
	first.Config.MaxJobConcurrency = 2
	key := sharedReplayKey(t)
	holdJobReplayKey(t, first, key)
	other, _ := newSecondProcessJobContext(t, first, key)

	server, requests, unblock := heldTransferServer(t)
	submissions := first.SubmitRemoteDownloads(&query_models.ResourceFromRemoteCreator{URL: server.URL + "/held.bin"}, nil, "", "api")
	if len(submissions) != 1 || submissions[0].Err != nil || submissions[0].Job == nil {
		t.Fatalf("submit: %+v", submissions)
	}
	jobID := submissions[0].CanonicalJobID
	handle := submissions[0].Row.ID

	if snap := waitForSnapshot(t, first, jobID, "the transfer to start", func(s jobs.Snapshot) bool {
		return s.State == jobs.StateRunning
	}); snap.State != jobs.StateRunning {
		t.Fatalf("the transfer is %s, want running", snap.State)
	}
	// The transfer is genuinely in flight before anything is cancelled: the Job is
	// running from its claim, and the request is what the server is holding.
	waitFor(t, "the transfer's request to reach the server", func() bool { return requests.Load() >= 1 })

	// The other process cancels. It holds no queue entry for the transfer, so the
	// command records the intent and answers; nothing it can do stops the transfer.
	result, err := other.ExecuteJobCommand(context.Background(), jobs.CommandRequest{
		JobID: jobID, Key: jobs.CommandCancel, IdempotencyKey: "cross-process-cancel",
		ExpectedVersion: jobSnapshot(t, first.JobService(), first, jobID).Version,
	})
	if err != nil {
		t.Fatalf("the other process refused to cancel: %v", err)
	}
	if result.Status != jobs.CommandStatusSucceeded {
		t.Fatalf("the cancellation answered %s: %s", result.Status, result.Message)
	}
	if snap := jobSnapshot(t, first.JobService(), first, jobID); snap.ControlIntent != jobs.ControlIntentCancel {
		t.Fatalf("the cancellation was not recorded durably: intent %q", snap.ControlIntent)
	}

	// The transfer is stopped while the server is still holding the response, so it
	// cannot have reached a terminal status on its own: only the owning execution
	// reading the intent can explain it.
	cancelled := waitForSnapshot(t, first, jobID, "the owning execution to stop its transfer", func(s jobs.Snapshot) bool {
		return s.State.Terminal()
	})
	if cancelled.State != jobs.StateCancelled {
		t.Fatalf("a cancelled transfer ended %s (%+v), want cancelled", cancelled.State, cancelled.Failure)
	}
	if entry, found := first.DownloadManager().GetJob(handle); !found || entry.GetStatus() != download_queue.JobStatusCancelled {
		t.Fatalf("the transfer's queue entry is %v after the cancellation, want cancelled", entry)
	}

	unblock()
	time.Sleep(200 * time.Millisecond)
	if got := requests.Load(); got != 1 {
		t.Fatalf("the transfer was fetched %d times, want the one attempt it stopped", got)
	}
}

// TestAResumeIsRefusedWhileAQuarantinedClaimOwnsTheWork is §3's quiescence rule read
// at the command surface, across the two runtimes that make it observable.
//
// A quarantine is the statement that nobody could prove the external work stopped:
// the claim keeps its token and its capacity, and the Job stays blocked. Returning
// that Job to the queue — which is what a resume does, and what releases whatever
// claim its token names — is therefore a replacement dispatch over work that may
// still be running in another process. The proof §3 requires is the owning
// execution's own: it finishes the transfer, and under its token the quarantine is
// released and the outcome is kept.
func TestAResumeIsRefusedWhileAQuarantinedClaimOwnsTheWork(t *testing.T) {
	first := newJobHarnessContext(t, false)
	first.Config.MaxJobConcurrency = 2
	key := sharedReplayKey(t)
	holdJobReplayKey(t, first, key)
	other, _ := newSecondProcessJobContext(t, first, key)

	server, requests, unblock := heldTransferServer(t)
	submissions := first.SubmitRemoteDownloads(&query_models.ResourceFromRemoteCreator{URL: server.URL + "/held.bin"}, nil, "", "api")
	if len(submissions) != 1 || submissions[0].Err != nil || submissions[0].Job == nil {
		t.Fatalf("submit: %+v", submissions)
	}
	jobID := submissions[0].CanonicalJobID

	if snap := waitForSnapshot(t, first, jobID, "the transfer to start", func(s jobs.Snapshot) bool {
		return s.State == jobs.StateRunning
	}); snap.State != jobs.StateRunning {
		t.Fatalf("the transfer is %s, want running", snap.State)
	}
	waitFor(t, "the transfer's request to reach the server", func() bool { return requests.Load() >= 1 })

	// The other process's reconciliation finds the claim expired and no entry of its
	// own, and the runtime that took the Job is this one — alive — so the only honest
	// answer is that the work is unproven: it quarantines the claim and blocks the Job.
	expired := time.Now().Add(-time.Minute).UTC()
	if err := other.db.Model(&models.JobClaim{}).Where("job_id = ?", jobID).
		Update("lease_expires_at", expired).Error; err != nil {
		t.Fatalf("expire the claim: %v", err)
	}
	if decision := reconcileOnce(t, other, jobID); decision != jobs.ReconcileExternalWorkUnproven {
		t.Fatalf("a live transfer's expired claim was decided %q, want it left unresolved", decision)
	}
	blocked := waitForSnapshot(t, other, jobID, "the quarantine to be recorded", func(s jobs.Snapshot) bool {
		return s.State == jobs.StateBlocked
	})
	quarantined := storedClaim(t, other, jobID)
	if quarantined.State != models.JobClaimStateQuarantined {
		t.Fatalf("the claim is %s after an unproven reconciliation, want quarantined", quarantined.State)
	}
	if held := storedCapacity(t, other, jobs.CapacityGroupGlobal); held != 1 {
		t.Fatalf("a quarantined claim holds %d capacity slots, want the one it was admitted against", held)
	}

	// The block is not a hold a person released, and the command surface says so: a
	// resume would release the quarantine and let a replacement dispatch, so it is
	// neither offered nor honored.
	commands, err := other.AdvertisedJobCommands(context.Background(), jobID)
	if err != nil {
		t.Fatalf("advertise commands: %v", err)
	}
	if hasCommand(commands, jobs.CommandResume) {
		t.Fatalf("a quarantined job offered a resume: %+v", commands)
	}
	if _, err := other.ExecuteJobCommand(context.Background(), jobs.CommandRequest{
		JobID: jobID, Key: jobs.CommandResume, IdempotencyKey: "resume-quarantined",
		ExpectedVersion: blocked.Version,
	}); !errors.Is(err, jobs.ErrCommandNotAdvertised) {
		t.Fatalf("resuming a quarantined job = %v, want ErrCommandNotAdvertised", err)
	}

	// Nothing was released, nothing was replaced, and no second transfer was started.
	if claim := storedClaim(t, other, jobID); claim.State != models.JobClaimStateQuarantined {
		t.Fatalf("the refused resume left the claim %s, want it still quarantined", claim.State)
	}
	if held := storedCapacity(t, other, jobs.CapacityGroupGlobal); held != 1 {
		t.Fatalf("the refused resume freed the quarantined claim's capacity (%d slots held)", held)
	}
	if snap := jobSnapshot(t, other.JobService(), other, jobID); snap.State != jobs.StateBlocked {
		t.Fatalf("the refused resume left the job %s, want it blocked", snap.State)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("the server was asked for the file %d times while the transfer was quarantined", got)
	}

	// The owning execution is the thing that may prove the work stopped, and it does:
	// the transfer returns, its own report is kept — the outcome the work actually
	// reached, success included, because the execution that holds the token is the only
	// thing that can prove anything here — and the claim and the capacity go with it in
	// the same transaction. A quarantine a person had to guess about would leave the
	// slot occupied for ever; nothing dispatched a second transfer either way.
	unblock()
	settled := waitForSnapshot(t, first, jobID, "the quarantined transfer to settle", func(s jobs.Snapshot) bool {
		return s.State.Terminal()
	})
	if settled.State != jobs.StateSucceeded {
		t.Fatalf("the quarantined transfer settled as %s (%+v), want the outcome its worker reached",
			settled.State, settled.Failure)
	}
	if claim := storedClaim(t, first, jobID); claim.State != models.JobClaimStateReleased {
		t.Fatalf("the claim is %s after its own execution settled the job, want released", claim.State)
	}
	if held := storedCapacity(t, first, jobs.CapacityGroupGlobal); held != 0 {
		t.Fatalf("the deployment budget still holds %d slots after the quarantined execution returned", held)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("the file was fetched %d times, want the one attempt: %d", got, got)
	}
}

// TestTheLegacyQueueListingCarriesWorkNoLocalEntryHolds is Task 7's deployed
// get/list/events sequence read from the other end: the listing has to name the work
// the deployment accepted, not the work this process happens to be running.
//
// A submission with no capacity to run it is durable, visible and answers the id the
// client was handed — and it starts no queue entry at all, so a listing that read only
// the queue's memory omitted work the server had just accepted.
func TestTheLegacyQueueListingCarriesWorkNoLocalEntryHolds(t *testing.T) {
	ctx := newJobHarnessContext(t, false)
	ctx.Config.MaxJobConcurrency = 1

	server, _, unblock := heldTransferServer(t)
	holder := ctx.SubmitRemoteDownloads(&query_models.ResourceFromRemoteCreator{URL: server.URL + "/holding.bin"}, nil, "", "api")
	if len(holder) != 1 || holder[0].Err != nil || holder[0].Job == nil {
		t.Fatalf("the holding transfer: %+v", holder)
	}
	waitForSnapshot(t, ctx, holder[0].CanonicalJobID, "the holding transfer to start", func(s jobs.Snapshot) bool {
		return s.State == jobs.StateRunning
	})

	waiting := ctx.SubmitRemoteDownloads(&query_models.ResourceFromRemoteCreator{URL: server.URL + "/waiting.bin"}, nil, "", "api")
	if len(waiting) != 1 || waiting[0].Err != nil {
		t.Fatalf("the waiting submission: %+v", waiting)
	}
	if _, found := ctx.queueEntryFor(waiting[0].CanonicalJobID); found {
		t.Fatalf("the waiting submission started an executor it had no capacity for")
	}
	handle := waiting[0].Row.ID

	rows, err := ctx.ProjectDownloadQueue()
	if err != nil {
		t.Fatalf("project the queue: %v", err)
	}
	projected, found := rowForHandle(rows, handle)
	if !found {
		t.Fatalf("the queue listing omits the submission the server answered an id for: %+v", rows)
	}
	if projected.CanonicalJobID != waiting[0].CanonicalJobID {
		t.Fatalf("the listing's row names job %q, want %q", projected.CanonicalJobID, waiting[0].CanonicalJobID)
	}
	if status := string(projected.Status); status != string(download_queue.JobStatusPending) {
		t.Fatalf("the waiting submission is listed as %s, want pending", status)
	}
	// The running transfer is listed too, and from its live entry rather than from the
	// projection of its Job: the queue's own status vocabulary is what every panel row
	// and every legacy client switches on, and its progress is finer than a snapshot.
	running, found := rowForHandle(rows, holder[0].Row.ID)
	if !found {
		t.Fatalf("the running transfer is missing from its own listing: %+v", rows)
	}
	if running.CanonicalJobID != holder[0].CanonicalJobID {
		t.Fatalf("the running row names job %q, want %q", running.CanonicalJobID, holder[0].CanonicalJobID)
	}
	entry, found := ctx.queueEntryFor(holder[0].CanonicalJobID)
	if !found {
		t.Fatalf("the running transfer has no queue entry to compare against")
	}
	if running.Status != entry.GetStatus() {
		t.Fatalf("the listing reports the running transfer as %q, want the queue's own %q: the durable "+
			"projection displaced the live row", running.Status, entry.GetStatus())
	}
	unblock()
}

// TestTheLegacyQueueListingFollowsTheHandleAcrossARetry is the other half, and the one
// a stale ancestor wins: after a Retry the handle names the successor, and the ancestor's
// still-remembered queue entry must not be published under it.
func TestTheLegacyQueueListingFollowsTheHandleAcrossARetry(t *testing.T) {
	ctx := newJobHarnessContext(t, false)
	ctx.Config.MaxJobConcurrency = 1

	// A server that is not answering: the transfer fails, which is the unsuccessful
	// work a Retry is for.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not now", http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)

	submission := ctx.SubmitRemoteDownloads(&query_models.ResourceFromRemoteCreator{URL: server.URL + "/missing.bin"}, nil, "", "api")
	if len(submission) != 1 || submission[0].Err != nil {
		t.Fatalf("submit: %+v", submission)
	}
	handle := submission[0].Row.ID
	failed := waitForSnapshot(t, ctx, submission[0].CanonicalJobID, "the transfer to fail", func(s jobs.Snapshot) bool {
		return s.State.Terminal()
	})
	if failed.State != jobs.StateFailed {
		t.Fatalf("the transfer ended %s, want failed", failed.State)
	}

	// Before the Retry the handle names the attempt that ran, and the listing says so
	// from the entry this process still holds.
	rows, err := ctx.ProjectDownloadQueue()
	if err != nil {
		t.Fatalf("project the queue: %v", err)
	}
	if before, found := rowForHandle(rows, handle); !found || before.CanonicalJobID != failed.ID {
		t.Fatalf("the listing does not name the attempt the handle points at: %+v", before)
	}

	result, err := ctx.ExecuteJobCommand(context.Background(), jobs.CommandRequest{
		JobID: failed.ID, Key: jobs.CommandRetry, IdempotencyKey: "listing-retry",
		ExpectedVersion: failed.Version,
	})
	if err != nil {
		t.Fatalf("retry the failed transfer: %v", err)
	}
	if result.SuccessorID == "" {
		t.Fatalf("the Retry created no successor")
	}
	// Nothing is running the successor: this harness has no runtime, so the listing is
	// the only thing that can show it — which is exactly the state the finding named.
	if _, found := ctx.queueEntryFor(result.SuccessorID); found {
		t.Fatalf("the successor started an executor, so this test measured something else")
	}

	rows, err = ctx.ProjectDownloadQueue()
	if err != nil {
		t.Fatalf("project the queue after the retry: %v", err)
	}
	after, found := rowForHandle(rows, handle)
	if !found {
		t.Fatalf("the listing lost the handle the Retry moved: %+v", rows)
	}
	if after.CanonicalJobID != result.SuccessorID {
		t.Fatalf("the listing published the ancestor's row under the successor's handle: job %q, want %q",
			after.CanonicalJobID, result.SuccessorID)
	}
	if named := countRowsForHandle(rows, handle); named != 1 {
		t.Fatalf("the handle appears %d times in one listing", named)
	}

	// And the stream's rule is the same one: an event names the entry that changed,
	// which after a Retry is the ancestor, so the row the client is sent is re-projected
	// through the handle rather than forwarded.
	projection, err := ctx.ProjectDownloadJob(handle)
	if err != nil {
		t.Fatalf("resolve the handle: %v", err)
	}
	if projection.Row == nil || projection.Row.CanonicalJobID != result.SuccessorID {
		t.Fatalf("an event for the handle names job %v, want the successor %q", projection.Row, result.SuccessorID)
	}
}

// rowForHandle answers one listing's row for a handle.
func rowForHandle(rows []*download_queue.DownloadJob, handle string) (*download_queue.DownloadJob, bool) {
	for _, row := range rows {
		if row != nil && row.ID == handle {
			return row, true
		}
	}
	return nil, false
}

// countRowsForHandle counts the rows one handle appears as, which must be one.
func countRowsForHandle(rows []*download_queue.DownloadJob, handle string) int {
	count := 0
	for _, row := range rows {
		if row != nil && row.ID == handle {
			count++
		}
	}
	return count
}

// TestADownloadIsTitledByTheFileItFetches pins a download Job's title: the name
// the submission chose, else the file the URL's path names (a last segment with
// an extension), which a person recognises, and when the path names none the
// host. The query, the fragment and a segment that names no file, where a link
// keeps its token, never reach it; the summary keeps the URL's file beside a
// chosen name.
func TestADownloadIsTitledByTheFileItFetches(t *testing.T) {
	for _, tc := range []struct {
		url, fileName, want string
	}{
		{url: "http://files.example.test/photos/sunrise.png", want: "sunrise.png"},
		{url: "http://files.example.test/photos/Caf%C3%A9%20terrace.png?sig=secret#frag", want: "Café terrace.png"},
		{url: "http://files.example.test/%E6%97%A5%E6%9C%AC%E8%AA%9E.png", want: "日本語.png"},
		{url: "http://files.example.test/status/404/missing-photo.jpg/", want: "missing-photo.jpg"},
		{url: "http://files.example.test/", want: "Download from files.example.test"},
		{url: "http://files.example.test?token=secret", want: "Download from files.example.test"},
		{url: "http://files.example.test/a/b.bin", fileName: "chosen.bin", want: "chosen.bin"},
		{url: "http://files.example.test/download/secret9f2c4a", want: "Download from files.example.test"},
		{url: "http://files.example.test/download/secretQ3x9-Zk_L0pWm8Rv2Ts6Yb4Nc1Hd7Jf5Ga", want: "Download from files.example.test"},
		{url: "http://files.example.test/d/secret.eyJzdWIiOiIxMjM0NTY3ODkwIn0.SflKxwRJSMeKKF2QT4fwpMeJf36POk6yJV", want: "Download from files.example.test"},
		{url: "http://files.example.test/share/secret9f2c4a.", want: "Download from files.example.test"},
		{url: "http://files.example.test/t/.secret", want: "Download from files.example.test"},
		{url: "http://files.example.test/t/archive.tar.gz", want: "archive.tar.gz"},
	} {
		input, err := remoteDownloadInputJSON(&query_models.ResourceFromRemoteCreator{URL: tc.url, FileName: tc.fileName}, "")
		if err != nil {
			t.Fatalf("input for %s: %v", tc.url, err)
		}
		if got := downloadJobTitle(input); got != tc.want {
			t.Errorf("title of %s = %q, want %q", tc.url, got, tc.want)
		}
		if strings.Contains(downloadJobTitle(input), "secret") {
			t.Errorf("title of %s carries a part of the URL that names no file", tc.url)
		}
		if summary, err := sanitizeDownloadInput(input); err != nil || strings.Contains(string(summary), "secret") {
			t.Errorf("summary of %s = %s, %v; it carries a part of the URL that names no file", tc.url, summary, err)
		}
	}
	chosen, err := remoteDownloadInputJSON(&query_models.ResourceFromRemoteCreator{URL: "https://cdn.example.test/files/photo.jpg", FileName: "Vacation portrait"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if summary, err := sanitizeDownloadInput(chosen); err != nil || !strings.Contains(string(summary), `"file":"photo.jpg"`) {
		t.Fatalf("a download titled by its chosen name keeps its URL's file in its summary: %s, %v", summary, err)
	}
}
