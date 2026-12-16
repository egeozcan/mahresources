package application_context

import (
	"context"
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"mahresources/auth"
	"mahresources/jobs"
	"mahresources/models"
	"mahresources/models/query_models"

	"github.com/spf13/afero"
)

// flakyPlanFs fails Stat and Rename of one path a set number of times, the way a
// storage layer that is briefly unavailable does.
type flakyPlanFs struct {
	afero.Fs
	path        string
	statFails   atomic.Int32
	renameFails atomic.Int32
}

var errStorageDown = errors.New("storage unavailable")

func (f *flakyPlanFs) Stat(name string) (os.FileInfo, error) {
	if name == f.path && f.statFails.Load() != 0 {
		if f.statFails.Load() > 0 {
			f.statFails.Add(-1)
		}
		return nil, errStorageDown
	}
	return f.Fs.Stat(name)
}

func (f *flakyPlanFs) Rename(oldname, newname string) error {
	if oldname == f.path && f.renameFails.Load() != 0 {
		if f.renameFails.Load() > 0 {
			f.renameFails.Add(-1)
		}
		return errStorageDown
	}
	return f.Fs.Rename(oldname, newname)
}

func restoreFixture(t *testing.T) (*MahresourcesContext, jobs.Execution, *importApplyJobInput, string, string) {
	t.Helper()
	ctx := newJobHarnessContext(t, false)
	input := &importApplyJobInput{ParseHandle: "imp-storage-1"}
	execution := jobs.Execution{JobID: "job-storage-1"}
	mine := importConsumedPlanPathFor(input.ParseHandle, execution.JobID)
	if err := afero.WriteFile(ctx.fs, mine, []byte("{}"), 0o644); err != nil {
		t.Fatalf("seed the consumed plan: %v", err)
	}
	return ctx, execution, input, mine, importPlanPathFor(input.ParseHandle)
}

// A Stat that cannot answer is not an absent file: the plan may be stranded, so the
// restore reports it rather than letting the refusal be published.
func TestRestoreRefusedApplyPlanReportsAStatFailureAndRestoresOnRetry(t *testing.T) {
	ctx, execution, input, mine, plan := restoreFixture(t)
	flaky := &flakyPlanFs{Fs: ctx.fs, path: mine}
	flaky.statFails.Store(1)
	ctx.fs = flaky

	if err := ctx.restoreRefusedApplyPlan(execution, input); err == nil {
		t.Fatalf("a failed Stat was read as an absent plan")
	}
	if err := ctx.restoreRefusedApplyPlan(execution, input); err != nil {
		t.Fatalf("the retry: %v", err)
	}
	if ok, _ := afero.Exists(ctx.fs, plan); !ok {
		t.Fatalf("the plan is not back at its review path")
	}
}

func TestRestoreRefusedApplyPlanReportsARenameFailureAndRestoresOnRetry(t *testing.T) {
	ctx, execution, input, mine, plan := restoreFixture(t)
	flaky := &flakyPlanFs{Fs: ctx.fs, path: mine}
	flaky.renameFails.Store(1)
	ctx.fs = flaky

	if err := ctx.restoreRefusedApplyPlan(execution, input); err == nil {
		t.Fatalf("a failed rename was swallowed")
	}
	if err := ctx.restoreRefusedApplyPlan(execution, input); err != nil {
		t.Fatalf("the retry: %v", err)
	}
	if ok, _ := afero.Exists(ctx.fs, plan); !ok {
		t.Fatalf("the plan is not back at its review path")
	}
}

// A rename that succeeded but whose availability write failed is finished by the
// retry: the plan is already back, so only the fact is written.
func TestRestoreRefusedApplyPlanIsIdempotentAfterTheRenameLanded(t *testing.T) {
	ctx, execution, input, mine, plan := restoreFixture(t)
	if err := ctx.fs.Rename(mine, plan); err != nil {
		t.Fatalf("move the plan back as an earlier attempt did: %v", err)
	}
	if err := ctx.restoreRefusedApplyPlan(execution, input); err != nil {
		t.Fatalf("a retry over an already restored plan: %v", err)
	}
	if ok, _ := afero.Exists(ctx.fs, plan); !ok {
		t.Fatalf("the restored plan vanished")
	}
}

// The run-start path has no later dispatch, so a transient rename failure is retried
// before the job ends.
func TestRunStartRestoreRetriesATransientRenameFailure(t *testing.T) {
	ctx, _, input, mine, plan := restoreFixture(t)
	flaky := &flakyPlanFs{Fs: ctx.fs, path: mine}
	flaky.renameFails.Store(2)
	ctx.fs = flaky

	if err := ctx.restoreImportPlanWithRetry(context.Background(), mine, input.ParseHandle); err != nil {
		t.Fatalf("the restore gave up on a transient failure: %v", err)
	}
	if ok, _ := afero.Exists(ctx.fs, plan); !ok {
		t.Fatalf("the plan is not back at its review path")
	}
}

// Consecutive restore failures after a confirmed refusal build up the deferral.
func TestRefusedImportApplyRestoreFailuresBuildUpBackoff(t *testing.T) {
	first := newJobHarnessContext(t, false)
	first.Config.MaxJobConcurrency = 1
	key := sharedReplayKey(t)
	holdJobReplayKey(t, first, key)
	other, otherRuntime := newSecondProcessJobContext(t, first, key)

	actor, err := first.CreateUser(&UserInput{
		Username: "import-backoff-actor", Password: "correct-horse-battery", Role: models.RoleUser,
	})
	if err != nil {
		t.Fatalf("create the actor: %v", err)
	}
	actorCtx := first.WithPrincipal(auth.FromUser(actor))
	handle := "imp-restore-backoff-1"
	staging := writeImportArchiveForTest(t, first, handle)
	parse := actorCtx.SubmitImportParse(handle, staging, "", "api")
	if parse.Err != nil {
		t.Fatalf("submit the parse: %v", parse.Err)
	}
	waitForSnapshot(t, first, parse.CanonicalJobID, "the parse to finish", func(s jobs.Snapshot) bool {
		return s.State.Terminal()
	})
	server, _, unblock := heldTransferServer(t)
	holder := first.SubmitRemoteDownloads(&query_models.ResourceFromRemoteCreator{URL: server.URL + "/holding.bin"}, nil, "", "api")
	if len(holder) != 1 || holder[0].Err != nil {
		t.Fatalf("the holding transfer: %+v", holder)
	}
	waitForSnapshot(t, first, holder[0].CanonicalJobID, "the holding transfer to start", func(s jobs.Snapshot) bool {
		return s.State == jobs.StateRunning
	})
	apply := actorCtx.SubmitImportApply(handle, &ImportDecisions{
		MappingActions:  map[string]MappingAction{},
		DanglingActions: map[string]DanglingAction{},
	}, "api")
	if apply.Err != nil {
		t.Fatalf("submit the apply: %v", apply.Err)
	}
	group := &models.Group{Name: "restore-backoff-scope"}
	if err := first.db.Create(group).Error; err != nil {
		t.Fatalf("create the scope group: %v", err)
	}
	if _, err := first.UpdateUser(actor.ID, &UserUpdate{
		Role:         UserField[models.Role]{Set: true, Value: models.RoleGuest},
		ScopeGroupID: UserField[*uint]{Set: true, Value: &group.ID},
	}); err != nil {
		t.Fatalf("demote the actor: %v", err)
	}
	unblock()
	waitForSnapshot(t, first, holder[0].CanonicalJobID, "the holding transfer to finish", func(s jobs.Snapshot) bool {
		return s.State.Terminal()
	})

	// The storage cannot answer for the consumed plan from here on.
	flaky := &flakyPlanFs{Fs: other.fs, path: importConsumedPlanPathFor(handle, apply.QueueJobID)}
	flaky.statFails.Store(-1)
	other.fs = flaky

	streak := func() int {
		other.dispatchChecks.mu.Lock()
		defer other.dispatchChecks.mu.Unlock()
		return other.dispatchChecks.byJob[apply.CanonicalJobID].streak
	}
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) && streak() < 3 {
		otherRuntime.tick(context.Background())
		time.Sleep(100 * time.Millisecond)
	}
	if got := streak(); got < 3 {
		t.Fatalf("consecutive restore failures did not build up the deferral: streak %d", got)
	}
	snap, err := other.JobService().Get(other.jobDeps(), jobs.Access{Administrator: true}, apply.CanonicalJobID)
	if err == nil && snap.State == jobs.StateBlocked {
		t.Fatalf("the apply was blocked while its plan could not be looked up")
	}
}
