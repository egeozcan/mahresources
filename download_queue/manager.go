package download_queue

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mahresources/contracts"
	"mahresources/hls"
	"mahresources/hostfetch"
	"mahresources/jobs"
	"mahresources/models"
	"mahresources/models/query_models"
	"net"
	"net/http"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	MaxConcurrentDownloads = 3
	MaxQueueSize           = 100
	// ShutdownDrainTimeout bounds how long Shutdown waits for in-flight download
	// workers to stamp and record their (cancelled) terminal state.
	ShutdownDrainTimeout = 5 * time.Second

	JobRetentionDuration       = 1 * time.Hour
	PausedJobRetentionDuration = 24 * time.Hour
	MaxResourceNameLength      = 1000
)

// hlsActivityWindow coalesces segment-body reads for the canonical sampler.
// It retains their original time, so a later throttled completion or phase
// callback cannot make old bytes look newly received.
type hlsActivityWindow struct {
	pending bool
	at      time.Time
}

func (w *hlsActivityWindow) record(at time.Time) {
	w.pending = true
	if at.After(w.at) {
		w.at = at
	}
}

func (w *hlsActivityWindow) reset() {
	w.pending = false
	w.at = time.Time{}
}

func (w *hlsActivityWindow) take(now time.Time) time.Time {
	at := w.at
	if !w.pending || at.IsZero() || now.Before(at) || now.Sub(at) > jobs.ProgressRateFreshFor {
		at = time.Time{}
	}
	w.reset()
	return at
}

// ManagerConfig controls runtime parameters of the DownloadManager. Zero
// values fall back to the package constants MaxConcurrentDownloads and
// JobRetentionDuration. Export retention is now part of DownloadSettings so
// it can be updated at runtime without a restart.
type ManagerConfig struct {
	Concurrency  int           // max concurrent jobs across all sources
	JobRetention time.Duration // how long completed/failed jobs linger in memory

	// ClientPolicy decorates the HTTP client each download uses, so the queue
	// fetches only where the deployment permits. A download URL is user-supplied
	// and fetched server-side, which is a server-side request forgery primitive
	// until something says where the server may go.
	//
	// Injected rather than imported. The policy and its address classifier live
	// beside the plugin egress work that wrote them, and this package sits below
	// the layer that knows about either — the same shape as HistoryRecorder,
	// declared here and implemented above. nil leaves the client undecorated,
	// which is what the tests and any embedder that has no policy get.
	//
	// The connect timeout is passed per call rather than captured, because the
	// decoration replaces the client's dialler and that dialler carries the
	// timeout. Reading a startup value there while TLSHandshakeTimeout and
	// ResponseHeaderTimeout beside it still tracked the live runtime setting
	// left `remote_connect_timeout` half-applied — worse than not applying,
	// because the symptom does not point at the cause.
	ClientPolicy func(client *http.Client, connectTimeout time.Duration) *http.Client

	// FfmpegPath and HLSOptions are what an HLS download needs, injected for
	// the same reason ClientPolicy is: this package sits below the layer that
	// reads configuration. An empty path makes an HLS URL fail with a message
	// naming ffmpeg rather than store the playlist text as the video, which is
	// what a deployment without ffmpeg should hear.
	//
	// A function, not a string, because the path is not known when this manager
	// is built. Startup auto-detects ffmpeg on PATH *after* the context (and
	// therefore this manager) exists, so a captured string stayed empty in the
	// most ordinary deployment there is -- ffmpeg installed, no -ffmpeg-path --
	// and every queued HLS download failed saying ffmpeg was unavailable while
	// the boot log said it had been found. The synchronous path reads it live
	// and worked, which made the two disagree.
	FfmpegPath func() string
	HLSOptions hls.Options
	// HLSTempDir is where an assembly's working files live. See hls.Deps.
	HLSTempDir string

	// HostCheckURL is the allowlist half of the host policy, applied to every
	// URL a person's download reaches -- including the ones only a playlist
	// named. nil allows everything, which is this path's historic behaviour.
	HostCheckURL func(url string) error

	// RefusalMessage renders a policy refusal for the job's error field, which
	// its submitter reads. It exists so the address a hostname resolved to does
	// not travel to whoever submitted the URL; ok is false for any error that is
	// not a refusal. nil passes errors through unchanged.
	//
	// It takes the URL, and is the place the unsanitized error is logged: this
	// package has no logger, and the operator half of a refusal has to go
	// somewhere or "we tell the operator instead" is a claim with nothing behind
	// it — an operator debugging a refused internal download would have no way
	// to learn which address was refused.
	RefusalMessage func(url string, err error) (msg string, ok bool)
}

// ResourceCreator is the interface needed to create resources
// This avoids a circular dependency with application_context
type ResourceCreator interface {
	AddResource(file contracts.File, fileName string, resourceQuery *query_models.ResourceCreator) (*models.Resource, error)
}

// CanonicalResourceCreator atomically binds a newly created Resource to the
// durable Job that requested it, allowing an executor replay to recover a
// commit made before its local acknowledgement.
type CanonicalResourceCreator interface {
	AddResourceForJob(jobID string, actorUserID *uint, file contracts.File, fileName string, resourceQuery *query_models.ResourceCreator) (*models.Resource, error)
}

// CanonicalRef names the durable Job execution one queue entry publishes into:
// which Job, and the fencing token its claim was created with.
//
// A token and not an authorization decision: the control plane refuses every
// publish whose token does not own the Job, which is what stops a transfer whose
// claim was replaced from reporting an outcome for work somebody else now owns.
type CanonicalRef struct {
	JobID          string
	ExecutionToken string
}

// CanonicalSink mirrors one queue entry's lifecycle into the durable Job control
// plane.
//
// It is declared here and implemented above, the same seam as HistoryRecorder and
// for the same reason: the queue is where a transfer publishes its own facts —
// progress, the moment it is held, and the outcome — and it sits below the layer
// that owns the Job tables. The sink is called outside every manager and job lock
// (a mirror is a database write, and holding j.mu across one would serialise
// every other job's progress against it), and its error is the mirrory's to
// swallow: a Job row must never be able to change a download's outcome.
//
// All three methods receive a snapshot rather than the live job, so what is
// mirrored is one instant — the same discipline the SSE snapshots follow, and for
// the same reason.
type CanonicalSink interface {
	// DownloadProgress records one nonterminal observation of a live transfer.
	DownloadProgress(ref CanonicalRef, snap *DownloadJob) error
	// DownloadHeld records that a transfer was paused and is waiting for a person,
	// and answers what the durable Job made of it. Unlike the other mirrors its
	// answer matters to the queue: a pause is confirmed to the person who asked
	// only once the Job is paused by it.
	DownloadHeld(ref CanonicalRef, snap *DownloadJob) HoldRecord
	// DownloadFinished records one transfer's terminal outcome.
	DownloadFinished(ref CanonicalRef, snap *DownloadJob) error
	// DownloadInterrupted records that the deployment's shutdown stopped a
	// transfer before it reached an outcome. The work is not over: the Job goes
	// back to the queue, and the next process starts it again from its sealed
	// input.
	DownloadInterrupted(ref CanonicalRef, snap *DownloadJob) error
}

// RemoteDownloadSubmission is one submitted URL's outcome: the queue entry that
// carries the transfer, the durable Job it publishes into, and the refusal when
// there is neither.
//
// It is per URL rather than per request because that is how the queue has always
// treated a newline batch, and because the design requires it: a batch whose fifth
// URL is refused must still hand over the four that were accepted, and the caller
// has to be able to say which was which.
//
// It is declared here rather than in the application layer because both the layer
// that accepts the Jobs and the HTTP layer that answers the request have to name
// it, and this is the package they already share (contracts/ may not depend on
// this one).
type RemoteDownloadSubmission struct {
	URL string
	// Job is the queue entry carrying the transfer, nil when the URL was refused or
	// when the durable Job is waiting for the deployment's concurrency budget and
	// starts no executor here.
	Job *DownloadJob
	// Row is the legacy row to report for this URL: the entry's own snapshot when
	// there is one, and a projection of the durable Job otherwise. It is what a
	// caller answers with, so accepting a submission does not change the shape of
	// the answer because the deployment's budget was full — the id it reports is the
	// handle the Job already carries, and a client that polls it gets the row the
	// compatibility route would give it.
	//
	// It is nil exactly when the URL was refused, which is the one case with no row
	// to report at all.
	Row *DownloadJob
	// CanonicalJobID is the durable Job the transfer publishes into; empty when the
	// deployment has no control plane installed.
	CanonicalJobID string
	// Err is the refusal, nil when the URL was accepted.
	Err error
}

// DownloadProjection is one legacy download identifier's current view.
//
// A legacy id is a handle: it names the current leaf of a linear Retry lineage, so
// resolving one answers two questions at once — which durable Job it now means, and
// which queue entry in this process is carrying it (if any). Both are needed, and
// by different callers: a read renders Row, and a control acts on Entry.
//
// It is declared here for the same reason RemoteDownloadSubmission is: the
// application layer that resolves handles and the HTTP layer that answers with them
// have to name one type, and neither may import the other.
type DownloadProjection struct {
	// ID is the handle the caller asked for. A legacy response reports it
	// unchanged, whatever execution it currently resolves to.
	ID string
	// Row is the legacy-shaped row to report. It is the queue entry's own snapshot
	// when this process holds one — live progress included — and a projection of the
	// durable Job otherwise.
	Row *DownloadJob
	// Entry is the queue entry carrying the transfer, nil when this process has
	// none: a Job that has not been dispatched yet, or one whose queue entry was
	// evicted or lost with a restart.
	Entry *DownloadJob
	// CanonicalJobID and CanonicalVersion name the durable Job the id currently
	// means, and the version a command has to decide from. Both are zero-valued
	// when the id names only a queue entry.
	CanonicalJobID   string
	CanonicalVersion uint64
	CanonicalState   string
	// CanonicalKind is the durable Job's Kind. The legacy controls re-check a
	// download's stored submission and leave every other Kind to the Job's own
	// command facts.
	CanonicalKind string
	// LegacyNamespace is the durable handle namespace that resolved ID. Command
	// handlers pass the pair back to the Job service, which checks it atomically
	// against the projected canonical identity before applying a control.
	LegacyNamespace string
}

// SubmissionOptions carries the durable identity a submission was *already*
// accepted with, so the queue entry and the Job the control plane knows by are
// reachable through one handle.
//
// The zero value is the whole legacy behaviour: the queue generates its own id and
// publishes nowhere. That is what the package's own tests, the CLI and any
// embedder that never installed a control plane get.
type SubmissionOptions struct {
	// JobID, when set, is the id the queue entry must take. An admission path that
	// has already accepted a durable Job needs it: the id a client was handed is
	// the one the queue entry has to answer to, or the same download would be one
	// row in the Job Center and another in the panel.
	JobID string
	// Canonical names the durable Job this transfer publishes into. The execution
	// token may be empty: a submission dispatches the transfer before any execution
	// owns the Job — the runtime adopts it a tick later — and until it does, the
	// transfer knows which Job it belongs to but has no token to publish under.
	Canonical *CanonicalRef
	// ExclusiveURL refuses the submission with a *URLActiveError while another
	// entry is fetching the same URL, decided under the registry lock the entry is
	// added under, so two submissions that both saw the URL free cannot both start.
	ExclusiveURL bool
}

// URLActiveError is a submission refused because another entry in this queue is
// fetching the same URL right now. JobID names that entry for the code that
// arbitrates; the message does not, because the transfer in the way may be another
// account's.
type URLActiveError struct {
	JobID string
}

// URLBusyMessage is what a caller refused for a busy URL is told, on every path.
const URLBusyMessage = "this URL is already downloading; wait for it to finish"

func (e *URLActiveError) Error() string { return URLBusyMessage }

// actorResourceCreator is the optional capability (implemented by
// *application_context.MahresourcesContext, not by test doubles) that binds the
// create to a download's submitter: CreatedByUserId is stamped on the resource
// and its initial version, and a group-limited submitter's resource is created
// inside their subtree, deduplicated only against what they can see. Reached via
// a type assertion in the worker, so plain ResourceCreator mocks are unaffected.
type actorResourceCreator interface {
	WithActorUserID(userID uint) ResourceCreator
}

// TimeoutConfig holds timeout settings for remote downloads
type TimeoutConfig struct {
	ConnectTimeout time.Duration
	IdleTimeout    time.Duration
	OverallTimeout time.Duration
	// UserAgent is what every request this download makes identifies itself
	// as. Empty selects hostfetch.DefaultUserAgent.
	UserAgent string
}

// DownloadSettings is the runtime configuration surface for the download
// manager. Reads are called per download start so runtime changes take effect
// without a restart. See application_context.RuntimeSettings.
type DownloadSettings interface {
	ConnectTimeout() time.Duration
	IdleTimeout() time.Duration
	OverallTimeout() time.Duration
	ExportRetention() time.Duration
	// UserAgent is read per download like the timeouts, so an operator who
	// meets a 403 can change it without a restart. Empty means none was
	// configured, and the caller substitutes hostfetch.DefaultUserAgent.
	UserAgent() string
}

// NewStaticDownloadSettings returns a DownloadSettings whose values never
// change. Used by tests and by the legacy NewDownloadManager constructor.
func NewStaticDownloadSettings(tc TimeoutConfig, exportRetention time.Duration) DownloadSettings {
	return staticDownloadSettings{tc: tc, er: exportRetention}
}

type staticDownloadSettings struct {
	tc TimeoutConfig
	er time.Duration
}

func (s staticDownloadSettings) ConnectTimeout() time.Duration  { return s.tc.ConnectTimeout }
func (s staticDownloadSettings) IdleTimeout() time.Duration     { return s.tc.IdleTimeout }
func (s staticDownloadSettings) OverallTimeout() time.Duration  { return s.tc.OverallTimeout }
func (s staticDownloadSettings) ExportRetention() time.Duration { return s.er }
func (s staticDownloadSettings) UserAgent() string              { return s.tc.UserAgent }

// DownloadManager manages background download jobs.
// Concurrency discipline: settings is written under mu.Lock (SetSettings,
// constructor) and read under mu.RLock (currentSettings). All other mu-guarded
// fields follow the same pattern.
type DownloadManager struct {
	mu          sync.RWMutex
	jobs        map[string]*DownloadJob
	jobOrder    []string // Maintains insertion order
	resourceCtx ResourceCreator
	ffmpegPath  func() string
	hlsOptions  hls.Options
	hlsTempDir  string
	hostCheck   func(string) error

	// policyResolver answers "which egress policy does this plugin fetch under".
	//
	// It is set after construction rather than through ManagerConfig, because
	// this manager is built while the context is still assembling itself and the
	// plugin manager does not exist yet — a closure captured here would capture
	// nil. Same shape as SetKVStore, and the same doctrine: unset must fail
	// closed. A plugin download with no resolver is refused, never fetched under
	// the host's wider policy.
	policyResolver   atomic.Value
	throttleResolver atomic.Value
	domainGate       domainGate
	settings         DownloadSettings
	semaphore        chan struct{}
	// workers counts the download goroutines in flight, so Shutdown can wait for
	// their terminal history writes rather than exiting under them.
	workers       sync.WaitGroup
	subscribers   map[chan JobEvent]struct{}
	subscribersMu sync.RWMutex
	// notifyMu orders snapshot-and-publish against itself, so the sequence
	// subscribers see is the sequence the snapshots were taken in. See notifyJob.
	// Held across a Snapshot and a set of non-blocking sends, and never while any
	// other lock is being acquired in the other direction: no job method reaches the
	// manager, and no caller holds a job's mutex across a notification.
	notifyMu      sync.Mutex
	cleanupTicker *time.Ticker
	done          chan struct{}
	concurrency   int
	jobRetention  time.Duration
	// clientPolicy and refusalMessage carry the deployment's egress policy into
	// each transfer. Both are set once at construction and never reassigned, so
	// they are read without the mutex. See ManagerConfig.
	clientPolicy   func(*http.Client, time.Duration) *http.Client
	refusalMessage func(string, error) (string, bool)
	exportSweepFn  func() // called by cleanupOldJobs to sweep expired export tars from disk
	// history is the durable store for terminal downloads (see history.go). Optional:
	// nil means the manager keeps its pre-history behaviour, which is what the CLI's
	// and the tests' bare managers rely on.
	history        HistoryRecorder
	historyLog     HistoryLogger
	historySweepFn func() // called by cleanupOldJobs to delete expired history rows
	// jobEventState carries the optional terminal-job observer (see
	// job_events.go). Nil sink means every emit is a nil check, which is what a
	// deployment with no plugin listening gets.
	jobEventState
	// canonicalSink mirrors each canonical transfer's lifecycle into the durable
	// Job control plane (see CanonicalSink). Nil means the queue runs without
	// one, which is what the tests' and the CLI's bare managers get.
	canonicalSink CanonicalSink
}

// NewDownloadManagerWithConfig constructs a DownloadManager with the given
// runtime config. Zero-value Concurrency and JobRetention fall back to the
// package constants so existing call sites that don't care stay simple.
// The settings provider is called per download start so runtime changes take
// effect without a restart.
func NewDownloadManagerWithConfig(resourceCtx ResourceCreator, settings DownloadSettings, cfg ManagerConfig) *DownloadManager {
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = MaxConcurrentDownloads
	}
	if cfg.JobRetention <= 0 {
		cfg.JobRetention = JobRetentionDuration
	}
	dm := &DownloadManager{
		jobs:           make(map[string]*DownloadJob),
		jobOrder:       make([]string, 0),
		resourceCtx:    resourceCtx,
		settings:       settings,
		semaphore:      make(chan struct{}, cfg.Concurrency),
		subscribers:    make(map[chan JobEvent]struct{}),
		done:           make(chan struct{}),
		concurrency:    cfg.Concurrency,
		jobRetention:   cfg.JobRetention,
		clientPolicy:   cfg.ClientPolicy,
		ffmpegPath:     cfg.FfmpegPath,
		hlsOptions:     cfg.HLSOptions,
		hlsTempDir:     cfg.HLSTempDir,
		hostCheck:      cfg.HostCheckURL,
		refusalMessage: cfg.RefusalMessage,
	}

	// Start cleanup goroutine
	dm.cleanupTicker = time.NewTicker(5 * time.Minute)
	go dm.cleanupLoop()

	return dm
}

// NewDownloadManager is the legacy constructor. Kept as a thin wrapper so
// existing callers that don't care about concurrency/retention tuning still
// work. Delegates to NewDownloadManagerWithConfig with a static settings provider.
func NewDownloadManager(resourceCtx ResourceCreator, tc TimeoutConfig) *DownloadManager {
	return NewDownloadManagerWithConfig(resourceCtx, NewStaticDownloadSettings(tc, 0), ManagerConfig{})
}

// currentSettings returns the active DownloadSettings provider under a
// read-lock. Callers should cache the result for the duration of a single
// download start to avoid repeated lock acquisitions on the hot path.
func (m *DownloadManager) currentSettings() DownloadSettings {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.settings
}

// SetSettings replaces the DownloadSettings provider. Used by main.go to wire
// the live runtime-settings service after NewMahresourcesContext has already
// initialized the manager with a static provider.
func (m *DownloadManager) SetSettings(settings DownloadSettings) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.settings = settings
}

// ExportRetention returns how long completed group-export tars should
// linger on disk before the sweep deletes them.
func (m *DownloadManager) ExportRetention() time.Duration {
	return m.currentSettings().ExportRetention()
}

// SetExportSweepFn registers a function that cleanupOldJobs will call
// periodically to sweep expired export tars from disk. Called by
// application_context during initialization.
func (m *DownloadManager) SetExportSweepFn(fn func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.exportSweepFn = fn
}

// generateShortID creates a short random ID for display.
//
// Eight bytes, not four. A job id used to live only in memory, where a handful of
// concurrent jobs made 32 bits plenty — but it is now the unique key of the
// durable history row, and history keeps a week of them. Collisions there are not
// cosmetic: the upsert would merge two unrelated downloads into one row, and
// because the row keeps the first submitter as its owner, the second user would
// lose their download while the first inherited its URL, its error and its
// retryable payload. Sixty-four bits puts that beyond reach for any table this
// application will hold.
func generateShortID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		// Fallback to timestamp-based ID if crypto/rand fails.
		return fmt.Sprintf("%016x", uint64(time.Now().UnixNano()))
	}
	return hex.EncodeToString(b)
}

func trimResourceName(name string) string {
	if len(name) <= MaxResourceNameLength {
		return name
	}

	ext := path.Ext(name)
	if ext != "" && len(ext) < MaxResourceNameLength {
		stemLimit := MaxResourceNameLength - len(ext)
		return trimStringBytes(name[:len(name)-len(ext)], stemLimit) + ext
	}

	return trimStringBytes(name, MaxResourceNameLength)
}

func trimStringBytes(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	for i := range value {
		if i >= limit {
			return value[:i]
		}
	}
	return value[:limit]
}

// makeRoomForNewJob evicts old jobs to make space for a new one.
// Priority: completed (oldest first), then failed/cancelled (oldest first).
// Never evicts active (pending/downloading/processing) or paused jobs.
// Must be called with dm.mu held.
func (dm *DownloadManager) makeRoomForNewJob() bool {
	ordinary := 0
	for _, job := range dm.jobs {
		if job != nil && !job.isManaged() {
			ordinary++
		}
	}
	if ordinary < MaxQueueSize {
		return true
	}

	// First pass: find oldest completed ordinary job. Managed entries have their
	// own lane and must never steal or release ordinary capacity.
	for _, id := range dm.jobOrder {
		job := dm.jobs[id]
		if job != nil && !job.isManaged() && job.GetStatus() == JobStatusCompleted {
			dm.evictJob(id, job)
			return true
		}
	}

	// Second pass: find oldest failed/cancelled ordinary job.
	for _, id := range dm.jobOrder {
		job := dm.jobs[id]
		if job == nil || job.isManaged() {
			continue
		}
		status := job.GetStatus()
		if status == JobStatusFailed || status == JobStatusCancelled {
			dm.evictJob(id, job)
			return true
		}
	}

	return false
}

// evictJob removes a job from the queue. Must be called with dm.mu held.
func (dm *DownloadManager) evictJob(id string, job *DownloadJob) {
	delete(dm.jobs, id)

	// Remove from jobOrder
	newOrder := make([]string, 0, len(dm.jobOrder)-1)
	for _, oid := range dm.jobOrder {
		if oid != id {
			newOrder = append(newOrder, oid)
		}
	}
	dm.jobOrder = newOrder

	dm.notifyJob("removed", job)
}

// Submit adds a new download job to the queue
// Submit enqueues a background download. ownerUserID is the submitting user (nil
// for the auth-off super-user / unowned jobs); it is set on the job at
// construction — before the processing goroutine starts — so the worker can
// attribute the created resource (CreatedByUserId) to the submitter without a
// race, and so queue-visibility RBAC is applied before processing.
func (dm *DownloadManager) Submit(creator *query_models.ResourceFromRemoteCreator, ownerUserID *uint) (*DownloadJob, error) {
	return dm.SubmitForPlugin(creator, ownerUserID, "")
}

// SubmitForPlugin enqueues a download on a plugin's behalf.
//
// pluginName is not decoration: it selects the egress policy every fetch this
// job makes runs under. A plugin's declared network list is narrower than the
// host policy, which allows any public host, so a plugin download that fell
// back to the host policy would reach places the operator consented to nothing
// about. An empty name is a person's download and takes the host policy, which
// is what Submit passes.
func (dm *DownloadManager) SubmitForPlugin(creator *query_models.ResourceFromRemoteCreator, ownerUserID *uint, pluginName string) (*DownloadJob, error) {
	return dm.SubmitForPluginWithOptions(creator, ownerUserID, pluginName, SubmissionOptions{})
}

// SubmitForPluginWithOptions enqueues a download on a plugin's behalf with the
// durable identity an admission path has already accepted.
//
// Everything SubmitForPlugin documents applies; what is added is that the queue
// entry can be the projection of a Job that already exists. The control plane
// refuses an accepted Job that exists only in memory, so the admission path
// accepts first and submits second — and the submission has to carry that
// identity or the two records of one download would disagree about which one it
// is.
func (dm *DownloadManager) SubmitForPluginWithOptions(creator *query_models.ResourceFromRemoteCreator, ownerUserID *uint, pluginName string, opts SubmissionOptions) (*DownloadJob, error) {
	// At submit, not at fetch. Every door into the queue passes through here --
	// POST /v1/download/submit, the plugin submitter, SubmitMultiple, and a
	// retry replaying a stored payload -- and the submitter is present at
	// exactly this moment and gone by the time a worker builds the request.
	if err := hostfetch.ValidateHeaders(creator.Headers); err != nil {
		return nil, err
	}
	if err := ValidateDownloadURL(creator.URL); err != nil {
		return nil, err
	}
	// The job takes its own creator, not the caller's. The struct is the
	// caller's to keep, and its Headers map is reachable from there for as long
	// as the caller holds it -- so a submitter could edit the headers after the
	// validation that approved them, while a worker is building requests from
	// them and the history row is being serialized. SubmitMultiple makes this
	// concrete: it hands every job a shallow copy of one creator, so all of
	// them would share one map.
	if creator != nil {
		owned := *creator
		owned.Headers = hostfetch.CopyHeaders(creator.Headers)
		creator = &owned
	}

	dm.mu.Lock()

	if opts.ExclusiveURL {
		if live := dm.activeEntryForURLLocked(strings.TrimSpace(creator.URL), opts); live != "" {
			dm.mu.Unlock()
			return nil, &URLActiveError{JobID: live}
		}
	}

	if !dm.makeRoomForNewJob() {
		dm.mu.Unlock()
		return nil, fmt.Errorf("download queue is full (max %d jobs) - all jobs are active or paused", MaxQueueSize)
	}

	ctx, cancel := context.WithCancel(context.Background())

	jobID := opts.JobID
	if jobID == "" {
		jobID = generateShortID()
	}
	job := &DownloadJob{
		ID:              jobID,
		URL:             strings.TrimSpace(creator.URL),
		Status:          JobStatusPending,
		Progress:        0,
		TotalSize:       -1,
		ProgressPercent: -1,
		CreatedAt:       time.Now(),
		Source:          "download",
		creator:         creator,
		ctx:             ctx,
		cancel:          cancel,
		ownerUserID:     ownerUserID,
		pluginName:      pluginName,
	}
	if opts.Canonical != nil {
		if opts.Canonical.JobID == "" {
			dm.mu.Unlock()
			cancel()
			return nil, fmt.Errorf("a canonical submission needs the job it publishes into")
		}
		// A legacy id is a handle, and a Retry moves it onto the new attempt: the
		// finished entry it named is the durable ancestor's record, which the Job
		// Center keeps under its own identity. Replacing the queue row is what keeps
		// one legacy id meaning one current execution — and it is what makes the
		// legacy history row for that id describe the attempt that is running now
		// rather than the one that already ended.
		if existing, taken := dm.jobs[jobID]; taken {
			if !downloadQueueStatusTerminal(existing.GetStatus()) {
				dm.mu.Unlock()
				cancel()
				return nil, fmt.Errorf("the queue already has a live job with id %s", jobID)
			}
			dm.evictJob(jobID, existing)
		}
		ref := *opts.Canonical
		job.canonical = &ref
		job.CanonicalJobID = ref.JobID
	}

	dm.jobs[job.ID] = job
	dm.jobOrder = append(dm.jobOrder, job.ID)

	// "added" goes out before the worker exists, and while the registry lock is still
	// held, so nothing can describe this job to a subscriber that has not been told it
	// exists. The go statement used to come first: the worker could claim its start
	// and broadcast "updated" before this line ran, and the panel applies "updated" by
	// looking the row up — so it dropped the real status on the floor and then drew
	// the row from the late "added". Live pointers hid it, because the late event
	// marshalled the job's *current* state; snapshots do not, which is why the
	// ordering and the snapshot had to be fixed together.
	dm.notifyJob("added", job)

	// The go statement happens-before the goroutine's execution, so ownerUserID (set
	// above) is visible to the worker. Started under the registry lock, which is what
	// orders it against Shutdown's drain (registerWorker).
	dm.startDownloadWorker(job)

	dm.mu.Unlock()

	return job, nil
}

// activeEntryForURLLocked answers the id of another entry fetching url, or "",
// comparing the requests the two send (TransferKey) rather than their spelling. An
// entry publishing into the same durable Job the submission names is not
// another one: it is this Job's own earlier attempt. A held (paused) entry is not
// fetching anything and may wait for a person indefinitely, so it holds no URL;
// resuming it is what is arbitrated (ResumeExclusive). Must be called with dm.mu
// held.
func (dm *DownloadManager) activeEntryForURLLocked(url string, opts SubmissionOptions) string {
	key := TransferKey(url)
	for _, id := range dm.jobOrder {
		job := dm.jobs[id]
		if job == nil || job.Source != JobSourceDownload || job.runFn != nil || TransferKey(job.URL) != key {
			continue
		}
		if opts.Canonical != nil && job.CanonicalJobID == opts.Canonical.JobID {
			continue
		}
		switch job.GetStatus() {
		case JobStatusPending, JobStatusDownloading, JobStatusProcessing:
			return id
		}
	}
	return ""
}

// OtherActiveTransfer answers the id of an entry fetching url that does not
// publish into the named durable Job, or "".
func (dm *DownloadManager) OtherActiveTransfer(url, canonicalJobID string) string {
	dm.mu.RLock()
	defer dm.mu.RUnlock()
	opts := SubmissionOptions{}
	if canonicalJobID != "" {
		opts.Canonical = &CanonicalRef{JobID: canonicalJobID}
	}
	return dm.activeEntryForURLLocked(strings.TrimSpace(url), opts)
}

// SubmitMultiple submits multiple URLs (newline-separated) as individual jobs,
// each owned by ownerUserID (see Submit).
func (dm *DownloadManager) SubmitMultiple(creator *query_models.ResourceFromRemoteCreator, ownerUserID *uint) ([]*DownloadJob, error) {
	urls := strings.Split(creator.URL, "\n")
	var jobs []*DownloadJob

	for _, url := range urls {
		url = strings.TrimSpace(url)
		if url == "" {
			continue
		}

		// Create a copy of the creator for each URL
		singleCreator := *creator
		singleCreator.URL = url

		job, err := dm.Submit(&singleCreator, ownerUserID)
		if err != nil {
			// If queue is full, return what we have so far
			if len(jobs) > 0 {
				return jobs, err
			}
			return nil, err
		}
		jobs = append(jobs, job)
	}

	if len(jobs) == 0 {
		return nil, fmt.Errorf("no valid URLs provided")
	}

	return jobs, nil
}

// processJob handles the download in a background goroutine
// startDownloadWorker runs a download and registers it with the drain.
//
// The counter is incremented here, before the goroutine exists, so Shutdown
// cannot miss a worker that has been decided on but not yet scheduled. Wrapping
// rather than counting inside processJob keeps the tests that drive processJob
// directly working — and keeps the pairing visible in one place. Must be called
// with dm.mu held (read or write); see registerWorker.
func (dm *DownloadManager) startDownloadWorker(job *DownloadJob) {
	if !dm.registerWorker() {
		return
	}
	go func() {
		defer dm.workers.Done()
		dm.processJob(job)
	}()
}

// startGenericWorker runs a generic job (an export, an import, a clustering run)
// under the same drain. Shutdown cancels it like a download, and a run may still
// be writing when its context ends; whatever closes the database afterwards
// relies on the drain having waited for that write. Must be called with dm.mu
// held (read or write); see registerWorker.
func (dm *DownloadManager) startGenericWorker(job *DownloadJob) {
	if !dm.registerWorker() {
		return
	}
	go func() {
		defer dm.workers.Done()
		dm.processGenericJob(job)
	}()
}

// registerWorker counts a worker about to start, or refuses once Shutdown has
// begun. Called with dm.mu held, read or write: Shutdown closes done before it
// takes the write lock and waits for the workers after releasing it, so a worker counted here is one
// the drain waits for, and one asked for later is never started. Its entry stays
// pending, and a durable Job it publishes into is left for the next process to
// settle, as the shutdown leaves every other.
func (dm *DownloadManager) registerWorker() bool {
	if dm.ShuttingDown() {
		return false
	}
	dm.workers.Add(1)
	return true
}

func (dm *DownloadManager) processJob(job *DownloadJob) {

	// The attempt this goroutine owns, and the context its result must be judged
	// against. Both are read once: Resume installs a fresh context, so a worker that
	// asked the job for "the" context after unwinding could classify its own failure
	// against a *later* attempt's live context — and report `failed` for a download
	// its own pause had cancelled.
	runID, ctx := job.attempt()
	// Registered first, so it runs last: after the semaphore slot is given back and
	// after every write this attempt makes, a pause that stopped it is confirmed.
	defer dm.confirmHeldAttempt(job, runID)

	domainLease, ok := dm.acquireDomainGate(ctx, job)
	if !ok {
		dm.finishCancelledBeforeStarting(job, runID)
		return
	}
	defer domainLease.release()

	// Acquire semaphore slot (limits concurrent downloads). Every domain-gate wait
	// happens above this point, or a plugin sleeping out its own host policy would
	// spend one of the deployment-wide slots doing nothing and starve unrelated
	// downloads.
	select {
	case dm.semaphore <- struct{}{}:
		defer func() { <-dm.semaphore }()
	case <-ctx.Done():
		dm.finishCancelledBeforeStarting(job, runID)
		return
	}

	// The forward transition is claimed too, or a Pause landing in the moment
	// between the semaphore acquisition and this write would be overwritten by it
	// (see DownloadJob.claimStart). A refusal means a control owns the job now and
	// has already notified subscribers.
	if !job.claimStart(runID, JobStatusDownloading, time.Now()) {
		return
	}
	dm.notifyJob("updated", job)
	dm.mirrorProgressForRun(job, runID)

	// Perform the download with progress tracking
	resource, err := dm.downloadWithProgress(ctx, runID, job)
	if err != nil && ctx.Err() == nil {
		domainLease.reportBackoff(err)
	}

	var sentHeaders map[string]string
	if job.creator != nil {
		sentHeaders = job.creator.Headers
	}
	status, errMsg, failure, resourceID := JobStatusCompleted, "", attemptFailure{}, uint(0)
	switch {
	case err != nil && ctx.Err() != nil && job.stoppedForShutdownBy(runID):
		dm.handOverStoppedForShutdown(job, runID)
		return
	case err != nil && ctx.Err() != nil:
		status, errMsg = JobStatusCancelled, "Download cancelled"
	case err != nil:
		status, errMsg, failure = JobStatusFailed, err.Error(), describeFailure(job.URL, sentHeaders, err)
	default:
		// Deliberately not overridden by an accepted cancel: the resource exists and
		// the version row is written, so reporting `cancelled` here would orphan a
		// file the user can see. Cancellation of a download is best-effort, and one
		// that lands after AddResource has returned has landed too late.
		resourceID = resource.ID
	}

	// One atomic terminal write. Reading the status to see whether the job was paused
	// and then writing the terminal one is the same check-then-act the controls had:
	// a Pause landing between the two was silently overwritten, and a Pause landing
	// just before the read stranded the job (see DownloadJob.finish).
	snap, stamped := job.finishSnapshotWithReason(runID, status, errMsg, failure, resourceID, time.Now())
	if !stamped && resourceID != 0 {
		// A pause stopped the attempt after its file was saved: that pause was too
		// late, and the download completes (completeLatePause).
		snap, stamped = job.completeLatePause(runID, resourceID, time.Now())
	}
	if !stamped {
		return
	}

	dm.notifyJob("updated", job)

	// Persisted after the state is stamped and outside every lock, but *from* the
	// capture the stamp took under it — a Retry landing between the two would
	// otherwise be what the row described. The other two terminal writes (the
	// cancelled-while-queued branch above, and Cancel's paused branch) record the
	// same way.
	// The canonical Job goes first and the legacy row second, because that is which
	// of the two is authoritative: a client learns a download ended from the queue
	// or from the history page, and neither may be ahead of the record a Retry is
	// decided against. The other order left a window in which the row said `failed`
	// while the Job still said `running`, and a Retry pressed inside it was refused.
	dm.mirrorFinished(job)
	dm.recordTerminal(job, snap)
	dm.emitJobEvent(job, snap)
}

func (dm *DownloadManager) acquireDomainGate(ctx context.Context, job *DownloadJob) (domainGateLease, bool) {
	pluginName := job.PluginName()
	if pluginName == "" {
		return domainGateLease{}, true
	}
	resolve := dm.currentThrottleResolver()
	if resolve == nil {
		return domainGateLease{}, true
	}
	policy, ok := resolve(pluginName)
	if !ok {
		return domainGateLease{}, true
	}
	lease, err := dm.domainGate.acquire(ctx, pluginName, job.URL, policy)
	if err != nil {
		return domainGateLease{}, false
	}
	return lease, true
}

func (dm *DownloadManager) finishCancelledBeforeStarting(job *DownloadJob, runID uint64) {
	if job.stoppedForShutdownBy(runID) {
		dm.handOverStoppedForShutdown(job, runID)
		return
	}
	// finish is a no-op on a paused job: Pause cancels the context too, and a
	// paused job waits for Resume rather than being retired here.
	if snap, stamped := job.finishSnapshot(runID, JobStatusCancelled, "Cancelled before starting", 0, time.Now()); stamped {
		dm.notifyJob("updated", job)
		// Recorded like any other terminal state. A download cancelled while it
		// was still queued is exactly the kind the user wants to find later and
		// press Retry on — leaving it out made the queue's own eviction the only
		// record of it, which is what history exists to outlive.
		dm.mirrorFinished(job)
		dm.recordTerminal(job, snap)
		dm.emitJobEvent(job, snap)
	}
}

// stoppedForShutdownMessage is what a download no durable Job owns records when
// the deployment's shutdown stops it.
const stoppedForShutdownMessage = "The server shut down before the download finished"

// handOverStoppedForShutdown settles an attempt the deployment's shutdown ended.
//
// Nobody cancelled it, so nothing here may say so. A transfer a durable Job owns is
// handed back to that Job, which returns to the queue and starts again from its
// sealed input in the next process; its entry is left unstamped, and neither the
// legacy history nor the terminal-event observers hear of an outcome, because the
// work has none yet. A transfer no Job owns has nothing to go back to and dies with
// the process, so it is recorded as stopped by the shutdown, which keeps it
// retryable from its history row.
func (dm *DownloadManager) handOverStoppedForShutdown(job *DownloadJob, runID uint64) {
	if _, owned := job.CanonicalExecution(); owned {
		// Under the execution this attempt still owns, read with that check, and
		// not whichever one is attached by the time the write is made.
		dm.mirrorInterruptedForRun(job, runID)
		return
	}
	snap, stamped := job.finishSnapshotWithReason(runID, JobStatusFailed, stoppedForShutdownMessage,
		attemptFailure{reason: stoppedForShutdownMessage}, 0, time.Now())
	if !stamped {
		return
	}
	dm.notifyJob("updated", job)
	dm.recordTerminal(job, snap)
	dm.emitJobEvent(job, snap)
}

// createHTTPClient creates an HTTP client with context support.
// settings is snapshotted by the caller (downloadWithProgress) so timeout
// values reflect the live runtime configuration at the moment the download
// starts.
// createHTTPClient builds the client one transfer uses, under the policy its
// origin calls for.
//
// pluginName selects that policy and the selection can fail, which is why this
// returns an error rather than a client: a plugin whose policy cannot be
// resolved — it was disabled, renamed, or the resolver was never wired — must
// have its download refused, not fetched under the host's wider policy. Failing
// open here is the confused deputy this whole seam exists to prevent.
func (dm *DownloadManager) createHTTPClientFor(s DownloadSettings, pluginName string) (*http.Client, func(string) error, error) {
	if pluginName == "" {
		return dm.createHTTPClient(s), dm.hostCheckURL(), nil
	}
	resolve := dm.currentPolicyResolver()
	if resolve == nil {
		return nil, nil, &pluginPolicyUnavailableError{msg: fmt.Sprintf("refusing to fetch: this deployment cannot resolve plugin %q's network policy", pluginName)}
	}
	policy, ok := resolve(pluginName)
	if !ok || policy.Decorate == nil {
		return nil, nil, &pluginPolicyUnavailableError{msg: fmt.Sprintf("refusing to fetch: plugin %q's network policy is not available (is the plugin still enabled?)", pluginName)}
	}
	check := policy.CheckURL
	if check == nil {
		// A resolver that decorates but cannot check would let a plugin's
		// playlist name any public host. Refused rather than assumed open.
		return nil, nil, &pluginPolicyUnavailableError{msg: fmt.Sprintf("refusing to fetch: plugin %q's network policy carries no host check", pluginName)}
	}
	client := dm.baseHTTPClient(s)
	return policy.Decorate(client, s.ConnectTimeout()), check, nil
}

// hostCheckURL is the allowlist for a person's download. A deployment that
// injected no check gets one that allows everything, which is the historic
// behaviour of this path: the host policy's real protection is the dial-time
// deny, which the client carries either way.
func (dm *DownloadManager) hostCheckURL() func(string) error {
	if dm.hostCheck != nil {
		return dm.hostCheck
	}
	return func(string) error { return nil }
}

// EgressPolicy is one caller's outbound rules, in the two forms a transfer
// needs them.
//
// Decorate is the client-level half: the dial-time deny of private addresses
// and the per-redirect re-check. CheckURL is the allowlist -- "may this caller
// talk to this host at all" -- which the decoration deliberately does not
// carry, because every ordinary caller holds one URL and checks it once before
// starting. An HLS playlist names more URLs than the caller ever saw, so the
// check has to travel with the transfer.
type EgressPolicy struct {
	Decorate func(*http.Client, time.Duration) *http.Client
	CheckURL func(url string) error
}

// PolicyResolver answers which egress rules a named plugin's fetches run under.
// ok is false when the plugin is unknown or no longer enabled, which is a
// refusal rather than a reason to fall back.
type PolicyResolver func(pluginName string) (EgressPolicy, bool)

// SetPolicyResolver wires the plugin egress lookup, after the plugin manager
// exists. See DownloadManager.policyResolver.
func (dm *DownloadManager) SetPolicyResolver(r PolicyResolver) {
	if r != nil {
		dm.policyResolver.Store(r)
	}
}

func (dm *DownloadManager) currentPolicyResolver() PolicyResolver {
	v := dm.policyResolver.Load()
	if v == nil {
		return nil
	}
	return v.(PolicyResolver)
}

// SetThrottleResolver wires the plugin download pacing lookup, after the plugin
// manager exists. See DownloadManager.policyResolver for why this follows the
// setter shape rather than ManagerConfig. nil and ok=false both leave the gate
// inert: plugins that declare no limits, and person downloads, must behave as
// they did before this feature.
func (dm *DownloadManager) SetThrottleResolver(r ThrottleResolver) {
	if r != nil {
		dm.throttleResolver.Store(r)
	}
}

func (dm *DownloadManager) currentThrottleResolver() ThrottleResolver {
	v := dm.throttleResolver.Load()
	if v == nil {
		return nil
	}
	return v.(ThrottleResolver)
}

// baseHTTPClient is the undecorated client one transfer uses. Built per
// download rather than pooled: a policy replaces the dialler, so a client that
// outlived one transfer could serve a connection opened under a policy that no
// longer applies.
//
// It carries no Timeout of its own. The transfer's context holds the overall
// deadline (see downloadWithProgress), and a second, per-request clock set to the
// same limit raced it: whichever fired first decided the reason, and net/http's
// "Client.Timeout or context cancellation" named neither cause.
func (dm *DownloadManager) baseHTTPClient(s DownloadSettings) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DialContext:           (&net.Dialer{Timeout: s.ConnectTimeout()}).DialContext,
			TLSHandshakeTimeout:   s.ConnectTimeout() / 2,
			ResponseHeaderTimeout: s.ConnectTimeout(),
			IdleConnTimeout:       90 * time.Second,
		},
	}
}

func (dm *DownloadManager) createHTTPClient(s DownloadSettings) *http.Client {
	client := dm.baseHTTPClient(s)
	// Per download, and after the transport is built: the policy replaces the
	// dialler, so decorating a client that outlived one transfer would let a
	// pooled connection opened under one policy serve another.
	if dm.clientPolicy != nil {
		client = dm.clientPolicy(client, s.ConnectTimeout())
	}
	return client
}

// currentFfmpegPath resolves the configured ffmpeg, now rather than at
// construction. See ManagerConfig.FfmpegPath.
func (dm *DownloadManager) currentFfmpegPath() string {
	if dm.ffmpegPath == nil {
		return ""
	}
	return dm.ffmpegPath()
}

// cancelableReader stops a read once its context ends. The file it wraps is a
// local one, whose Read blocks on nothing a context could reach.
type cancelableReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *cancelableReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// assembleHLS downloads a streaming playlist and returns the single file it
// assembles to.
//
// The client is the one this transfer already built, decorated with the
// deployment's egress policy. Passing it on is the whole point: a playlist
// names further URLs, and every one of them is fetched under the same policy
// the submitted URL was. ffmpeg is handed local files only and cannot open a
// socket.
//
// Progress is reported through the job's phase counters, the segments of the
// total, because the size of an HLS stream is not known until every segment has
// been fetched: the byte counters carry the bytes received, and TotalSize stays
// -1, which is what the queue already means by "unknown". The caller has reset
// them from the playlist response's own Content-Length, which is the size of a
// few lines of text.
func (dm *DownloadManager) assembleHLS(ctx context.Context, runID uint64, job *DownloadJob, client *http.Client, checkURL func(string) error, base string, head []byte, body io.Reader) (*hls.Result, error) {
	// Guarded because hls reports from each of its segment workers: the
	// throttle is shared mutable state read and written from several
	// goroutines at once.
	var notifyMu sync.Mutex
	var lastNotify time.Time
	var lastPhase string
	var segmentActivity hlsActivityWindow
	// Serializes the durable progress mirror across segment workers. Each
	// mirror takes its snapshot once it holds this, so two workers that both
	// found a notification due cannot commit in the wrong order and leave the
	// Job on the older count and a lost series sample.
	var mirrorMu sync.Mutex
	deps := hls.Deps{
		Client:     client,
		CheckURL:   checkURL,
		FfmpegPath: dm.currentFfmpegPath(),
		TempDir:    dm.hlsTempDir,
		// Live, like every other timeout on this path.
		IdleTimeout: dm.currentSettings().IdleTimeout(),
	}
	// The limits are the deployment's boot config, but the *timeout* is live:
	// an operator lowering remote_overall_timeout at runtime expects it to
	// apply, and the value captured at construction would outlive the change.
	// The context above already carries it; this keeps the package's own bound
	// from being the looser of the two.
	opts := dm.hlsOptions
	if overall := dm.currentSettings().OverallTimeout(); overall > 0 {
		opts.OverallTimeout = overall
	}
	result, err := hls.FetchWithSegmentActivity(ctx, deps, base, head, body, opts,
		func(phase string, done, total, received int64) {
			// Guarded by the attempt, like every other write about this job: a
			// callback unwinding from an abandoned attempt must not relabel the
			// one that replaced it.
			if !job.advanceStreamForRun(runID, phase, done, total, received) {
				return
			}
			// Throttled like the byte progress, and for the same reason: a
			// four-hundred-segment stream would otherwise be four hundred SSE
			// events. A phase change is always sent, since those are rare and
			// are the part a watcher is actually waiting for.
			notifyMu.Lock()
			phaseChanged := phase != lastPhase
			if phaseChanged {
				// Do not carry a read heartbeat across a phase boundary. The HLS
				// producer marks segment-body reads separately from shared-budget
				// bytes, so playlists, keys and maps cannot masquerade as work.
				segmentActivity.reset()
			}
			now := time.Now()
			due := phaseChanged || now.Sub(lastNotify) >= progressNotifyInterval
			activityAt := time.Time{}
			if due {
				lastNotify = now
				lastPhase = phase
				observedAt := segmentActivity.take(now)
				if phase == hls.PhaseSegments {
					activityAt = observedAt
				}
			}
			notifyMu.Unlock()
			if due {
				dm.notifyJob("updated", job)
				mirrorMu.Lock()
				dm.mirrorHLSProgressForRun(job, runID, !activityAt.IsZero(), activityAt)
				mirrorMu.Unlock()
			}
		}, func(activityAt time.Time) {
			notifyMu.Lock()
			if lastPhase == hls.PhaseSegments {
				segmentActivity.record(activityAt)
			}
			notifyMu.Unlock()
		})
	if err != nil {
		return nil, dm.describeFetchError(job.URL, err)
	}

	// The transfer is over by the time Fetch returns, so the job moves to
	// `processing` here rather than at an EOF the progress reader would have
	// seen. Same order as attemptReporter.onComplete: status first, then one
	// notification, never two for one transition.
	job.updateProgressForRun(runID, result.Size, result.Size)
	if job.setStatusForRun(runID, JobStatusProcessing) {
		dm.notifyJob("updated", job)
		// The last segment report was throttled, and the assembled size is new:
		// without this the Job keeps whatever the last report before the mux
		// said, as attemptReporter.onComplete keeps it from doing for a plain
		// transfer.
		dm.mirrorProgressForRun(job, runID)
	}
	return result, nil
}

// describeFetchError renders a transfer failure for the job's error field.
//
// The submitter reads that field. A dial refusal's own text names the address
// the URL resolved to — Go wraps it in *net.OpError, whose prefix carries the
// address whatever we do to our own message — so a refusal is replaced rather
// than annotated. Everything else passes through unchanged.
func (dm *DownloadManager) describeFetchError(url string, err error) error {
	if dm.refusalMessage == nil || err == nil {
		return err
	}
	if msg, ok := dm.refusalMessage(url, err); ok {
		return &policyRefusalError{err: errors.New(msg)}
	}
	return err
}

// attemptReporter is the pair of callbacks one download attempt reports through.
//
// It is a named type and not two closures because that is what makes the guard
// below testable: what has to hold is that a write from an attempt which no longer
// owns the job is dropped, and driving that through a live HTTP transfer means
// landing a control inside the few instructions between EOF and the status write.
// As a type, the same production code the transfer uses can be handed a job a
// control has already taken and asked what it does.
type attemptReporter struct {
	dm    *DownloadManager
	job   *DownloadJob
	runID uint64
	total int64

	// Only ever read and written by the single goroutine performing the reads, which
	// is the one AddResource runs on.
	lastNotify time.Time
}

// progressNotifyInterval throttles per-chunk updates so a fast transfer does not
// flood every SSE client.
const progressNotifyInterval = 500 * time.Millisecond

// onProgress is called on each chunk read.
func (r *attemptReporter) onProgress(downloaded int64) {
	if !r.job.updateProgressForRun(r.runID, downloaded, r.total) {
		return
	}
	if time.Since(r.lastNotify) >= progressNotifyInterval {
		r.lastNotify = time.Now()
		r.dm.notifyJob("updated", r.job)
		r.dm.mirrorProgressForRun(r.job, r.runID)
	}
}

// onComplete is called when the transfer reaches EOF: the bytes are all in, and
// what remains is writing the resource.
//
// The status change comes first and the notification second, which is the order the
// rest of the manager uses and the order this did not: it flushed the final progress
// under the *old* status, then wrote `processing`, then notified again. Two events
// for one transition, the first of them describing a state the job had already left.
func (r *attemptReporter) onComplete() {
	if !r.job.setStatusForRun(r.runID, JobStatusProcessing) {
		return
	}
	r.dm.notifyJob("updated", r.job)
	r.dm.mirrorProgressForRun(r.job, r.runID)
}

// downloadWithProgress performs the HTTP download with progress tracking.
//
// runID is the attempt this download belongs to. Everything it reports about the
// job is stamped with it, so a control that takes the job away mid-transfer — or a
// Resume that starts a second attempt beside this one — is not overwritten by
// callbacks still unwinding.
func (dm *DownloadManager) downloadWithProgress(ctx context.Context, runID uint64, job *DownloadJob) (resource *models.Resource, err error) {
	// Snapshot settings once so all timeout values are consistent for this
	// download and the read-lock is held only briefly.
	s := dm.currentSettings()
	httpClient, checkURL, err := dm.createHTTPClientFor(s, job.PluginName())
	if err != nil {
		return nil, err
	}
	// Every refusal the host check makes is a policy refusal, the submitted URL's
	// and every URL a playlist names alike.
	checkURL = refusingCheck(checkURL)

	// One deadline for the whole transfer, taken before the request. An HLS
	// assembly's own bound starts after this response has arrived, so without
	// this a server could spend the entire permitted time on the playlist and
	// then be granted it again for the segments. Read from live settings, like
	// every other timeout on this path.
	// Zero means "nobody configured one", which every embedder and every test
	// that builds a bare settings provider has. Passing it through would mean
	// "already expired" and refuse every download.
	//
	// The deadline carries its own cause. Whatever notices it first — the request,
	// the body reader, the HLS assembler, the resource writer — reports it in its
	// own words, and the attempt's context is still live because nobody cancelled
	// it; so an error that arrives once the deadline has passed is the limit's, and
	// is reported as the limit.
	if overall := s.OverallTimeout(); overall > 0 {
		attemptCtx := ctx
		var cancelAll context.CancelFunc
		ctx, cancelAll = context.WithTimeoutCause(ctx, overall, &OverallTimeoutError{Limit: overall})
		defer cancelAll()
		defer func() {
			if err == nil || attemptCtx.Err() != nil || ctx.Err() == nil {
				return
			}
			// A verdict the resource writer reached is its own, whenever it lands.
			var existing existingResourceError
			var coded CodedFailure
			if errors.As(err, &existing) || errors.As(err, &coded) {
				return
			}
			var limit *OverallTimeoutError
			if errors.As(context.Cause(ctx), &limit) {
				err = limit
			}
		}()
	}

	// The submitted URL too, not only the ones a playlist goes on to name. A
	// plugin's URL was checked when it was submitted, but a retry replays a
	// stored payload -- possibly long afterwards, possibly in another process,
	// and possibly after an operator narrowed that plugin's network list. The
	// client's decoration would not catch it: it polices addresses and redirect
	// hops, not the allowlist.
	if err := checkURL(job.URL); err != nil {
		return nil, err
	}

	// One decoration, applied before the first request and carried into the
	// HLS assembly below, so the deployment's User-Agent reaches every
	// playlist, key and segment as well as the submitted URL. The job's own
	// headers ride with it and are sent to that URL's host only -- see
	// hostfetch.Decorate, which is where the reason lives.
	//
	// The headers come off the stored creator, which is the payload a retry
	// replays: a download that only worked with a Referer must still work when
	// it is retried months later on another worker.
	httpClient = hostfetch.Decorate(httpClient, s.UserAgent(), job.creator.Headers, job.URL)

	req, err := http.NewRequestWithContext(ctx, "GET", job.URL, nil)
	if err != nil {
		return nil, err
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, dm.describeFetchError(job.URL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, newHTTPStatusError(resp.StatusCode, resp.Status, resp.Header.Get("Retry-After"), time.Now())
	}

	// Get content length if available
	contentLength := resp.ContentLength
	if job.updateProgressForRun(runID, 0, contentLength) {
		dm.notifyJob("updated", job)
	}

	// Wrap with timeout reader for idle detection and cancellation
	timeoutBody := NewTimeoutReaderWithContext(resp.Body, s.IdleTimeout(), ctx)
	defer timeoutBody.Close()

	// An HLS playlist is a list of the media, not the media, so storing what
	// arrived would file a few kilobytes of text as the video. Recognised from
	// the bytes rather than the URL: the endpoints this matters for carry
	// neither an .m3u8 extension nor a playlist content type.
	//
	// The sniff reads off the body, so the non-playlist path has to put those
	// bytes back before the progress reader sees them -- otherwise the first
	// sixty-four bytes of every download are silently dropped.
	head := make([]byte, hls.SniffLen())
	sniffed, sniffErr := io.ReadFull(timeoutBody, head)
	// A short read is ordinary; any other error is the transfer failing.
	// Swallowing it stored whatever had arrived as a complete resource, so a
	// connection dropped ten bytes in produced a ten-byte file the job then
	// reported as a successful download.
	if sniffErr != nil && !errors.Is(sniffErr, io.EOF) && !errors.Is(sniffErr, io.ErrUnexpectedEOF) {
		return nil, dm.describeFetchError(job.URL, sniffErr)
	}
	head = head[:sniffed]

	var progressBody contracts.File
	assembledHLS := false
	if hls.IsPlaylist(head) {
		// The response's Content-Length is the playlist's, a few lines of text;
		// the stream's own size is unknown until its last segment is in.
		if job.updateProgressForRun(runID, 0, -1) {
			dm.notifyJob("updated", job)
		}
		// The URL the playlist was served from, not the one submitted: a
		// redirect moves the base every relative reference resolves against.
		base := job.URL
		if resp.Request != nil && resp.Request.URL != nil {
			base = resp.Request.URL.String()
		}
		assembled, hlsErr := dm.assembleHLS(ctx, runID, job, httpClient, checkURL, base, head, timeoutBody)
		if hlsErr != nil {
			return nil, hlsErr
		}
		defer assembled.Cleanup()
		defer assembled.Body.Close()
		// Through the context: cancelling a job cancels the transfer, and
		// without this the copy of a multi-gigabyte assembled file carried on
		// afterwards and the job completed despite an accepted cancellation.
		progressBody = io.NopCloser(&cancelableReader{ctx: ctx, r: assembled.Body})
		assembledHLS = true
	} else {
		// Wrap with progress reader
		reporter := &attemptReporter{dm: dm, job: job, runID: runID, total: contentLength}
		progressBody = NewProgressReader(io.MultiReader(bytes.NewReader(head), timeoutBody), reporter.onProgress, reporter.onComplete)
	}

	// The stored file name and the resource's display name are different things,
	// and conflating them lost the Name the user typed: the worker built one
	// value for both, never consulting creator.Name. AddRemoteResource (the
	// foreground path) has always preferred creator.Name, so this mirrors it.
	// With neither given, the name is the one the response carries (see
	// hostfetch.FileName), which the foreground path uses too.
	fileName := job.creator.FileName
	if fileName == "" {
		fileName = hostfetch.FileName(resp, job.URL)
	}
	fileName = trimResourceName(fileName)

	name := trimResourceName(job.creator.Name)
	if name == "" {
		name = fileName
	}

	// The names follow the bytes, which are MP4 whatever the URL said: an
	// assembled video still called "index.m3u8" misdescribes itself everywhere
	// it is listed, served or downloaded again. Applied to the local values
	// rather than to job.creator, which is the payload the history row stores
	// and a retry replays.
	if assembledHLS {
		fileName = hls.OutputName(fileName)
		name = hls.OutputName(name)
	}

	// Use existing AddResource logic
	originalName := job.creator.OriginalName
	if originalName == "" {
		originalName = job.URL
	}
	originalLocation := job.creator.OriginalLocation
	if originalLocation == "" {
		originalLocation = job.URL
	}

	// Create the resource as the submitting user. Background jobs run on the
	// unscoped singleton context, which would otherwise stamp CreatedByUserId NULL
	// under auth-on, and would deduplicate the bytes against resources outside a
	// group-limited submitter's subtree: the targets were validated at enqueue, but
	// which existing resource holds these bytes is only known now. Under no-auth
	// ownerUserID is nil and the stamp callback's default actor (root) applies
	// instead.
	creator := dm.resourceCtx
	if oid := job.GetOwnerUserID(); oid != nil && *oid != 0 {
		if binder, ok := dm.resourceCtx.(actorResourceCreator); ok {
			creator = binder.WithActorUserID(*oid)
		}
	}

	resourceQuery := &query_models.ResourceCreator{
		ResourceQueryBase: query_models.ResourceQueryBase{
			Name:               name,
			Description:        job.creator.Description,
			OwnerId:            job.creator.OwnerId,
			Groups:             job.creator.Groups,
			Tags:               job.creator.Tags,
			Notes:              job.creator.Notes,
			Meta:               job.creator.Meta,
			ContentCategory:    job.creator.ContentCategory,
			Category:           job.creator.Category,
			ResourceCategoryId: job.creator.ResourceCategoryId,
			OriginalName:       originalName,
			OriginalLocation:   originalLocation,
			Width:              job.creator.Width,
			Height:             job.creator.Height,
			SeriesSlug:         job.creator.SeriesSlug,
			SeriesId:           job.creator.SeriesId,
		},
		// BH-023: same omission as the foreground path. It matters more here,
		// because the submitted creator is persisted as the history payload and
		// replayed on retry -- dropping it only here would have made a retried
		// download land somewhere other than the original.
		PathName: job.creator.PathName,
	}
	if ref, ok := job.CanonicalExecution(); ok {
		canonicalCreator, ok := creator.(CanonicalResourceCreator)
		if !ok {
			return nil, fmt.Errorf("canonical download %s requires a receipt-capable resource creator", ref.JobID)
		}
		return canonicalCreator.AddResourceForJob(ref.JobID, job.GetOwnerUserID(), progressBody, fileName, resourceQuery)
	}
	return creator.AddResource(progressBody, fileName, resourceQuery)
}

// Cancel cancels a download job by ID.
//
// UI bug hunt 2026-07-29, finding 2: this gated on IsActive(), which excludes
// `paused`, so a paused download could never be abandoned — the answer was
// "job %s already finished" and the handler turned that into a 404. A paused job
// is cancellable now, and the two refusals are typed so the handler can tell a
// missing job from a state conflict.
func (dm *DownloadManager) Cancel(jobID string) error {
	job, err := dm.lookup(jobID)
	if err != nil {
		return err
	}

	if job.isManaged() {
		status, cancel, ok := job.claimManagedCancel()
		if !ok {
			return &StateConflictError{JobID: jobID, Action: "cancelled", Status: status}
		}
		// The callback reaches the durable dispatcher and may re-enter this job.
		// Invoke it only after every manager/job lock has been released.
		if err := cancel("Cancelled"); err != nil {
			job.rollbackManagedCancel()
			return err
		}
		return nil
	}

	// One atomic step: whether the job may be cancelled, whether it was paused, and
	// the terminal write the paused case needs are all decided under the job's own
	// lock. Deciding from a second status read is what let a concurrent Pause land in
	// between and overwrite an accepted cancellation — see DownloadJob.claimCancel.
	prev, snap, ok := job.claimCancel(time.Now())
	if !ok {
		return &StateConflictError{JobID: jobID, Action: "cancelled", Status: prev}
	}

	// The cancellation itself happened inside claimCancel, under the job's lock: doing
	// it here left a gap in which a Resume could swap the context out, so the cancel
	// landed on the new attempt and the old one kept running.
	//
	// A paused job has no goroutine left to notice any of this — Pause cancelled its
	// context and processJob returned — so the notification has to happen here, or
	// the panel would keep showing "Paused" with a Cancel button that appeared to do
	// nothing. An active job's worker notifies when it unwinds.
	if prev == JobStatusPaused {
		dm.notifyJob("updated", job)
		// claimCancel stamped the terminal state itself, so this is the write the
		// worker would otherwise have recorded — there is no worker left to do it.
		dm.mirrorFinished(job)
		dm.recordTerminal(job, snap)
		dm.emitJobEvent(job, snap)
	}
	return nil
}

// Pause pauses a download job by ID
func (dm *DownloadManager) Pause(jobID string) error {
	job, err := dm.lookup(jobID)
	if err != nil {
		return err
	}
	if job.isManaged() {
		return &StateConflictError{JobID: jobID, Action: "paused", Status: job.GetStatus()}
	}

	// The status is written before the context is cancelled, and both the check and
	// that write are one step, so the goroutine cannot see the cancellation before
	// the status — nor can a Cancel slip between them.
	status, ok := job.claimPause()
	if !ok {
		return &StateConflictError{JobID: jobID, Action: "paused", Status: status}
	}

	dm.notifyJob("updated", job)
	// The durable Job is told when the attempt this stopped has exited
	// (confirmHeldAttempt), not here: until then the attempt may still be saving a
	// file, and the Job keeps its claim while it can.

	return nil
}

// HoldRecord is what the durable Job made of a hold the queue told it about.
type HoldRecord int

const (
	// HoldNotRecorded: the Job is not paused by the hold. Its execution moved on
	// (the fence refused the write), or the write failed. The hold stays
	// unconfirmed; a pause asked again publishes it again (PauseSettled).
	HoldNotRecorded HoldRecord = iota
	// HoldRecorded: the Job is paused, by this hold, under the attempt's
	// execution.
	HoldRecorded
	// HoldCancelled: a cancellation recorded against the Job won, and the Job
	// ended cancelled. The queue entry follows it.
	HoldCancelled
)

// confirmHeldAttempt confirms a pause to the durable Job once the attempt it
// stopped has exited. The Job is then paused, and its Resume starts the transfer
// again from the beginning, since the queue keeps no partial bytes; how the hold is
// recorded is the mirror's decision.
func (dm *DownloadManager) confirmHeldAttempt(job *DownloadJob, runID uint64) {
	held, ok := job.settleHeldAttempt(runID)
	if !ok {
		return
	}
	if holdPublicationHookForTest != nil {
		holdPublicationHookForTest(job)
	}
	dm.publishHold(job, held)
}

// publishHold tells the durable Job about a settled hold, under the execution the
// attempt ran for, and applies the Job's answer. A job with no durable Job has
// nobody to tell, and its hold is recorded as it settles.
func (dm *DownloadManager) publishHold(job *DownloadJob, held heldAttempt) {
	record := HoldRecorded
	if held.canonical && job.Source == JobSourceDownload && job.runFn == nil {
		if sink := dm.currentCanonicalSink(); sink != nil {
			record = sink.DownloadHeld(held.ref, held.snapshot)
		}
	}
	dm.applyHoldRecord(job, held.run, record)
	job.markHoldPublished(held.run)
}

// ApplyHoldRecord applies the durable Job's answer to a hold that the dispatch
// owning the execution executionToken names wrote itself, because the queue's
// own publication had not landed. It applies only while that execution is the
// one attached to the job and the hold is still the current one.
func (dm *DownloadManager) ApplyHoldRecord(job *DownloadJob, executionToken string, record HoldRecord) {
	if run, ok := job.holdOfExecution(executionToken); ok {
		dm.applyHoldRecord(job, run, record)
	}
}

// applyHoldRecord makes the queue entry agree with what the durable Job made of
// the hold of the given attempt. Nothing but the Job's answer confirms a hold: a
// refused or failed write leaves it unconfirmed, so the person who asked is not
// told "paused" about a Job that is not.
func (dm *DownloadManager) applyHoldRecord(job *DownloadJob, runID uint64, record HoldRecord) {
	switch record {
	case HoldRecorded:
		job.markHoldRecorded(runID)
	case HoldCancelled:
		// A cancellation ended the Job while the hold was being told to it. The
		// entry is cancelled too, rather than left paused behind a Resume the Job
		// refuses. The Job already has its outcome, so nothing is mirrored back.
		if snap, ok := job.claimCancelOfHold(runID, time.Now()); ok {
			dm.notifyJob("updated", job)
			dm.recordTerminal(job, snap)
			dm.emitJobEvent(job, snap)
		}
	}
}

// holdPublicationHookForTest runs between a hold's settlement and its publication,
// so a test can land a Resume in that gap.
var holdPublicationHookForTest func(*DownloadJob)

// SetHoldPublicationHookForTest installs a function run between a hold's
// settlement and its publication, and returns what restores the previous one. It
// is for tests that land a Resume in that gap.
func SetHoldPublicationHookForTest(hook func(queueJobID string)) func() {
	previous := holdPublicationHookForTest
	if hook == nil {
		holdPublicationHookForTest = nil
	} else {
		holdPublicationHookForTest = func(job *DownloadJob) { hook(job.ID) }
	}
	return func() { holdPublicationHookForTest = previous }
}

// pauseSettleWaitPoll is how often PauseSettled looks at the hold.
const pauseSettleWaitPoll = 10 * time.Millisecond

// PauseSettled pauses a download and answers once the hold is recorded: the
// attempt the pause stopped has exited and the durable Job is paused by it. A
// caller that acts on the answer (a legacy client resuming or cancelling next)
// then finds the Job paused. A hold not recorded within wait answers a
// *HoldPendingError; a download that completed or ended instead (a pause that
// landed after its file was saved, or a cancellation that won) answers a
// *StateConflictError naming what it became.
//
// Asking again is safe. A download already paused answers the same way once its
// hold is recorded, and a hold whose publication did not land is published again
// first, under the execution it settled with.
func (dm *DownloadManager) PauseSettled(jobID string, wait time.Duration) error {
	job, err := dm.lookup(jobID)
	if err != nil {
		return err
	}
	if err := dm.Pause(jobID); err != nil {
		var conflict *StateConflictError
		if !errors.As(err, &conflict) || conflict.Status != JobStatusPaused {
			return err
		}
		if held, ok := job.unrecordedHold(); ok {
			dm.publishHold(job, held)
		}
	}
	deadline := time.Now().Add(wait)
	for {
		status, recorded := job.holdAnswer()
		if recorded {
			return nil
		}
		if status != JobStatusPaused {
			return &StateConflictError{JobID: jobID, Action: "paused", Status: status}
		}
		if !time.Now().Before(deadline) {
			return &HoldPendingError{JobID: jobID}
		}
		time.Sleep(pauseSettleWaitPoll)
	}
}

// Resume resumes a paused download job by ID
func (dm *DownloadManager) Resume(jobID string) error {
	// The registry's read lock is held across the claim and the start, which is what
	// makes "a job that is running is in the queue" true: ClearFinished and
	// cleanupOldJobs both take the write lock, and either of them landing between the
	// lookup and the claim would leave a worker running on a job no longer in the map
	// — unlistable, uncancellable and never retired.
	dm.mu.RLock()
	defer dm.mu.RUnlock()
	return dm.resumeLocked(jobID, false)
}

// ResumeExclusive resumes a paused download unless another entry is fetching its
// URL, which it answers with a *URLActiveError. The check and the start are one
// step under the registry's write lock, the lock an exclusive submission takes, so
// neither can start a second transfer of the URL between the other's check and
// its start.
func (dm *DownloadManager) ResumeExclusive(jobID string) error {
	dm.mu.Lock()
	defer dm.mu.Unlock()
	return dm.resumeLocked(jobID, true)
}

// resumeLocked is Resume's body, with dm.mu held (read or write).
func (dm *DownloadManager) resumeLocked(jobID string, exclusiveURL bool) error {
	job, exists := dm.jobs[jobID]
	if !exists {
		return &NotFoundError{JobID: jobID}
	}
	if job.isManaged() {
		return &StateConflictError{JobID: jobID, Action: "resumed", Status: job.GetStatus()}
	}
	if exclusiveURL {
		opts := SubmissionOptions{}
		if job.CanonicalJobID != "" {
			opts.Canonical = &CanonicalRef{JobID: job.CanonicalJobID}
		}
		if live := dm.activeEntryForURLLocked(job.GetURL(), opts); live != "" && live != job.ID {
			return &URLActiveError{JobID: live}
		}
	}

	// The context is built before the claim and discarded if the claim loses, so the
	// status change and the context installation stay one atomic step.
	ctx, cancel := context.WithCancel(context.Background())
	status, ok := job.claimResume(ctx, cancel)
	if !ok {
		cancel() // don't leak the context we just built
		return &StateConflictError{JobID: jobID, Action: "resumed", Status: status}
	}

	dm.startWorker(job)

	dm.notifyJob("updated", job)

	return nil
}

// Retry retries a failed or cancelled download job by ID
func (dm *DownloadManager) Retry(jobID string) error {
	// Read-locked across the claim and the start, for the reason Resume gives: a
	// ClearFinished between the two would start a worker on a job that is no longer in
	// the queue. Retry is the exposed one, because the states it accepts (failed,
	// cancelled) are exactly the states ClearFinished removes.
	dm.mu.RLock()
	defer dm.mu.RUnlock()
	return dm.retryLocked(jobID, false)
}

// RetryExclusive retries a failed or cancelled download unless another entry is
// fetching its URL, which it answers with a *URLActiveError. The check and the
// start are one step under the registry's write lock, as in ResumeExclusive, so
// two retries of one URL, or a retry and any other start, cannot both pass the
// check and both transfer it.
func (dm *DownloadManager) RetryExclusive(jobID string) error {
	dm.mu.Lock()
	defer dm.mu.Unlock()
	return dm.retryLocked(jobID, true)
}

// retryLocked is Retry's body, with dm.mu held (read or write).
func (dm *DownloadManager) retryLocked(jobID string, exclusiveURL bool) error {
	job, exists := dm.jobs[jobID]
	if !exists {
		return &NotFoundError{JobID: jobID}
	}
	if job.isManaged() {
		return &StateConflictError{JobID: jobID, Action: "retried", Status: job.GetStatus()}
	}
	// Work a durable Job owns is retried through the control plane, never here. In place it
	// would rewrite one attempt as another under the same Job — no lineage, no new token
	// and no capacity admission for the transfer it started — which is the immutable-lineage
	// contract ADR 0007 states. The legacy door is for ids from before a Job existed.
	if ref, ok := job.CanonicalExecution(); ok && ref.JobID != "" {
		return &CanonicalJobError{JobID: jobID, Canonical: ref.JobID, Action: "retried"}
	}
	if exclusiveURL && job.runFn == nil {
		if live := dm.activeEntryForURLLocked(job.GetURL(), SubmissionOptions{}); live != "" && live != job.ID {
			return &URLActiveError{JobID: live}
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	status, ok := job.claimRetry(ctx, cancel)
	if !ok {
		cancel()
		return &StateConflictError{JobID: jobID, Action: "retried", Status: status}
	}

	dm.startWorker(job)

	dm.notifyJob("updated", job)

	return nil
}

// lookup resolves a job id against the registry. The manager's lock covers the map
// only; the job's own state is claimed separately by the caller.
func (dm *DownloadManager) lookup(jobID string) (*DownloadJob, error) {
	dm.mu.RLock()
	job, exists := dm.jobs[jobID]
	dm.mu.RUnlock()

	if !exists {
		return nil, &NotFoundError{JobID: jobID}
	}
	return job, nil
}

// startWorker dispatches a job to the processor its kind needs. runFn is set at
// construction and never reassigned, so reading it needs no lock; the caller
// holds dm.mu (read or write) for registerWorker's sake.
func (dm *DownloadManager) startWorker(job *DownloadJob) {
	if job.runFn != nil {
		dm.startGenericWorker(job)
	} else {
		dm.startDownloadWorker(job)
	}
}

// GetJobs returns a point-in-time copy of every job, in order.
//
// Copies and not the live jobs: both callers are HTTP handlers that JSON-encode the
// result on their own goroutine, holding no job lock, while workers write progress
// and status. GetJob still hands back the live job, because its caller needs the
// object rather than a listing of it.
func (dm *DownloadManager) GetJobs() []*DownloadJob {
	dm.mu.RLock()
	defer dm.mu.RUnlock()

	result := make([]*DownloadJob, 0, len(dm.jobOrder))
	for _, id := range dm.jobOrder {
		if job, exists := dm.jobs[id]; exists {
			result = append(result, job.Snapshot())
		}
	}
	return result
}

// GetJob returns a specific job by ID
func (dm *DownloadManager) GetJob(jobID string) (*DownloadJob, bool) {
	dm.mu.RLock()
	defer dm.mu.RUnlock()
	job, exists := dm.jobs[jobID]
	return job, exists
}

// downloadQueueStatusTerminal reports whether a queue status is one the queue
// retires on its own.
func downloadQueueStatusTerminal(status JobStatus) bool {
	switch status {
	case JobStatusCompleted, JobStatusFailed, JobStatusCancelled:
		return true
	default:
		return false
	}
}

// GetJobByCanonicalJobID returns the queue entry publishing into one durable Job,
// if this process still holds it.
//
// The whole registry is scanned rather than indexed, deliberately: the queue is
// bounded by MaxQueueSize, and a second index is a second thing to keep in step
// with eviction, ClearFinished, RemoveFinished and a retry that replaces an id —
// every one of which is a place an index drifts from the map it describes.
func (dm *DownloadManager) GetJobByCanonicalJobID(canonicalJobID string) (*DownloadJob, bool) {
	if canonicalJobID == "" {
		return nil, false
	}
	dm.mu.RLock()
	defer dm.mu.RUnlock()
	for _, id := range dm.jobOrder {
		job, exists := dm.jobs[id]
		if !exists {
			continue
		}
		if job.CanonicalJobID == canonicalJobID {
			return job, true
		}
	}
	return nil, false
}

// NotifyJobUpdatedByCanonicalJobID broadcasts an update for the queue entry that
// publishes into one durable Job, if this process still holds that entry. The
// event carries the entry's legacy id; consumers must resolve that id through
// their current compatibility projection before exposing the row.
func (dm *DownloadManager) NotifyJobUpdatedByCanonicalJobID(canonicalJobID string) bool {
	job, found := dm.GetJobByCanonicalJobID(canonicalJobID)
	if !found {
		return false
	}
	dm.notifyJob("updated", job)
	return true
}

// NewJobID returns a fresh legacy queue id.
//
// Exported because an admission path that accepts a durable Job before it submits
// has to name the queue entry it is about to create — the other order, generating
// the id inside the queue and recording it afterwards, would leave a Job whose id
// nothing in the panel answers to until the second write landed.
func NewJobID() string { return generateShortID() }

// SetCanonicalSink installs the mirror the queue publishes each canonical
// transfer's lifecycle through. See CanonicalSink.
func (dm *DownloadManager) SetCanonicalSink(sink CanonicalSink) {
	dm.mu.Lock()
	defer dm.mu.Unlock()
	dm.canonicalSink = sink
}

func (dm *DownloadManager) currentCanonicalSink() CanonicalSink {
	dm.mu.RLock()
	defer dm.mu.RUnlock()
	return dm.canonicalSink
}

// mirrorProgress publishes one nonterminal observation of a canonical transfer.
//
// It is a no-op for every job that has no canonical execution — the CLI's queue,
// the package's own tests, and every non-download source — and its error is
// deliberately not propagated: the mirror is a record about a download, and a
// record that cannot be written must not change what the download does.
func (dm *DownloadManager) mirrorProgressForRun(job *DownloadJob, runID uint64) {
	dm.mirrorForRun(job, runID, func(sink CanonicalSink, ref CanonicalRef, snap *DownloadJob) error {
		return sink.DownloadProgress(ref, snap)
	})
}

// mirrorHLSProgressForRun mirrors the throttled segment snapshot with the
// activity pulse accumulated by assembleHLS. The hint is carried on the copy
// handed to the durable sampler; it never becomes queue state or public JSON.
func (dm *DownloadManager) mirrorHLSProgressForRun(job *DownloadJob, runID uint64, active bool, activityAt time.Time) {
	dm.mirrorForRun(job, runID, func(sink CanonicalSink, ref CanonicalRef, snap *DownloadJob) error {
		snap.ProgressActivity = active
		snap.ProgressActivityAt = time.Time{}
		if active {
			snap.ProgressActivityAt = activityAt
		}
		return sink.DownloadProgress(ref, snap)
	})
}

// mirrorFinished publishes one transfer's terminal outcome.
func (dm *DownloadManager) mirrorFinished(job *DownloadJob) {
	dm.mirror(job, func(sink CanonicalSink, ref CanonicalRef, snap *DownloadJob) error {
		return sink.DownloadFinished(ref, snap)
	})
}

// mirrorInterrupted hands a transfer the deployment's shutdown stopped back to its
// Job (see CanonicalSink.DownloadInterrupted).
func (dm *DownloadManager) mirrorInterruptedForRun(job *DownloadJob, runID uint64) {
	dm.mirrorForRun(job, runID, func(sink CanonicalSink, ref CanonicalRef, snap *DownloadJob) error {
		return sink.DownloadInterrupted(ref, snap)
	})
}

// mirror is the one place a canonical ref is read, the sink is looked up, and the
// snapshot is taken — so no mirror can publish under a job's live pointer or
// forget to be a no-op for a job without an execution.
// mirrorForRun is mirror for a write an attempt makes while it runs: it publishes
// only while that attempt still owns the job, under the execution read with that
// check (canonicalForRun), so an attempt a pause stopped and a resume replaced
// never speaks for the one that replaced it. An attempt's outcome is published
// with mirror, after the stamp that the same ownership check fences.
func (dm *DownloadManager) mirrorForRun(job *DownloadJob, runID uint64, publish func(CanonicalSink, CanonicalRef, *DownloadJob) error) {
	if job == nil || job.Source != JobSourceDownload || job.runFn != nil {
		return
	}
	ref, ok := job.canonicalForRun(runID)
	if !ok {
		return
	}
	sink := dm.currentCanonicalSink()
	if sink == nil {
		return
	}
	_ = publish(sink, ref, job.Snapshot())
}

func (dm *DownloadManager) mirror(job *DownloadJob, publish func(CanonicalSink, CanonicalRef, *DownloadJob) error) {
	if job == nil || job.Source != JobSourceDownload || job.runFn != nil {
		return
	}
	ref, ok := job.CanonicalExecution()
	if !ok {
		return
	}
	sink := dm.currentCanonicalSink()
	if sink == nil {
		return
	}
	_ = publish(sink, ref, job.Snapshot())
}

// Subscribe creates a channel that receives job events
func (dm *DownloadManager) Subscribe() (<-chan JobEvent, func()) {
	ch := make(chan JobEvent, 100)

	dm.subscribersMu.Lock()
	dm.subscribers[ch] = struct{}{}
	dm.subscribersMu.Unlock()

	unsubscribe := func() {
		dm.subscribersMu.Lock()
		delete(dm.subscribers, ch)
		dm.subscribersMu.Unlock()
		close(ch)
	}

	return ch, unsubscribe
}

// notifyJob broadcasts a change to one job as a point-in-time copy.
//
// The copy is the point. JobEvent.Job used to be the live job on every download
// path — generic_job.go already snapshotted, which is how the inconsistency was
// visible — and the SSE handler marshals it on its own goroutine with no lock. That
// is a data race in the plain sense (the -race detector flags it), and its readable
// consequence is a payload assembled from two different instants: a Progress from
// after an update beside the TotalSize and ProgressPercent from before it. Warnings
// is worse, because marshalling a slice header while another goroutine appends to it
// can read a length that does not match the array.
//
// Taking the copy and publishing it are one step, under notifyMu, so subscribers
// receive the snapshots in the order they were taken. A copy is a statement about one
// instant, and two goroutines that snapshot in one order and publish in the other
// deliver a stale statement last — which the live pointer could not do, because it
// always marshalled the present. Concretely: a progress callback snapshots
// `downloading`, a Pause claims `paused` and publishes, then the callback publishes
// its older copy. The panel is left showing a running download with no Resume, and
// nothing repairs it, because the worker's terminal write is correctly suppressed on
// a paused job. So the snapshot fix needs an ordering fix beside it — the same
// coupling as the "added" ordering in Submit.
func (dm *DownloadManager) notifyJob(eventType string, job *DownloadJob) {
	dm.notifyMu.Lock()
	defer dm.notifyMu.Unlock()
	dm.notifySubscribers(JobEvent{Type: eventType, Job: job.Snapshot()})
}

// notifySubscribers sends an event to all subscribers
func (dm *DownloadManager) notifySubscribers(event JobEvent) {
	dm.subscribersMu.RLock()
	defer dm.subscribersMu.RUnlock()

	for ch := range dm.subscribers {
		select {
		case ch <- event:
		default:
			// Channel full, skip (subscriber is slow)
		}
	}
}

// cleanupLoop periodically removes old completed jobs
func (dm *DownloadManager) cleanupLoop() {
	for {
		select {
		case <-dm.cleanupTicker.C:
			dm.cleanupOldJobs()
		case <-dm.done:
			return
		}
	}
}

// cleanupOldJobs removes jobs that completed more than jobRetention ago
// and paused jobs older than PausedJobRetentionDuration. It also calls
// exportSweepFn (if set) to purge expired export tars from disk.
func (dm *DownloadManager) cleanupOldJobs() {
	// Read the export retention outside the main lock to avoid a lock-order
	// concern (currentSettings takes mu.RLock, cleanupOldJobs takes mu.Lock).
	exportRetention := dm.currentSettings().ExportRetention()

	dm.mu.Lock()

	baseRetention := dm.jobRetention
	if baseRetention <= 0 {
		baseRetention = JobRetentionDuration
	}
	pausedCutoff := time.Now().Add(-PausedJobRetentionDuration)
	newOrder := make([]string, 0, len(dm.jobOrder))

	for _, id := range dm.jobOrder {
		job := dm.jobs[id]
		shouldRemove := false

		// Remove completed/failed/cancelled jobs after the appropriate retention
		// period. Completed export jobs use exportRetention (which matches how
		// long the tar file stays on disk); all other terminal jobs use the
		// shorter jobRetention. Failed/cancelled export jobs have no downloadable
		// tar, so they also fall back to jobRetention.
		if completedAt := job.GetCompletedAt(); completedAt != nil {
			retention := baseRetention
			if job.Source == JobSourceGroupExport && job.Status == JobStatusCompleted && exportRetention > 0 {
				retention = exportRetention
			}
			if completedAt.Before(time.Now().Add(-retention)) {
				shouldRemove = true
			}
		}

		// Remove paused jobs after longer retention period (based on creation time)
		if job.GetStatus() == JobStatusPaused && job.CreatedAt.Before(pausedCutoff) {
			shouldRemove = true
		}

		if shouldRemove {
			delete(dm.jobs, id)
			dm.notifyJob("removed", job)
		} else {
			newOrder = append(newOrder, id)
		}
	}

	dm.jobOrder = newOrder
	sweepFn := dm.exportSweepFn
	historySweep := dm.historySweepFn

	dm.mu.Unlock()

	// Sweep expired export tars from disk outside the lock (involves I/O).
	if sweepFn != nil {
		sweepFn()
	}

	// Likewise for expired download-history rows, which is a database write and
	// reads its retention windows from the live settings on every call.
	if historySweep != nil {
		historySweep()
	}
}

// ShuttingDown reports whether this queue has begun stopping, which is the moment
// its active entries are cancelled.
//
// It exists for a caller that owns a durable Job behind one of those entries: a
// cancellation the *deployment's own shutdown* causes is not an outcome of the work.
// The process is going away and the Job is left exactly as it is — running, claimed,
// with its lease — for whichever process takes over to reconcile from the evidence
// the executor left behind. Recording `cancelled` there would end a Job that the
// next process could still settle from its archive, its plan or the row it wrote.
func (dm *DownloadManager) ShuttingDown() bool {
	select {
	case <-dm.done:
		return true
	default:
		return false
	}
}

// Shutdown gracefully shuts down the download manager.
//
// Stopping the process is not a decision about any download, so nothing this does
// is recorded as a cancellation. Every running attempt is stopped with that fact
// recorded on its job (claimShutdownStop), and its worker hands the work back when
// it unwinds (handOverStoppedForShutdown). A paused download has no worker left: one
// a durable Job owns stays held with that Job, whose Resume starts it again after
// the restart, and one no Job owns is recorded as stopped here, because the queue
// is memory and its history row is the only record that outlives the process.
func (dm *DownloadManager) Shutdown() {
	close(dm.done)
	dm.cleanupTicker.Stop()

	var paused []*DownloadJob
	dm.mu.Lock()
	for _, job := range dm.jobs {
		if job.claimShutdownStop() {
			continue
		}
		if job.GetStatus() == JobStatusPaused {
			paused = append(paused, job)
		}
	}
	dm.mu.Unlock()

	for _, job := range paused {
		if _, owned := job.CanonicalExecution(); owned {
			continue
		}
		if snap, ok := job.claimHeldShutdown(stoppedForShutdownMessage, time.Now()); ok {
			dm.notifyJob("updated", job)
			dm.recordTerminal(job, snap)
			dm.emitJobEvent(job, snap)
		}
	}

	// Then wait for the workers to stamp and record what the cancellation did to
	// them. Bounded, because a worker blocked in a read that ignores its context
	// must not hold a deployment open: the drain is a best effort at not losing the
	// record of a download an operator's restart interrupted.
	drained := make(chan struct{})
	go func() {
		dm.workers.Wait()
		close(drained)
	}()
	select {
	case <-drained:
	case <-time.After(ShutdownDrainTimeout):
	}
}

// ClearFinished removes every terminal job (completed, failed or cancelled) the
// caller may see and returns the ids that went. Pending, downloading, processing and
// **paused** jobs are kept: a paused job is not finished, and dropping one would
// discard a half-transferred download silently.
//
// It returns the ids rather than a count because the caller has to tell its own
// panel what to stop showing, and only this function knows: the browser decides
// which rows are finished before the request goes out, while this decides at
// handling time. A job that crossed into a terminal state inside that window is
// cleared here and unknown to the client — review remediation finding 2.
//
// UI bug hunt 2026-07-29, finding 40: there was no way at all to dismiss a
// finished job. The panel accumulated 20 permanent entries across sessions
// (completed downloads, completed exports, failed imports) and the only thing
// that ever removed one was the retention sweep, hours later.
//
// visible is the caller's RBAC predicate, given each job's owner id: with -auth on
// a non-admin sees only the jobs it submitted, so "Clear completed" must not reach
// anyone else's.
func (dm *DownloadManager) ClearFinished(visible func(owner *uint) bool) []string {
	var removed []*DownloadJob
	ids := make([]string, 0)

	dm.mu.Lock()
	newOrder := make([]string, 0, len(dm.jobOrder))
	for _, id := range dm.jobOrder {
		job := dm.jobs[id]
		if job == nil {
			continue
		}
		status := job.GetStatus()
		terminal := status == JobStatusCompleted || status == JobStatusFailed || status == JobStatusCancelled
		if terminal && (visible == nil || visible(job.GetOwnerUserID())) {
			delete(dm.jobs, id)
			removed = append(removed, job)
			// The map key rather than job.ID: same value, and it needs no lock.
			ids = append(ids, id)
			continue
		}
		newOrder = append(newOrder, id)
	}
	dm.jobOrder = newOrder
	dm.mu.Unlock()

	// Notified outside the lock: notifySubscribers takes no lock of its own but
	// subscribers run on other goroutines, and cleanupOldJobs is the only other
	// place that removes jobs — it notifies under the lock, which this deliberately
	// does not copy.
	for _, job := range removed {
		dm.notifyJob("removed", job)
	}

	return ids
}

// RemoveFinished removes the named terminal jobs the caller may see, and reports
// which ids went.
//
// ClearFinished is all-or-nothing, and the /downloads page needs the other shape:
// deleting one history row has to take the matching queue entry with it, or the
// SSE stream's `init` replay puts the row back on the next reconnect — the page
// would say a download was deleted and the cockpit would keep showing it.
//
// Active and paused jobs are left alone and simply not reported as removed, so a
// caller can tell the difference: a paused job holds a half-transferred download,
// and the answer to "delete this" is "cancel it first", not a silent discard.
//
// visible is the caller's RBAC predicate, as in ClearFinished.
func (dm *DownloadManager) RemoveFinished(jobIDs []string, visible func(owner *uint) bool) []string {
	if len(jobIDs) == 0 {
		return nil
	}
	wanted := make(map[string]struct{}, len(jobIDs))
	for _, id := range jobIDs {
		wanted[id] = struct{}{}
	}

	var removed []*DownloadJob
	ids := make([]string, 0, len(jobIDs))

	dm.mu.Lock()
	newOrder := make([]string, 0, len(dm.jobOrder))
	for _, id := range dm.jobOrder {
		job := dm.jobs[id]
		if job == nil {
			continue
		}
		if _, want := wanted[id]; want {
			status := job.GetStatus()
			terminal := status == JobStatusCompleted || status == JobStatusFailed || status == JobStatusCancelled
			if terminal && (visible == nil || visible(job.GetOwnerUserID())) {
				delete(dm.jobs, id)
				removed = append(removed, job)
				ids = append(ids, id)
				continue
			}
		}
		newOrder = append(newOrder, id)
	}
	dm.jobOrder = newOrder
	dm.mu.Unlock()

	// Outside the lock, for the reason ClearFinished gives.
	for _, job := range removed {
		// Marked before the notification, so the flag is set as early as the job is
		// out of the registry: this is the history delete, and a terminal write for
		// this job that is still on its way to the store must not put back the row
		// the user just deleted.
		job.markDiscarded()
		dm.notifyJob("removed", job)
	}

	return ids
}

// ActiveCount returns the number of active (non-completed) jobs
func (dm *DownloadManager) ActiveCount() int {
	dm.mu.RLock()
	defer dm.mu.RUnlock()

	count := 0
	for _, job := range dm.jobs {
		if job.IsActive() {
			count++
		}
	}
	return count
}
