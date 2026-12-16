package application_context

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"mahresources/auth"
	"mahresources/download_queue"
	"mahresources/jobs"
	"mahresources/models"

	"gorm.io/gorm"
)

// This file is the Resource Reduction clustering Kind adapter.
//
// A clustering run is the one Kind here whose *domain row* owns most of the state:
// the Reduction holds the Extent, the plan, the version and the compute claim, and
// the queue job is only the process that walks it. So the two things worth saying
// are about who may take the row's claim:
//
//   - The claim is a compare-and-set with a generation nonce, and it stays the
//     domain's. Accepting a Job does not claim the row; the CAS does, exactly as it
//     did before this Kind had a durable identity. A Retry therefore does not replay
//     a stale claim — it reads the row as it stands now and takes it under a fresh
//     generation, which is what makes a superseded run discard its own plan rather
//     than overwrite a newer one.
//   - Retry is advertised only while the row says it is computable. Recomputing is
//     the one control this Kind offers that writes to the library's clustering
//     state, and a Retry whose row is already `ready` (somebody else recomputed) or
//     `computing` (a run is in flight) would be a second run of work that is done or
//     already running. What the row *is* is the durable answer, so the adapter reads
//     it rather than guessing from the Job's own state.

const (
	// JobKindReductionCompute is one Resource Reduction clustering run.
	JobKindReductionCompute = "resource-reduction-compute"
	// jobReductionKindVersion is the version of this Kind's input semantics.
	jobReductionKindVersion = 1
	// jobReductionOutput is the Reduction a succeeded run computed. Success depends
	// on it: a clustering run whose Reduction is gone computed nothing a reader can
	// open.
	jobReductionOutput = "reduction"
)

// reductionComputeJobInput is what a clustering Job is accepted with. The version is
// the plan version the request was made against — the row's own compare-and-set
// guard, recorded so a reader can tell which proposal a run was for.
type reductionComputeJobInput struct {
	ReductionID uint `json:"reductionId"`
	Version     uint `json:"version"`
}

func reductionComputeJobCodec() jobs.ReplayCodec {
	return jobs.ReplayCodec{
		Sanitize: sanitizeReductionComputeInput,
		Encode:   encodeReductionComputeInput,
		Decode:   decodeReductionComputeInput,
		Migrate: func(payload json.RawMessage, fromVersion, toVersion uint) (json.RawMessage, error) {
			if fromVersion != toVersion {
				return nil, fmt.Errorf("jobs: no reduction input migration from v%d to v%d", fromVersion, toVersion)
			}
			return payload, nil
		},
	}
}

// reductionComputeSummary is the bounded, searchable half of a clustering run's
// input: which Reduction, and which version of it. The Reduction's name is in the
// Job's title instead (reductionComputeJobTitle), which its readers, the owner and
// the administrators, could already read when the Job was accepted.
type reductionComputeSummary struct {
	ReductionID uint `json:"reductionId"`
	Version     uint `json:"version,omitempty"`
}

// reductionComputeJobTitle names a clustering run by its Resource Reduction, as a
// snapshot taken at acceptance (job_titles.go): a later rename does not reach it.
func reductionComputeJobTitle(reductionName string) string {
	name := jobTitleName(reductionName)
	if name == "" {
		return "Cluster a Resource Reduction"
	}
	return boundedJobTitle("Clusters for " + name)
}

func sanitizeReductionComputeInput(input json.RawMessage) (json.RawMessage, error) {
	parsed, err := reductionComputeInputOf(input)
	if err != nil {
		return nil, err
	}
	return json.Marshal(reductionComputeSummary{ReductionID: parsed.ReductionID, Version: parsed.Version})
}

func encodeReductionComputeInput(input json.RawMessage) (json.RawMessage, error) {
	if _, err := reductionComputeInputOf(input); err != nil {
		return nil, err
	}
	return input, nil
}

func decodeReductionComputeInput(payload json.RawMessage, version uint) (json.RawMessage, error) {
	if version != jobReductionKindVersion {
		return nil, fmt.Errorf("%w: reduction v%d input", jobs.ErrReplayCodecUnregistered, version)
	}
	if _, err := reductionComputeInputOf(payload); err != nil {
		return nil, err
	}
	return payload, nil
}

func reductionComputeInputOf(input json.RawMessage) (*reductionComputeJobInput, error) {
	if len(input) == 0 || !json.Valid(input) {
		return nil, errors.New("a clustering Job's input is not valid JSON")
	}
	var decoded reductionComputeJobInput
	if err := json.Unmarshal(input, &decoded); err != nil {
		return nil, fmt.Errorf("a clustering Job's input is not readable: %w", err)
	}
	if decoded.ReductionID == 0 {
		return nil, errors.New("a clustering Job's input names no Resource Reduction")
	}
	return &decoded, nil
}

// reductionComputeAdapter runs one clustering run.
type reductionComputeAdapter struct {
	ctx  *MahresourcesContext
	kind string
}

func (a *reductionComputeAdapter) Definition() jobs.Definition {
	return jobs.Definition{
		Kind:        a.kind,
		KindVersion: jobReductionKindVersion,
		Restorable:  true,
		Visibility:  jobs.VisibilityOwner,
	}
}

func (a *reductionComputeAdapter) Dispatch(ctx context.Context, execution jobs.Execution) error {
	if a.ctx == nil || a.ctx.downloadManager == nil {
		return errors.New("the download queue is not available")
	}
	input, err := reductionComputeInputOf(execution.Input)
	if err != nil {
		return err
	}
	if execution.KindVersion != jobReductionKindVersion {
		return fmt.Errorf("%w: reduction v%d input", jobs.ErrReplayCodecUnregistered, execution.KindVersion)
	}

	// One binding for the dispatch's checks (the refusal below and the Job's own
	// bookkeeping), resolved against the recorded actor. When the claim carries an
	// owner, the clustering does not take its principal from it:
	// runReductionComputeOwned rebinds to the Reduction's owner when the compute
	// starts, so the actor only decides who may dispatch. A submission path runs on a
	// request-scoped context and inherits the requester's subtree; a capacity-queued
	// run, a Retry and a redispatched Job after a restart reach this adapter with a
	// Job whose only remaining principal is the recorded actor, and the process's
	// singleton context is unscoped.
	bound, err := a.forExecution(execution)
	if err != nil {
		return a.ctx.answerDispatchCheck(execution, err)
	}
	a = bound
	reason, err := a.refusalReason(execution, input)
	if err != nil {
		return a.ctx.answerDispatchCheck(execution, err)
	}
	a.ctx.dispatchChecksAnswered(execution.JobID)
	if reason != "" {
		return a.ctx.blockQueueJob(execution.JobID, execution.ExecutionToken, reason)
	}

	entry, found := a.ctx.queueEntryFor(execution.JobID)
	if !found {
		entry, err = a.start(ctx, execution, input)
		if err != nil {
			var refused *reductionStartRefusal
			if errors.As(err, &refused) {
				if reductionBeforeHoldHook != nil {
					reductionBeforeHoldHook(refused.reason)
				}
				if berr := a.ctx.blockQueueJob(execution.JobID, execution.ExecutionToken, refused.reason); berr != nil {
					return berr
				}
				// The condition may have cleared between the check that refused and the
				// block just written, when its resumer found nothing held: look again,
				// and resume now rather than leave the Job held for good.
				a.ctx.resumeIfHoldCleared(refused.reason, input.ReductionID)
				return nil
			}
			if errors.Is(err, errReductionStartCancelled) {
				return a.ctx.finishQueueJob(execution, jobs.StateCancelled, nil, nil)
			}
			if errors.Is(err, errDispatchAccountDeleted) {
				return a.ctx.answerDispatchCheck(execution, err)
			}
			if errors.Is(err, ErrReductionBusy) {
				return a.ctx.blockQueueJob(execution.JobID, execution.ExecutionToken, "reduction-busy")
			}
			if isReductionGone(err) {
				return a.ctx.blockQueueJob(execution.JobID, execution.ExecutionToken, "reduction-missing")
			}
			return err
		}
	} else if ref, ok := entry.CanonicalExecution(); !ok || ref.ExecutionToken != execution.ExecutionToken {
		if !entry.AttachCanonical(download_queue.CanonicalRef{
			JobID: execution.JobID, ExecutionToken: execution.ExecutionToken,
		}) {
			return fmt.Errorf("the queue entry %s publishes into another Job", entry.ID)
		}
	}

	if snap := entry.Snapshot(); queueJobTerminal(snap.Status) {
		return a.ctx.finishQueueExecution(execution, snap, func(finished *download_queue.DownloadJob) error {
			return a.publishOutcome(execution, input, finished)
		})
	}
	snap, err := a.ctx.waitForQueueExecution(ctx, execution, entry)
	if err != nil {
		return err
	}
	return a.ctx.finishQueueExecution(execution, snap, func(finished *download_queue.DownloadJob) error {
		return a.publishOutcome(execution, input, finished)
	})
}

// forExecution returns this adapter bound to the principal one execution acts as,
// so that what the dispatch *authorizes* is read through the actor's view of the
// subtree.
//
// When the claim carries an owner, the clustering's own reads are not governed by
// this binding: runReductionComputeOwned rebinds to the Reduction owner's account at
// compute start (boundToReductionOwner). This binding is the handle for the dispatch
// checks, and the one a run with no owner to check clusters on. A capacity-queued
// run, a Retry and a redispatched Job reach here with no request behind them, so the
// recorded actor is the only principal left. A read that failed binds nothing and is
// returned (dispatchBinding).
func (a *reductionComputeAdapter) forExecution(execution jobs.Execution) (*reductionComputeAdapter, error) {
	if a.ctx == nil || execution.Access.UserID == 0 {
		return a, nil
	}
	bound, err := a.ctx.dispatchBinding(execution.Access.UserID)
	if err != nil {
		return nil, err
	}
	return &reductionComputeAdapter{ctx: bound, kind: a.kind}, nil
}

// refusalReason answers why this execution may not start, or an empty string.
//
// Everything here was checked when the request arrived, and none of it is a standing
// permission: a Retry runs as whoever asked for the retry, a queued Job may run after
// the deployment restarted, and a principal's role or subtree may have narrowed since.
// The Reduction's own visibility is the owner predicate — the row is not subtree-scoped
// itself, only everything it reaches is — so it is asked with the acting principal's
// owner filter, exactly as the HTTP surface asks it.
func (a *reductionComputeAdapter) refusalReason(execution jobs.Execution, input *reductionComputeJobInput) (string, error) {
	if execution.Access.UserID == 0 {
		return "", nil
	}
	if err := a.ctx.requireWriteRole("run a clustering run"); err != nil {
		return "role-refused", nil
	}
	owner, restricted := reductionOwnerFilter(a.ctx.Principal())
	if _, err := a.ctx.loadReductionForUpdate(input.ReductionID, owner, restricted); err != nil {
		if errors.Is(err, ErrReductionNotFound) {
			return "reduction-refused", nil
		}
		// A read that failed says nothing about the Reduction or the account.
		return "", err
	}
	return "", nil
}

// reductionOwnerFilter is the owner predicate a principal reads a Reduction under:
// administrators (and the auth-off super-user) see every row, and every other
// principal only its own. It is the application layer's copy of the HTTP surface's
// rule, expressed in the terms the predicate itself takes.
func reductionOwnerFilter(principal *auth.Principal) (*uint, bool) {
	if principal == nil || principal.IsAdmin() || principal.UserID == 0 {
		return nil, false
	}
	id := principal.UserID
	return &id, true
}

// start takes the Reduction's compute claim and submits the clustering run.
//
// It is the request path's own claim, not a replay of one: the row is read as it
// stands and taken under a fresh generation, so a Job whose original execution died
// does not resurrect a claim the deadline already retired, and a newer run that took
// the row in the meantime is what this one is superseded by rather than what it
// overwrites.
func (a *reductionComputeAdapter) start(ctx context.Context, execution jobs.Execution, input *reductionComputeJobInput) (*download_queue.DownloadJob, error) {
	// A Reduction the migration has not moved to tables yet is waited for, not
	// refused: the Job stays claimed and runs once the plan is published (design D12).
	reduction, err := a.awaitUpgrade(ctx, execution, input.ReductionID)
	if err != nil {
		return nil, err
	}
	if EffectiveReductionStatus(reduction) == models.ReductionStatusComputing {
		return nil, ErrReductionBusy
	}
	// The Postgres similarity indexes build CONCURRENTLY beside the server, so a
	// compute queued before they finish waits for them like it waits for the
	// upgrade; failing at dispatch would end the Job for a condition that passes.
	if err := a.awaitSimilarityIndexes(ctx, execution); err != nil {
		return nil, err
	}
	// Both waits can run for many minutes, and the authorization Dispatch made
	// before them is not a standing permission: an administrator may have disabled,
	// demoted or re-scoped the account meanwhile. Ask again, against the account as
	// it stands now, immediately before the claim, and run under that binding.
	if a.ctx.executionCancelled(execution) {
		return nil, errReductionStartCancelled
	}
	if err := a.ctx.accountStillBound(a.ctx.db); err != nil {
		if errors.Is(err, ErrAccountChanged) {
			return nil, &reductionStartRefusal{reason: "account-changed"}
		}
		return nil, err
	}
	fresh, err := a.forExecution(execution)
	if err != nil {
		return nil, err
	}
	a = fresh
	reason, err := a.refusalReason(execution, input)
	if err != nil {
		return nil, err
	}
	if reason != "" {
		return nil, &reductionStartRefusal{reason: reason}
	}
	nonce, generation, err := a.ctx.beginReductionComputeStoreAs(reduction.ID, reduction.Version, reduction.CreatedByUserId)
	if err != nil {
		return nil, err
	}
	if reductionStartAfterClaimHook != nil {
		reductionStartAfterClaimHook(execution)
	}
	// A cancel recorded after the check above and before this claim has no queue
	// entry to stop and nothing else to read it, so the intent is asked once more
	// under the claim. The claim is released as a failed run, the way a cancelled
	// compute leaves a row, and the Job ends cancelled.
	if a.ctx.executionCancelled(execution) {
		if writeErr := a.ctx.storeFailCompute(reduction.ID, nonce, generation, errReductionStartCancelled); writeErr != nil {
			return nil, writeErr
		}
		return nil, errReductionStartCancelled
	}
	legacyID, err := a.ctx.jobHandleFor(execution.JobID, ReductionComputeHandleNamespace)
	if err != nil {
		return nil, err
	}
	if legacyID == "" {
		legacyID = download_queue.NewJobID()
	}
	entry, err := a.ctx.startReductionComputeQueueJob(
		reduction.ID, nonce, generation, legacyID,
		jobs.ExecutionRef{JobID: execution.JobID, ExecutionToken: execution.ExecutionToken},
		a.ctx.jobOwnerFor(execution.JobID),
		reduction.CreatedByUserId,
	)
	if err != nil {
		return nil, err
	}
	// A cancel recorded between the read above and the entry's existence found no
	// entry to stop. The intent is durable before this read and the entry exists
	// before it, so either that cancel reached the entry or this read sees the
	// intent; the entry's context is cancelled before the run can land.
	if a.ctx.executionCancelled(execution) {
		_ = a.ctx.downloadManager.Cancel(entry.ID)
	}
	return entry, nil
}

// reductionStartAfterClaimHook runs once a start holds its claim and before it
// submits the queue entry. Only a test sets it, to record a cancel in that window.
var reductionStartAfterClaimHook func(execution jobs.Execution)

// reductionBeforeHoldHook runs between the refusal of a start and the block that
// records it. Only a test sets it, to publish the migration in that window.
var reductionBeforeHoldHook func(reason string)

// reductionStartRefusal is a start that must end the Job blocked with a reason.
type reductionStartRefusal struct {
	reason string
	// cause is the condition the run is held for, when one is waiting to clear.
	cause error
}

func (r *reductionStartRefusal) Error() string {
	if r.cause != nil {
		return "the clustering run may not start: " + r.reason + ": " + r.cause.Error()
	}
	return "the clustering run may not start: " + r.reason
}

func (r *reductionStartRefusal) Unwrap() error { return r.cause }

// Reasons a run is held for a condition that clears on its own. Each has a
// resumer: the migration's publication, and the index build's completion.
const (
	reductionHoldMigrationPending = "migration-pending"
	reductionHoldIndexesBuilding  = "indexes-building"
)

// errReductionStartCancelled ends a start whose Job was cancelled while it waited.
var errReductionStartCancelled = errors.New("the clustering run was cancelled before it started")

// executionCancelled reports whether the durable Job carries a cancel intent. A
// queued run has no queue entry to cancel while it waits for the migration or the
// indexes, so the intent recorded on the Job is the only signal it will ever get.
func (ctx *MahresourcesContext) executionCancelled(execution jobs.Execution) bool {
	service := ctx.JobService()
	if service == nil || execution.JobID == "" {
		return false
	}
	current, err := service.Get(ctx.jobDeps(), jobs.Access{Administrator: true}, execution.JobID)
	if err != nil {
		return false
	}
	return current.ControlIntent == jobs.ControlIntentCancel
}

// reductionUpgradePoll is how often a start that waits in the worker looks again.
var reductionUpgradePoll = 2 * time.Second

// reductionUpgradeMaxWait is how long a start waits in the worker for the migration
// before it holds the Job as "migration-pending". It is zero: a wait inside the
// worker occupies an execution slot, up to the deployment's budget, for a condition
// that has nothing to do with the work the slot is for. The Job is held at once
// (blocked, the slot released) and the migration's publication resumes it
// (resumeBlockedReductionComputes). A test sets it to exercise the wait itself.
var reductionUpgradeMaxWait = time.Duration(0)

// awaitUpgrade loads the Reduction a queued compute names. A plan that is still the
// legacy document is waited for up to reductionUpgradeMaxWait, then held. The wait
// ends when the migration publishes, the limit passes, the Reduction is deleted, or
// the run is cancelled.
func (a *reductionComputeAdapter) awaitUpgrade(ctx context.Context, execution jobs.Execution, reductionID uint) (*models.ResourceReduction, error) {
	deadline := time.Now().Add(reductionUpgradeMaxWait)
	for {
		if a.ctx.executionCancelled(execution) {
			return nil, errReductionStartCancelled
		}
		reduction, err := a.ctx.loadReductionForUpdate(reductionID, nil, false)
		if err != nil {
			return nil, err
		}
		if reduction.PlanSchema != 0 {
			return reduction, nil
		}
		if !time.Now().Before(deadline) {
			// The migration is slow, not the compute wrong: the Job is held, not failed
			// (design D12), and its Resume runs it once the plan is published.
			return nil, &reductionStartRefusal{reason: reductionHoldMigrationPending}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(reductionUpgradePoll):
		}
	}
}

// reductionIndexMaxWait is how long a start waits in the worker for the similarity
// distance indexes, zero for the reason reductionUpgradeMaxWait is.
var reductionIndexMaxWait = time.Duration(0)

// awaitSimilarityIndexes returns once both similarity distance indexes read valid.
// Only ErrReductionIndexesBuilding is held for; past the limit the Job is held as
// "indexes-building" (the build's completion resumes it), and a cancelled run stops
// at once.
func (a *reductionComputeAdapter) awaitSimilarityIndexes(ctx context.Context, execution jobs.Execution) error {
	deadline := time.Now().Add(reductionIndexMaxWait)
	for {
		if a.ctx.executionCancelled(execution) {
			return errReductionStartCancelled
		}
		err := a.ctx.requireSimilarityIndexes()
		if !errors.Is(err, ErrReductionIndexesBuilding) {
			return err
		}
		if !time.Now().Before(deadline) {
			return &reductionStartRefusal{reason: reductionHoldIndexesBuilding, cause: err}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(reductionUpgradePoll):
		}
	}
}

func (a *reductionComputeAdapter) publishOutcome(execution jobs.Execution, input *reductionComputeJobInput, snap *download_queue.DownloadJob) error {
	switch snap.Status {
	case download_queue.JobStatusCompleted:
		reference, err := json.Marshal(map[string]any{"reductionId": input.ReductionID})
		if err != nil {
			return err
		}
		if _, err := execution.Output(jobs.OutputInput{
			Key:       jobReductionOutput,
			Type:      jobs.OutputTypeEntity,
			Label:     "Resource Reduction",
			Reference: reference,
			Required:  true,
		}); err != nil {
			// A refused publication is a write that did not land, not a clustering run
			// that produced nothing: the plan is in the row and this is the reference to
			// it. The execution's owner retries the publication, and the Job stays
			// running until it lands.
			return err
		}
		if err := a.ctx.finishQueueJob(execution, jobs.StateSucceeded, nil, []string{jobReductionOutput}); err != nil {
			return err
		}
		// Refresh the migration source hash only after the canonical Job outcome
		// and its required output have committed. A crash between those writes is
		// still recoverable: migration resolves the same durable handle on startup.
		var reduction models.ResourceReduction
		if err := a.ctx.db.Select(reductionColumns).First(&reduction, input.ReductionID).Error; err == nil {
			if err := a.ctx.recordDualPublishedReduction(reduction, time.Now().UTC()); err != nil {
				a.ctx.Logger().Warning(models.LogActionSystem, "resource_reduction", nil, fmt.Sprint(input.ReductionID), "canonical source mapping could not be refreshed", nil)
			}
		}
		return nil
	case download_queue.JobStatusCancelled:
		return a.ctx.finishQueueJob(execution, jobs.StateCancelled, nil, nil)
	default:
		return a.ctx.finishQueueJob(execution, jobs.StateFailed,
			&jobs.Failure{
				Code:    "reduction-compute-failed",
				Class:   jobs.FailureClassInternal,
				Message: "the Resource Reduction could not be clustered",
			},
			nil)
	}
}

// Reconcile answers what should happen to one clustering run whose claim expired.
//
// The Reduction row is the evidence, and it is decisive in a way the other Kinds'
// files are not: a run that landed its plan set the row to `ready` and stamped the
// queue id that wrote it, so a Job whose entry is gone can be *succeeded* — with its
// output published under the expired claim's own token — rather than run again over
// a plan that is already there. Everything else is queued again, and that is safe
// for the reason the Kind's claim is: a re-run takes the row under a fresh
// generation, and the run it supersedes discards its own plan at the end rather
// than writing it.
func (a *reductionComputeAdapter) Reconcile(_ context.Context, request jobs.ReconcileRequest) (jobs.ReconcileDecision, error) {
	if a.ctx == nil || a.ctx.downloadManager == nil {
		return jobs.ReconcileExternalWorkUnproven, nil
	}
	if entry, found := a.ctx.queueEntryFor(request.Snapshot.ID); found {
		if !queueJobTerminal(entry.GetStatus()) {
			return jobs.ReconcileResume, nil
		}
		return jobs.ReconcileQueue, nil
	}
	input, err := reductionComputeInputOf(request.Input)
	if err != nil {
		// The input names the Reduction this run is about, and a reconciler that
		// cannot read it can decide nothing about the work: the execution that sealed
		// it may be computing in the process that holds the key. Blocking here — which
		// this did — released the claim, the token and the deployment-wide capacity of
		// a run that may still be walking the Extent, which is the duplicate dispatch
		// §3 forbids. The one answer that needs no input is positive proof that the
		// runtime which started it is gone.
		return a.ctx.queueOnlyIfTheRuntimeIsProvedGone(request), nil
	}
	reduction, err := a.ctx.loadReductionForUpdate(input.ReductionID, nil, false)
	if err != nil {
		return jobs.ReconcileFail, nil
	}
	handle, err := a.ctx.jobHandleFor(request.Snapshot.ID, ReductionComputeHandleNamespace)
	if err != nil {
		return jobs.ReconcileExternalWorkUnproven, nil
	}
	if reduction.Status == models.ReductionStatusReady && handle != "" && reduction.ComputeJobID == handle {
		outputs, err := a.ctx.jobOutputsFor(request.Snapshot.ID)
		if err != nil {
			return jobs.ReconcileExternalWorkUnproven, nil
		}
		if _, published := findJobOutput(outputs, jobReductionOutput); !published {
			reference, err := json.Marshal(map[string]any{"reductionId": reduction.ID})
			if err != nil {
				return jobs.ReconcileExternalWorkUnproven, nil
			}
			if _, err := request.Execution.Output(jobs.OutputInput{
				Key:       jobReductionOutput,
				Type:      jobs.OutputTypeEntity,
				Label:     "Resource Reduction",
				Reference: reference,
				Required:  true,
			}); err != nil {
				return jobs.ReconcileExternalWorkUnproven, nil
			}
		}
		return jobs.ReconcileSucceed, nil
	}
	// Nothing this process can see produced the plan, and the row is not `ready` under
	// this Job's own handle. The row may still be `computing` in a process this one
	// cannot inspect, and that is the whole difference between a re-run and a duplicate:
	// a replacement dispatched over a live run takes the row's generation and the live
	// run then discards its own plan, while the Job that released the claim is blocked
	// as soon as `start` finds the row busy — its capacity gone and the work still
	// running. §3 permits the replacement only once the claim's own runtime is proved
	// gone, which is what this asks.
	return a.ctx.queueOnlyIfTheRuntimeIsProvedGone(request), nil
}

// CleanupArtifacts accounts for one clustering run's outputs: its output is the
// Reduction row itself, a domain record the library owns and never a file this Kind
// staged.
func (a *reductionComputeAdapter) CleanupArtifacts(_ context.Context, _ jobs.ArtifactCleanupRequest) (jobs.ArtifactCleanupResult, error) {
	return jobs.ArtifactCleanupResult{}, nil
}

// Commands reports what one clustering run offers.
//
// Cancel is cooperative — the queue's cancellation reaches the runFn's context and
// the clustering loop asks it between phases. Retry is advertised only while the
// Reduction row itself says the work can be done again, because that row is the
// authority on whether a run is wanted.
func (a *reductionComputeAdapter) Commands(_ context.Context, commandContext jobs.CommandContext) ([]jobs.Command, error) {
	// §8: a principal demoted below "may write" keeps the history and loses the
	// controls over it.
	if a.ctx.commandActorRefusal(commandContext.Deps, commandContext.Access, "") != "" {
		return nil, nil
	}
	commands := []jobs.Command{{
		Key:          jobs.CommandCancel,
		Label:        "Cancel",
		Destructive:  true,
		Bulk:         true,
		Confirmation: "Stop clustering? The Reduction keeps the plan it had.",
	}}
	state := commandContext.Snapshot.State
	if state == jobs.StateBlocked {
		// A run held for the migration (or a busy Reduction) goes back to the queue
		// by Resume: the dispatch that blocked it asks its questions again.
		commands = append(commands, jobs.Command{Key: jobs.CommandResume, Label: "Resume"})
		return commands, nil
	}
	if state != jobs.StateFailed && state != jobs.StateCancelled && state != jobs.StateInterrupted {
		return commands, nil
	}
	var summary reductionComputeSummary
	raw := commandContext.Snapshot.Summary
	if len(raw) == 0 || !json.Valid(raw) || json.Unmarshal(raw, &summary) != nil || summary.ReductionID == 0 {
		return commands, nil
	}
	if a.ctx.reductionComputableOn(commandContext.Deps, summary.ReductionID) {
		commands = append(commands, jobs.Command{Key: jobs.CommandRetry, Label: "Compute again", Bulk: true})
	}
	return commands, nil
}

// reductionComputableOn answers whether the row one Job names can be clustered again:
// it is there, and it is not already computing or already computed. A row whose
// compute deadline has passed reads as failed, which is exactly the state this
// mechanism exists to make recomputable.
// It uses the caller's own handle for the advertisement the command plane
// re-asks inside its transaction.
func (ctx *MahresourcesContext) reductionComputableOn(deps jobs.Deps, reductionID uint) bool {
	if ctx == nil || deps.DB == nil || reductionID == 0 {
		return false
	}
	var reduction models.ResourceReduction
	if err := deps.DB.Select(reductionColumns).First(&reduction, reductionID).Error; err != nil {
		return false
	}
	return EffectiveReductionStatus(&reduction) == models.ReductionStatusFailed
}

// isReductionGone reports whether a dispatch refusal means the Reduction itself
// cannot be read — deleted, or never there.
func isReductionGone(err error) bool {
	return errors.Is(err, gorm.ErrRecordNotFound)
}

// ExecuteCommand runs one control the host decided this Kind owns.
func (a *reductionComputeAdapter) ExecuteCommand(_ context.Context, execution jobs.CommandExecution) (jobs.CommandOutcome, error) {
	if a.ctx == nil || a.ctx.downloadManager == nil {
		return jobs.CommandOutcome{}, errors.New("the download queue is not available")
	}
	if execution.Key == jobs.CommandResume {
		// A held run has no worker: the host returns the Job to the queue, and the
		// dispatch that follows starts it inside a fresh claim.
		return jobs.CommandOutcome{Status: jobs.CommandStatusSucceeded, Message: "queued to start again"}, nil
	}
	if execution.Key != jobs.CommandCancel {
		return jobs.CommandOutcome{}, fmt.Errorf("%w: %s", jobs.ErrCommandNotAdvertised, execution.Key)
	}
	handle, err := a.ctx.jobHandleFor(execution.JobID, ReductionComputeHandleNamespace)
	if err != nil {
		return jobs.CommandOutcome{}, err
	}
	if handle == "" {
		return jobs.CommandOutcome{Status: jobs.CommandStatusSucceeded, Message: "the clustering run is no longer active"}, nil
	}
	if _, found := a.ctx.downloadManager.GetJob(handle); !found {
		return jobs.CommandOutcome{Status: jobs.CommandStatusSucceeded, Message: "the clustering run is no longer active"}, nil
	}
	if err := a.ctx.downloadManager.Cancel(handle); err != nil {
		var conflict *download_queue.StateConflictError
		if errors.As(err, &conflict) {
			return jobs.CommandOutcome{Status: jobs.CommandStatusSucceeded, Message: "the clustering run had already finished"}, nil
		}
		return jobs.CommandOutcome{}, err
	}
	return jobs.CommandOutcome{Status: jobs.CommandStatusSucceeded, Message: "cancelling"}, nil
}

// startReductionComputeQueueJob submits one clustering run's queue entry, with the
// generation its worker must claim and the durable identity it publishes into.
func (ctx *MahresourcesContext) startReductionComputeQueueJob(
	reductionID uint,
	nonce string,
	generation string,
	legacyID string,
	ref jobs.ExecutionRef,
	ownerUserID *uint,
	claimOwner *uint,
) (*download_queue.DownloadJob, error) {
	if ctx == nil || ctx.downloadManager == nil {
		return nil, errors.New("the download queue is not available")
	}
	// The owner is named at construction rather than set afterwards: under -auth the
	// SSE stream drops any event whose job the principal may not see, so a job with no
	// owner yet never reaches its own submitter's panel — which is the only place the
	// progress of this run is visible.
	opts := download_queue.JobOptions{
		Source:       download_queue.JobSourceResourceReduction,
		InitialPhase: "clustering",
		OwnerUserID:  ownerUserID,
	}
	runFn := func(jobCtx context.Context, j *download_queue.DownloadJob, p download_queue.ProgressSink) error {
		// The row is told which job owns it here, from inside the worker, and not by
		// the caller after the submission returns. The submission starts the goroutine
		// before it returns, so a fast run could finish and find compute_job_id still
		// empty — read that as "a newer job owns this row", discard its own finished
		// plan, and leave the Reduction at `computing` with nothing alive to move it
		// off.
		if claimErr := ctx.claimReductionComputeJob(reductionID, nonce, j.ID); claimErr != nil {
			// A superseded run leaves the row alone: the newer request owns it and will
			// report its own outcome. Every other failure has to be recorded here,
			// because nothing downstream will — this run never reached
			// runReductionCompute, and an unrecorded refusal leaves the Reduction at
			// `computing` with nothing alive to move it until its deadline.
			if !errors.Is(claimErr, ErrReductionComputeSuperseded) {
				if writeErr := ctx.storeFailCompute(reductionID, nonce, generation, claimErr); writeErr != nil {
					ctx.Logger().Warning(models.LogActionUpdate, "resource_reduction", &reductionID, "",
						"Could not record a clustering job that failed to claim its slot: "+writeErr.Error(), nil)
				}
			}
			return claimErr
		}
		return ctx.runReductionComputeOwned(jobCtx, reductionID, j.ID, generation, p, claimOwner, true)
	}
	if ref.JobID == "" {
		return ctx.downloadManager.SubmitJobWithOptions(opts, runFn)
	}
	return ctx.submitQueueJob(opts, legacyID, ref, runFn)
}

// ErrReductionOwnerUnavailable is what a clustering run records when the account that
// owns the Reduction is disabled or gone, so there is no principal to cluster as.
var ErrReductionOwnerUnavailable = errors.New("the account that owns this Resource Reduction is disabled or deleted, so it cannot be computed")

// boundToReductionOwner returns this context bound to the Reduction owner's account,
// so a clustering run reaches exactly what the owner could reach.
//
// A Recompute by an administrator, or a Retry that ran under the administrator who
// pressed it, otherwise clusters on an unscoped handle and stores Clusters whose
// members lie outside a confined owner's subtree. Extent ids the owner named but may
// not see resolve to nothing under the owner's binding for the same reason.
//
// It does nothing when the claim carries no owner to check (checkOwner false) or the
// row has no owner id. Otherwise it always reads the owner's account afresh, even
// when the handle is already bound to that same account: a queued run is bound at
// dispatch and may wait for capacity before it starts, and the account can be
// disabled or have its scope changed in between. An owner who is disabled or deleted
// since the claim fails closed with ErrReductionOwnerUnavailable instead of running
// on the caller's wider handle. The reads end when parent is cancelled (the
// job's context), so a cancelled run does not wait out a stalled read.
func (ctx *MahresourcesContext) boundToReductionOwner(parent context.Context, owner *uint, checkOwner bool) (*MahresourcesContext, error) {
	if !checkOwner || owner == nil || *owner == 0 {
		return ctx, nil
	}
	// One read both decides whether the owner may run and supplies the
	// principal bound: a second read could see a disable the first missed and
	// bind a deny-all principal without an error, so the run would go on and
	// replace the plan with an empty one.
	return ctx.dispatchBindingAccount(parent, *owner, func(user *models.User) error {
		if user == nil || user.Disabled {
			return ErrReductionOwnerUnavailable
		}
		return nil
	})
}
