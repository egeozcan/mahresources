package application_context

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"gorm.io/gorm"
	"mahresources/jobs"
	"mahresources/models"
)

const (
	// JobKindSchemaConflictCheck is a background scan checking existing entities
	// in a category against its concrete MetaSchema rules.
	JobKindSchemaConflictCheck    = "schema-conflict-check"
	jobSchemaConflictCheckVersion = 1
)

type schemaConflictCheckInput struct {
	CarrierType string `json:"carrierType"`
	CarrierID   uint   `json:"carrierId"`
	SchemaHash  string `json:"schemaHash"`
	Generation  int64  `json:"generation"`
}

func schemaConflictCheckInputOf(raw json.RawMessage) (*schemaConflictCheckInput, error) {
	if len(raw) == 0 || !json.Valid(raw) {
		return nil, errors.New("schema conflict check job input is not valid JSON")
	}
	var in schemaConflictCheckInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, fmt.Errorf("schema conflict check job input is not readable: %w", err)
	}
	if _, _, _, _, ok := carrierTableInfo(in.CarrierType); !ok {
		return nil, fmt.Errorf("unknown carrier type %q", in.CarrierType)
	}
	if in.CarrierID == 0 {
		return nil, errors.New("carrierId is required")
	}
	if in.SchemaHash == "" {
		return nil, errors.New("schemaHash is required")
	}
	if in.Generation <= 0 {
		return nil, errors.New("generation must be positive")
	}
	return &in, nil
}

func schemaConflictCheckJobCodec() jobs.ReplayCodec {
	return jobs.ReplayCodec{
		Sanitize: func(input json.RawMessage) (json.RawMessage, error) {
			decoded, err := schemaConflictCheckInputOf(input)
			if err != nil {
				return nil, err
			}
			return json.Marshal(decoded)
		},
		Encode: func(input json.RawMessage) (json.RawMessage, error) {
			if _, err := schemaConflictCheckInputOf(input); err != nil {
				return nil, err
			}
			return input, nil
		},
		Decode: func(payload json.RawMessage, version uint) (json.RawMessage, error) {
			if version != jobSchemaConflictCheckVersion {
				return nil, fmt.Errorf("%w: schema conflict check v%d input", jobs.ErrReplayCodecUnregistered, version)
			}
			if _, err := schemaConflictCheckInputOf(payload); err != nil {
				return nil, err
			}
			return payload, nil
		},
		Migrate: func(payload json.RawMessage, fromVersion, toVersion uint) (json.RawMessage, error) {
			if fromVersion != toVersion {
				return nil, fmt.Errorf("jobs: no schema conflict check input migration from v%d to v%d", fromVersion, toVersion)
			}
			return payload, nil
		},
	}
}

func (ctx *MahresourcesContext) submitSchemaConflictCheckJob(plan carrierCheckPlan) (string, error) {
	service, err := ctx.requireJobService()
	if err != nil {
		return "", err
	}
	rawInput, err := json.Marshal(schemaConflictCheckInput{
		CarrierType: plan.carrierType,
		CarrierID:   plan.carrierID,
		SchemaHash:  plan.schemaHash,
		Generation:  plan.generation,
	})
	if err != nil {
		return "", err
	}
	title := boundedJobTitle("Check schema conflicts: " + plan.carrierName)
	if plan.carrierName == "" {
		title = boundedJobTitle(fmt.Sprintf("Check schema conflicts: %s #%d", plan.carrierType, plan.carrierID))
	}
	owner := ctx.queueSubmitterOwner()
	snap, err := service.Accept(ctx.jobDeps(), jobs.Acceptance{
		Kind:        JobKindSchemaConflictCheck,
		KindVersion: jobSchemaConflictCheckVersion,
		State:       jobs.StateQueued,
		OwnerUserID: owner,
		ActorUserID: owner,
		Origin:      "api",
		Title:       title,
		Replay:      jobs.ReplayInput{Input: rawInput},
	})
	if err != nil {
		return "", err
	}
	return snap.ID, nil
}

type schemaConflictCheckAdapter struct {
	ctx *MahresourcesContext
}

func (a *schemaConflictCheckAdapter) Definition() jobs.Definition {
	return jobs.Definition{
		Kind:        JobKindSchemaConflictCheck,
		KindVersion: jobSchemaConflictCheckVersion,
		Restorable:  true,
		Visibility:  jobs.VisibilityOwner,
	}
}

func (a *schemaConflictCheckAdapter) forExecution(execution jobs.Execution) (*schemaConflictCheckAdapter, error) {
	if a.ctx == nil || execution.Access.UserID == 0 {
		return a, nil
	}
	bound, err := a.ctx.dispatchBinding(execution.Access.UserID)
	if err != nil {
		return nil, err
	}
	return &schemaConflictCheckAdapter{ctx: bound}, nil
}

func (a *schemaConflictCheckAdapter) Dispatch(ctx context.Context, execution jobs.Execution) error {
	if a == nil || a.ctx == nil {
		return errors.New("schema conflict check context is not available")
	}
	if execution.KindVersion != jobSchemaConflictCheckVersion {
		return fmt.Errorf("%w: schema conflict check v%d input", jobs.ErrReplayCodecUnregistered, execution.KindVersion)
	}
	input, err := schemaConflictCheckInputOf(execution.Input)
	if err != nil {
		return err
	}

	bound, err := a.forExecution(execution)
	if err != nil {
		// If the acting account was deleted, settle SchemaCheckState so it never
		// strands in pending while answerDispatchCheck fails the Job.
		if errors.Is(err, errDispatchAccountDeleted) {
			a.ctx.failSchemaCheckState(input.CarrierType, input.CarrierID, input.SchemaHash, input.Generation, "acting account no longer exists")
		}
		return a.ctx.answerDispatchCheck(execution, err)
	}
	a = bound
	a.ctx.dispatchChecksAnswered(execution.JobID)

	if execution.Access.UserID != 0 {
		if err := a.ctx.requireTemplateCarrierEdit(input.CarrierType, "checking schema conflicts"); err != nil {
			a.ctx.failSchemaCheckState(input.CarrierType, input.CarrierID, input.SchemaHash, input.Generation, "permission revoked before scan started")
			return a.ctx.blockQueueJob(execution.JobID, execution.ExecutionToken, "role-refused")
		}
	}

	service := a.ctx.JobService()
	hook := &schemaScanJobHook{
		jobID:          execution.JobID,
		executionToken: execution.ExecutionToken,
		isCancelled: func() (bool, error) {
			if service == nil {
				return false, nil
			}
			snap, sErr := service.Get(a.ctx.jobDeps(), jobs.Access{Administrator: true}, execution.JobID)
			if sErr != nil {
				return false, sErr
			}
			return snap.ControlIntent == jobs.ControlIntentCancel, nil
		},
		reportProgress: func(checked, total int64) {
			if service == nil {
				return
			}
			c := checked
			t := total
			_, _ = service.UpdateProgress(a.ctx.jobDeps(), jobs.ExecutionRef{
				JobID:          execution.JobID,
				ExecutionToken: execution.ExecutionToken,
			}, jobs.Progress{
				Completed: &c,
				Total:     &t,
				Unit:      "records",
				Message:   fmt.Sprintf("Checked %d of %d records", checked, total),
			})
		},
	}

	_, _, scanErr := a.ctx.runSchemaConflictScan(ctx, input.CarrierType, input.CarrierID, input.SchemaHash, input.Generation, hook)
	switch {
	case scanErr == nil || errors.Is(scanErr, errSchemaScanSuperseded):
		return a.ctx.finishQueueJob(execution, jobs.StateSucceeded, nil, nil)
	case errors.Is(scanErr, errSchemaScanUserCanceled):
		a.ctx.failSchemaCheckState(input.CarrierType, input.CarrierID, input.SchemaHash, input.Generation, "Canceled")
		return a.ctx.finishQueueJob(execution, jobs.StateCancelled, nil, nil)
	case errors.Is(scanErr, context.Canceled), errors.Is(scanErr, context.DeadlineExceeded):
		// Graceful shutdown or lost lease: leave both SchemaCheckState and Job
		// unfinished so Reconcile resumes cleanly after restart.
		return nil
	default:
		a.ctx.failSchemaCheckState(input.CarrierType, input.CarrierID, input.SchemaHash, input.Generation, scanErr.Error())
		return scanErr
	}
}

func (a *schemaConflictCheckAdapter) Reconcile(_ context.Context, request jobs.ReconcileRequest) (jobs.ReconcileDecision, error) {
	if a == nil || a.ctx == nil {
		return jobs.ReconcileExternalWorkUnproven, nil
	}
	input, err := schemaConflictCheckInputOf(request.Input)
	if err != nil {
		return jobs.ReconcileFail, nil
	}
	var state models.SchemaCheckState
	err = unscopedTx(a.ctx.db).
		Where("carrier_type = ? AND carrier_id = ?", input.CarrierType, input.CarrierID).
		First(&state).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		// Carrier was deleted before restart: work is superseded.
		return jobs.ReconcileSucceed, nil
	}
	if err != nil {
		return jobs.ReconcileExternalWorkUnproven, nil
	}
	if state.SchemaHash != input.SchemaHash || state.Generation != input.Generation {
		// Newer scan or schema change superseded this run.
		return jobs.ReconcileSucceed, nil
	}
	if state.Status == models.SchemaCheckStatusCompleted {
		return jobs.ReconcileSucceed, nil
	}
	return a.ctx.queueOnlyIfTheRuntimeIsProvedGone(request), nil
}

func (*schemaConflictCheckAdapter) CleanupArtifacts(context.Context, jobs.ArtifactCleanupRequest) (jobs.ArtifactCleanupResult, error) {
	return jobs.ArtifactCleanupResult{}, nil
}

func (*schemaConflictCheckAdapter) Commands(context.Context, jobs.CommandContext) ([]jobs.Command, error) {
	return nil, nil
}

func (*schemaConflictCheckAdapter) ExecuteCommand(context.Context, jobs.CommandExecution) (jobs.CommandOutcome, error) {
	return jobs.CommandOutcome{}, jobs.ErrCommandNotAdvertised
}

func (*schemaConflictCheckAdapter) SelectCommandJobs(context.Context, jobs.CommandFilterRequest) (*gorm.DB, bool, error) {
	return nil, false, nil
}
