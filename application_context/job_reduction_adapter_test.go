package application_context

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"mahresources/auth"
	"mahresources/jobs"
	"mahresources/models"

	"gorm.io/gorm"
)

// This file drives the queue-backed Kind whose work is a domain operation rather than
// a transferred file: the Resource Reduction clustering run. It is exercised through
// the same seam its caller uses — the context method the handler calls, a real control
// plane and a running runtime — because what is worth pinning is that the *deployed*
// call accepts a durable Job at all, not that a helper exists that could.

// newWorkflowJobContext builds the context these Kinds' tests run on.
//
// It is the download adapter's harness, deliberately rather than a second one: one
// file-backed SQLite database with every table these Kinds touch, a replay keyring, a
// control plane with this context's Kinds registered and a running runtime is exactly
// what all of them need, and a copy of it would be a second place for the wiring to
// drift.
func newWorkflowJobContext(t *testing.T) *MahresourcesContext {
	t.Helper()
	return newDownloadJobContext(t)
}

// jobOfKindForTest answers the one Job of a Kind this context knows about, waiting
// briefly for it to appear.
func jobOfKindForTest(t *testing.T, ctx *MahresourcesContext, kind string) jobs.Snapshot {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		page, err := ctx.JobService().List(ctx.jobDeps(), jobs.Access{Administrator: true},
			jobs.Filter{Kinds: []string{kind}}, jobs.Cursor{}, 10)
		if err == nil && len(page.Jobs) > 0 {
			return page.Jobs[0]
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no durable %s job was ever accepted", kind)
	return jobs.Snapshot{}
}

// createReductionRowForTest stores one Resource Reduction. Its selection is empty so a
// clustering run over it is real — it resolves, measures, clusters and lands a plan —
// and fast.
func createReductionRowForTest(t *testing.T, ctx *MahresourcesContext, status string) *models.ResourceReduction {
	t.Helper()
	reduction := &models.ResourceReduction{
		Name:       "workflow-test",
		Status:     status,
		PlanSchema: 1,
	}
	if err := ctx.db.Create(reduction).Error; err != nil {
		t.Fatalf("create Reduction: %v", err)
	}
	return reduction
}

// offersCommand reports whether one advertisement contains a key. A client decides from
// this list and nothing else, so the list is the contract.
func offersCommand(commands []jobs.Command, key string) bool {
	for _, command := range commands {
		if command.Key == key {
			return true
		}
	}
	return false
}

// advertisedForTest answers the commands one Job offers an administrator.
func advertisedForTest(t *testing.T, ctx *MahresourcesContext, jobID string) []jobs.Command {
	t.Helper()
	commands, err := ctx.JobService().AdvertisedCommands(context.Background(), ctx.jobDeps(),
		jobs.Access{Administrator: true}, jobID)
	if err != nil {
		t.Fatalf("advertise the commands of %s: %v", jobID, err)
	}
	return commands
}

// TestAReductionComputeAcceptsADurableJobAndPublishesItsReduction is the whole
// dual-publication contract for a clustering run: the request accepts a durable Job
// before the queue is asked to run anything, the run's outcome is the Job's outcome,
// and what it computed is published as a typed output pointing at the Reduction.
func TestAReductionComputeAcceptsADurableJobAndPublishesItsReduction(t *testing.T) {
	ctx := newWorkflowJobContext(t)
	reduction := createReductionRowForTest(t, ctx, models.ReductionStatusFailed)

	if _, err := ctx.RequestReductionCompute(reduction.ID, reduction.Version, nil, false, nil); err != nil {
		t.Fatalf("request the compute: %v", err)
	}

	snap := jobOfKindForTest(t, ctx, JobKindReductionCompute)
	if snap.Kind != JobKindReductionCompute {
		t.Fatalf("the clustering job is %q, want %s", snap.Kind, JobKindReductionCompute)
	}
	snap = waitForSnapshot(t, ctx, snap.ID, "the clustering run to finish", func(s jobs.Snapshot) bool {
		return s.State.Terminal()
	})
	if snap.State != jobs.StateSucceeded {
		t.Fatalf("the clustering run ended %s (%+v)", snap.State, snap.Failure)
	}

	outputs, err := ctx.GetJobOutputs(snap.ID)
	if err != nil {
		t.Fatalf("read outputs: %v", err)
	}
	if _, published := findJobOutput(outputs, jobReductionOutput); !published {
		t.Fatalf("the succeeded clustering run published no Reduction output: %+v", outputs)
	}

	var stored models.ResourceReduction
	if err := ctx.db.First(&stored, reduction.ID).Error; err != nil {
		t.Fatalf("reload the Reduction: %v", err)
	}
	if stored.Status != models.ReductionStatusReady {
		t.Fatalf("the Reduction is %q after a successful run, want ready", stored.Status)
	}
}

// TestAReductionJobsRetryIsGovernedByTheRowsOwnState pins the Kind's own policy at the
// advertisement seam: a failed run offers Retry while the Reduction can be clustered
// again, and offers none once it is ready (somebody recomputed) or computing (a run is
// in flight).
//
// The row is the authority rather than the Job's state, and that is the point: a Job
// whose outcome is stale relative to its own domain row is exactly what a
// reconciliation and a concurrent recompute produce, and a Retry dispatched over a row
// another run owns is refused by the row's compare-and-set.
func TestAReductionJobsRetryIsGovernedByTheRowsOwnState(t *testing.T) {
	ctx := newWorkflowJobContext(t)
	// A Reduction that changes while its run is landing makes the run fail
	// deterministically (the landing is refused rather than rebased), which is what
	// gives the Job an unsuccessful outcome to advertise a Retry on.
	reduction := createReductionRowForTest(t, ctx, models.ReductionStatusFailed)
	reductionLandHook = func() {
		_ = ctx.db.Exec(`UPDATE resource_reductions SET version = version + 1 WHERE id = ?`, reduction.ID).Error
	}
	t.Cleanup(func() { reductionLandHook = nil })

	if _, err := ctx.RequestReductionCompute(reduction.ID, reduction.Version, nil, false, nil); err != nil {
		t.Fatalf("request the compute: %v", err)
	}
	snap := jobOfKindForTest(t, ctx, JobKindReductionCompute)
	snap = waitForSnapshot(t, ctx, snap.ID, "the clustering run to fail", func(s jobs.Snapshot) bool {
		return s.State.Terminal()
	})
	if snap.State != jobs.StateFailed {
		t.Fatalf("a run whose Reduction changed under it ended %s, want failed", snap.State)
	}

	// The executor recorded the failure on the row, so the row is computable again and
	// the Job offers a Retry.
	var failed models.ResourceReduction
	if err := ctx.db.First(&failed, reduction.ID).Error; err != nil {
		t.Fatalf("reload the Reduction: %v", err)
	}
	if failed.Status != models.ReductionStatusFailed {
		t.Fatalf("the Reduction is %q after a failed run, want failed", failed.Status)
	}
	if !offersCommand(advertisedForTest(t, ctx, snap.ID), jobs.CommandRetry) {
		t.Fatalf("a failed run over a computable Reduction offered no Retry: %+v",
			advertisedForTest(t, ctx, snap.ID))
	}

	// A run in flight: no Retry, because a second run over a row another execution is
	// walking is what the busy refusal exists for.
	if err := ctx.db.Model(&models.ResourceReduction{}).Where("id = ?", reduction.ID).
		Update("status", models.ReductionStatusComputing).Error; err != nil {
		t.Fatalf("move the Reduction to computing: %v", err)
	}
	if offersCommand(advertisedForTest(t, ctx, snap.ID), jobs.CommandRetry) {
		t.Fatalf("a busy Reduction still advertised a Retry")
	}

	// Computed since: there is nothing left to compute.
	if err := ctx.db.Model(&models.ResourceReduction{}).Where("id = ?", reduction.ID).
		Update("status", models.ReductionStatusReady).Error; err != nil {
		t.Fatalf("move the Reduction to ready: %v", err)
	}
	if offersCommand(advertisedForTest(t, ctx, snap.ID), jobs.CommandRetry) {
		t.Fatalf("a ready Reduction advertised a Retry")
	}
}

// scopedReviewerForTest stores one confined reviewer and the two Groups the test's
// Resources sit in, so that "inside the subtree" and "outside it" mean two real rows
// the scope callback can tell apart.
func scopedReviewerForTest(t *testing.T, ctx *MahresourcesContext, name string) (*models.User, uint, uint) {
	t.Helper()
	mine := createExportGroupForTest(t, ctx, name+"-mine")
	theirs := createExportGroupForTest(t, ctx, name+"-theirs")
	scope := mine
	user := &models.User{
		Username:     name,
		Role:         models.RoleUser,
		ScopeGroupId: &scope,
	}
	if err := ctx.db.Create(user).Error; err != nil {
		t.Fatalf("create the reviewer: %v", err)
	}
	return user, mine, theirs
}

// hashedResourceForTest stores one Resource in a Group with a chosen content hash, so
// that two of them are byte-identical to the clustering tier.
func hashedResourceForTest(t *testing.T, ctx *MahresourcesContext, name, hash string, groupID uint) *models.Resource {
	t.Helper()
	resource := &models.Resource{
		Name:    name,
		Hash:    hash,
		OwnerId: &groupID,
	}
	if err := ctx.db.Create(resource).Error; err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	return resource
}

// TestAQueuedClusteringRunIsClusteredAsItsActorNotAsTheProcess is the confinement
// invariant for a redispatched run.
//
// A clustering run resolves its Extent through the database handle's scope filter,
// so the principal bound to that handle is what decides which Resources the run may
// reach. A submission runs on a request-scoped context and inherits it; a
// capacity-queued Job, a Retry and a redispatched Job after a restart reach the
// adapter with no request at all, and the process's singleton context is unscoped.
// Running the clustering on that handle clustered — and could destroy — Resources
// outside the acting principal's subtree, whichever confined user submitted it.
func TestAQueuedClusteringRunIsClusteredAsItsActorNotAsTheProcess(t *testing.T) {
	first := newJobHarnessContext(t, false)
	first.Config.MaxJobConcurrency = 1
	key := sharedReplayKey(t)
	holdJobReplayKey(t, first, key)
	other, otherRuntime := newSecondProcessJobContext(t, first, key)

	reviewer, mine, theirs := scopedReviewerForTest(t, first, "queued-reviewer")
	scoped := first.WithPrincipal(auth.FromUser(reviewer))

	inside := hashedResourceForTest(t, first, "inside.txt", "shared-hash", mine)
	insideToo := hashedResourceForTest(t, first, "inside-too.txt", "shared-hash", mine)
	outside := hashedResourceForTest(t, first, "outside.txt", "shared-hash", theirs)

	reduction := &models.ResourceReduction{
		Name:            "confined",
		Status:          models.ReductionStatusFailed,
		PlanSchema:      1,
		CreatedByUserId: &reviewer.ID,
	}
	if err := first.db.Create(reduction).Error; err != nil {
		t.Fatalf("create the Reduction: %v", err)
	}
	for _, id := range []uint{inside.ID, insideToo.ID, outside.ID} {
		if err := first.db.Create(&models.ReductionExtentResource{ReductionID: reduction.ID, ResourceID: id}).Error; err != nil {
			t.Fatalf("select resource %d: %v", id, err)
		}
	}

	// The deployment's one slot, held, so the run is admitted for later rather than
	// started here.
	holder := holdTheDeploymentBudgetIn(t, first)

	owner := reviewer.ID
	if _, err := scoped.RequestReductionCompute(reduction.ID, reduction.Version, &owner, true, &owner); err != nil {
		t.Fatalf("request the compute: %v", err)
	}
	queued := jobOfKindForTest(t, first, JobKindReductionCompute)
	if queued.State != jobs.StateQueued {
		t.Fatalf("the clustering job is %s while the deployment has no room, want queued", queued.State)
	}
	if _, found := first.DownloadManager().GetJobByCanonicalJobID(queued.ID); found {
		t.Fatalf("the queued clustering run started an executor it had no capacity to admit")
	}

	if _, err := first.JobService().ReleaseClaim(first.jobDeps(), jobs.ReleaseRequest{
		ExecutionRef: jobs.ExecutionRef{JobID: holder.JobID, ExecutionToken: holder.ExecutionToken},
		To:           jobs.StateQueued,
		Reason:       "test released the budget",
	}); err != nil {
		t.Fatalf("release the budget holder: %v", err)
	}
	otherRuntime.tick(context.Background())

	finished := waitForSnapshot(t, other, queued.ID, "the redispatched clustering run to finish", func(s jobs.Snapshot) bool {
		return s.State.Terminal()
	})
	if finished.State != jobs.StateSucceeded {
		t.Fatalf("the redispatched clustering run ended %s (%+v)", finished.State, finished.Failure)
	}

	plan, err := other.PlanForTest(reduction.ID)
	if err != nil {
		t.Fatalf("read the plan the run stored: %v", err)
	}
	if plan.Coverage.ExtentSize != 2 {
		t.Fatalf("the redispatched run clustered an Extent of %d resources, want the actor's 2: it ran as the process instead of as its principal",
			plan.Coverage.ExtentSize)
	}
	if len(plan.Clusters) != 1 {
		t.Fatalf("the run produced %d clusters, want the one the actor can see", len(plan.Clusters))
	}
	for _, member := range plan.Clusters[0].Members {
		if member.ResourceID == outside.ID {
			t.Fatalf("the run's cluster holds resource %d, which is outside its actor's subtree", outside.ID)
		}
	}
}

// TestARedispatchedClusteringRunIsRefusedForAPrincipalItIsNotFor proves the other
// half of the binding: the actor is not merely inherited by the handle, it is asked
// about. A Reduction belongs to its owner, and a run reaching the adapter as somebody
// else — a Retry by a different account — is blocked rather than executed.
func TestARedispatchedClusteringRunIsRefusedForAPrincipalItIsNotFor(t *testing.T) {
	ctx := newJobHarnessContext(t, false)

	owner, mine, _ := scopedReviewerForTest(t, ctx, "reduction-owner")
	other, _, _ := scopedReviewerForTest(t, ctx, "somebody-else")

	reduction := &models.ResourceReduction{
		Name: "owned", Status: models.ReductionStatusFailed, PlanSchema: 1,
		CreatedByUserId: &owner.ID,
	}
	if err := ctx.db.Create(reduction).Error; err != nil {
		t.Fatalf("create the Reduction: %v", err)
	}
	if err := ctx.db.Create(&models.ReductionExtentGroup{ReductionID: reduction.ID, GroupID: mine}).Error; err != nil {
		t.Fatalf("select the Group: %v", err)
	}

	input, err := json.Marshal(reductionComputeJobInput{ReductionID: reduction.ID, Version: reduction.Version})
	if err != nil {
		t.Fatalf("encode the input: %v", err)
	}
	foreign := other.ID
	accepted := acceptJobFor(t, ctx, jobs.Acceptance{
		Kind: JobKindReductionCompute, KindVersion: jobReductionKindVersion,
		State: jobs.StateQueued, Origin: "api", OwnerUserID: &foreign, ActorUserID: &foreign,
		Replay: jobs.ReplayInput{Input: input},
	})
	execution, claimed, err := ctx.JobService().Claim(context.Background(), ctx.jobDeps(), jobs.ClaimRequest{
		Kind: JobKindReductionCompute, KindVersion: jobReductionKindVersion,
		JobID: accepted.ID, Claimant: "test-runtime",
	})
	if err != nil || !claimed {
		t.Fatalf("claim the job: claimed=%v err=%v", claimed, err)
	}

	adapter := &reductionComputeAdapter{ctx: ctx, kind: JobKindReductionCompute}
	if err := adapter.Dispatch(context.Background(), execution); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	blocked := waitForSnapshot(t, ctx, accepted.ID, "the refusal to be recorded", func(s jobs.Snapshot) bool {
		return s.State == jobs.StateBlocked
	})
	if blocked.State != jobs.StateBlocked {
		t.Fatalf("a run acting as a principal the Reduction is not for ended %s", blocked.State)
	}
}

// TestAnAdministratorsRetryOfAConfinedOwnersClusteringRunIsClusteredAsTheOwner is
// the Retry half of the owner binding. A "Compute again" runs under the account that
// pressed it, and an administrator's handle is unscoped; binding the run to the actor
// stored a Cluster whose Winner sat outside the owner's subtree. The plan has to be
// the one the owner would have got.
func TestAnAdministratorsRetryOfAConfinedOwnersClusteringRunIsClusteredAsTheOwner(t *testing.T) {
	ctx := newJobHarnessContext(t, false)

	reviewer, mine, theirs := scopedReviewerForTest(t, ctx, "confined-owner")
	admin := &models.User{Username: "retrying-admin", Role: models.RoleAdmin}
	if err := ctx.db.Create(admin).Error; err != nil {
		t.Fatalf("create the administrator: %v", err)
	}

	older := hashedResourceForTest(t, ctx, "older.txt", "shared-hash", theirs)
	mineX := hashedResourceForTest(t, ctx, "x.txt", "shared-hash", mine)

	reduction := &models.ResourceReduction{
		Name: "owned", Status: models.ReductionStatusFailed, PlanSchema: 1,
		CreatedByUserId: &reviewer.ID,
	}
	if err := ctx.db.Create(reduction).Error; err != nil {
		t.Fatalf("create the Reduction: %v", err)
	}
	if err := ctx.db.Create(&models.ReductionExtentResource{ReductionID: reduction.ID, ResourceID: mineX.ID}).Error; err != nil {
		t.Fatalf("select the Resource: %v", err)
	}

	input, err := json.Marshal(reductionComputeJobInput{ReductionID: reduction.ID, Version: reduction.Version})
	if err != nil {
		t.Fatalf("encode the input: %v", err)
	}
	retrier := admin.ID
	accepted := acceptJobFor(t, ctx, jobs.Acceptance{
		Kind: JobKindReductionCompute, KindVersion: jobReductionKindVersion,
		State: jobs.StateQueued, Origin: "api", OwnerUserID: &retrier, ActorUserID: &retrier,
		Replay: jobs.ReplayInput{Input: input},
	})
	execution, claimed, err := ctx.JobService().Claim(context.Background(), ctx.jobDeps(), jobs.ClaimRequest{
		Kind: JobKindReductionCompute, KindVersion: jobReductionKindVersion,
		JobID: accepted.ID, Claimant: "test-runtime",
	})
	if err != nil || !claimed {
		t.Fatalf("claim the job: claimed=%v err=%v", claimed, err)
	}

	adapter := &reductionComputeAdapter{ctx: ctx, kind: JobKindReductionCompute}
	if err := adapter.Dispatch(context.Background(), execution); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	finished := waitForSnapshot(t, ctx, accepted.ID, "the retried clustering run to finish", func(s jobs.Snapshot) bool {
		return s.State.Terminal()
	})
	if finished.State != jobs.StateSucceeded {
		t.Fatalf("the retried clustering run ended %s (%+v)", finished.State, finished.Failure)
	}

	plan, err := ctx.PlanForTest(reduction.ID)
	if err != nil {
		t.Fatalf("read the plan the run stored: %v", err)
	}
	for _, cluster := range plan.Clusters {
		for _, member := range cluster.Members {
			if member.ResourceID == older.ID {
				t.Fatalf("the retried run stored resource %d, which is outside the owner's subtree: it ran as the retrying administrator", older.ID)
			}
		}
	}
	if len(plan.Clusters) != 0 {
		t.Fatalf("the retried run stored %d clusters, want the none the owner would get", len(plan.Clusters))
	}
}

// TestAClusteringRunWhoseOwnerIsDisabledFailsInsteadOfRunningWider covers the closed
// edge of the owner binding: a Reduction whose owner can no longer act has no
// principal to cluster as, so the run records an error rather than falling back to the
// handle of whoever asked.
func TestAClusteringRunWhoseOwnerIsDisabledFailsInsteadOfRunningWider(t *testing.T) {
	ctx := newJobHarnessContext(t, false)

	reviewer, mine, theirs := scopedReviewerForTest(t, ctx, "disabled-owner")
	hashedResourceForTest(t, ctx, "older.txt", "shared-hash", theirs)
	mineX := hashedResourceForTest(t, ctx, "x.txt", "shared-hash", mine)
	if err := ctx.db.Model(&models.User{}).Where("id = ?", reviewer.ID).Update("disabled", true).Error; err != nil {
		t.Fatalf("disable the owner: %v", err)
	}

	reduction := &models.ResourceReduction{
		Name: "orphaned", Status: models.ReductionStatusFailed, PlanSchema: 1,
		CreatedByUserId: &reviewer.ID,
	}
	if err := ctx.db.Create(reduction).Error; err != nil {
		t.Fatalf("create the Reduction: %v", err)
	}
	if err := ctx.db.Create(&models.ReductionExtentResource{ReductionID: reduction.ID, ResourceID: mineX.ID}).Error; err != nil {
		t.Fatalf("select the Resource: %v", err)
	}

	// An unscoped handle, as an administrator's request or a retry presents.
	owner := reviewer.ID
	if _, err := ctx.RequestReductionCompute(reduction.ID, reduction.Version, nil, false, &owner); err != nil {
		t.Fatalf("request the compute: %v", err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		var row models.ResourceReduction
		if err := ctx.db.First(&row, reduction.ID).Error; err != nil {
			t.Fatalf("read the Reduction: %v", err)
		}
		if row.Status != models.ReductionStatusComputing {
			if row.Status != models.ReductionStatusFailed {
				t.Fatalf("a run for a disabled owner ended %s, want failed", row.Status)
			}
			if !strings.Contains(row.ComputeError, "disabled") {
				t.Fatalf("the recorded error %q does not say the owner is disabled", row.ComputeError)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the run never finished")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// dispatchOwnersComputeForTest claims and dispatches a clustering run whose owner is
// also its actor, so the dispatch binds the owner's account before the compute starts.
// The hook runs once the compute holds its claim, the window in which a queued run's
// account can change after the binding was made.
func dispatchOwnersComputeForTest(t *testing.T, ctx *MahresourcesContext, reduction *models.ResourceReduction, ownerID uint, afterClaim func()) string {
	t.Helper()
	input, err := json.Marshal(reductionComputeJobInput{ReductionID: reduction.ID, Version: reduction.Version})
	if err != nil {
		t.Fatalf("encode the input: %v", err)
	}
	actor := ownerID
	accepted := acceptJobFor(t, ctx, jobs.Acceptance{
		Kind: JobKindReductionCompute, KindVersion: jobReductionKindVersion,
		State: jobs.StateQueued, Origin: "api", OwnerUserID: &actor, ActorUserID: &actor,
		Replay: jobs.ReplayInput{Input: input},
	})
	execution, claimed, err := ctx.JobService().Claim(context.Background(), ctx.jobDeps(), jobs.ClaimRequest{
		Kind: JobKindReductionCompute, KindVersion: jobReductionKindVersion,
		JobID: accepted.ID, Claimant: "test-runtime",
	})
	if err != nil || !claimed {
		t.Fatalf("claim the job: claimed=%v err=%v", claimed, err)
	}
	reductionComputeAfterClaimHook = afterClaim
	t.Cleanup(func() { reductionComputeAfterClaimHook = nil })
	adapter := &reductionComputeAdapter{ctx: ctx, kind: JobKindReductionCompute}
	if err := adapter.Dispatch(context.Background(), execution); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	return accepted.ID
}

// TestAQueuedOwnersRunReadsTheOwnersAccountWhenItStartsNotWhenItWasBound covers a
// run whose actor is its owner. The dispatch binds that account, and the generic
// worker may wait for capacity after that, so the owner can be narrowed in between.
// The compute must resolve the account again at its start rather than trust the
// handle bound earlier.
func TestAQueuedOwnersRunReadsTheOwnersAccountWhenItStartsNotWhenItWasBound(t *testing.T) {
	ctx := newJobHarnessContext(t, false)

	reviewer, mine, theirs := scopedReviewerForTest(t, ctx, "narrowed-owner")
	older := hashedResourceForTest(t, ctx, "older.txt", "shared-hash", mine)
	mineX := hashedResourceForTest(t, ctx, "x.txt", "shared-hash", mine)
	reduction := &models.ResourceReduction{
		Name: "narrowed", Status: models.ReductionStatusFailed, PlanSchema: 1,
		CreatedByUserId: &reviewer.ID,
	}
	if err := ctx.db.Create(reduction).Error; err != nil {
		t.Fatalf("create the Reduction: %v", err)
	}
	if err := ctx.db.Create(&models.ReductionExtentResource{ReductionID: reduction.ID, ResourceID: mineX.ID}).Error; err != nil {
		t.Fatalf("select the Resource: %v", err)
	}

	jobID := dispatchOwnersComputeForTest(t, ctx, reduction, reviewer.ID, func() {
		if err := ctx.db.Model(&models.User{}).Where("id = ?", reviewer.ID).Update("scope_group_id", theirs).Error; err != nil {
			t.Errorf("narrow the owner: %v", err)
		}
	})
	finished := waitForSnapshot(t, ctx, jobID, "the clustering run to finish", func(s jobs.Snapshot) bool {
		return s.State.Terminal()
	})
	if finished.State != jobs.StateSucceeded {
		t.Fatalf("the run ended %s (%+v)", finished.State, finished.Failure)
	}
	plan, err := ctx.PlanForTest(reduction.ID)
	if err != nil {
		t.Fatalf("read the plan the run stored: %v", err)
	}
	if plan.Coverage.ExtentSize != 0 || len(plan.Clusters) != 0 {
		t.Fatalf("the run stored an Extent of %d and %d clusters (resources %d and %d) from the owner's old scope, want none under the narrowed scope",
			plan.Coverage.ExtentSize, len(plan.Clusters), older.ID, mineX.ID)
	}
}

// TestAQueuedOwnersRunFailsWhenTheOwnerIsDisabledBeforeItStarts is the same window
// with the owner disabled instead of narrowed.
func TestAQueuedOwnersRunFailsWhenTheOwnerIsDisabledBeforeItStarts(t *testing.T) {
	ctx := newJobHarnessContext(t, false)

	reviewer, mine, _ := scopedReviewerForTest(t, ctx, "disabled-late-owner")
	hashedResourceForTest(t, ctx, "older.txt", "shared-hash", mine)
	mineX := hashedResourceForTest(t, ctx, "x.txt", "shared-hash", mine)
	reduction := &models.ResourceReduction{
		Name: "disabled-late", Status: models.ReductionStatusFailed, PlanSchema: 1,
		CreatedByUserId: &reviewer.ID,
	}
	if err := ctx.db.Create(reduction).Error; err != nil {
		t.Fatalf("create the Reduction: %v", err)
	}
	if err := ctx.db.Create(&models.ReductionExtentResource{ReductionID: reduction.ID, ResourceID: mineX.ID}).Error; err != nil {
		t.Fatalf("select the Resource: %v", err)
	}

	jobID := dispatchOwnersComputeForTest(t, ctx, reduction, reviewer.ID, func() {
		if err := ctx.db.Model(&models.User{}).Where("id = ?", reviewer.ID).Update("disabled", true).Error; err != nil {
			t.Errorf("disable the owner: %v", err)
		}
	})
	finished := waitForSnapshot(t, ctx, jobID, "the clustering run to finish", func(s jobs.Snapshot) bool {
		return s.State.Terminal()
	})
	if finished.State != jobs.StateFailed {
		t.Fatalf("the run ended %s, want failed", finished.State)
	}
	var row models.ResourceReduction
	if err := ctx.db.First(&row, reduction.ID).Error; err != nil {
		t.Fatalf("read the Reduction: %v", err)
	}
	if !strings.Contains(row.ComputeError, "disabled") {
		t.Fatalf("the recorded error %q does not say the owner is disabled", row.ComputeError)
	}
}

// TestTheOwnerBindingBindsTheAccountItAccepted injects a disable between the
// owner check's read of the account and anything after it. The binding must
// either refuse the owner or bind the account it read: a second read that saw
// the disable bound a deny-all principal without an error, and the run then
// replaced the plan with one that had no candidates.
func TestTheOwnerBindingBindsTheAccountItAccepted(t *testing.T) {
	ctx := newJobHarnessContext(t, false)
	reviewer, mine, _ := scopedReviewerForTest(t, ctx, "disabled-mid-binding")

	var once sync.Once
	if err := ctx.db.Callback().Query().After("gorm:query").Register("test:disable-after-account-read", func(db *gorm.DB) {
		if db.Statement.Table != "users" {
			return
		}
		once.Do(func() {
			if err := db.Session(&gorm.Session{NewDB: true}).Exec("UPDATE users SET disabled = ? WHERE id = ?", true, reviewer.ID).Error; err != nil {
				t.Errorf("disable the owner: %v", err)
			}
		})
	}); err != nil {
		t.Fatalf("register the interleave: %v", err)
	}
	t.Cleanup(func() { _ = ctx.db.Callback().Query().Remove("test:disable-after-account-read") })

	bound, err := ctx.boundToReductionOwner(context.Background(), &reviewer.ID, true)
	if err != nil {
		if !errors.Is(err, ErrReductionOwnerUnavailable) {
			t.Fatalf("binding failed with %v, want ErrReductionOwnerUnavailable or the owner's binding", err)
		}
		return
	}
	p := bound.principal
	if p == nil || p.UserID != reviewer.ID || !p.IsScoped() || *p.ScopeGroupID != mine {
		t.Fatalf("binding answered no error with principal %+v, want the owner's scoped account (scope %d)", p, mine)
	}
}

// TestTheOwnerBindingEndsWithTheJobsContext pins that the owner binding reads
// under the job's context: a cancelled run returns a cancellation error instead
// of waiting out a stalled account read.
func TestTheOwnerBindingEndsWithTheJobsContext(t *testing.T) {
	ctx := newJobHarnessContext(t, false)
	reviewer, _, _ := scopedReviewerForTest(t, ctx, "cancelled-binding")
	jobCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ctx.boundToReductionOwner(jobCtx, &reviewer.ID, true); !errors.Is(err, context.Canceled) {
		t.Fatalf("binding under a cancelled job context = %v, want context.Canceled", err)
	}
}
