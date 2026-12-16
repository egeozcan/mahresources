package application_context

import (
	"context"
	"testing"
	"time"

	"mahresources/auth"
	"mahresources/jobs"
	"mahresources/models"
	"mahresources/models/query_models"
)

// A refused apply gives its consumed plan back before the block is published. When
// the legacy-handle read that finds the consumed file fails, the dispatch must wait
// and ask again, not block the Job over a plan that stayed at the old Job's path.
func TestARefusedImportApplyIsNotBlockedWhileItsPlanCannotBeRestored(t *testing.T) {
	first := newJobHarnessContext(t, false)
	first.Config.MaxJobConcurrency = 1
	key := sharedReplayKey(t)
	holdJobReplayKey(t, first, key)
	other, otherRuntime := newSecondProcessJobContext(t, first, key)

	actor, err := first.CreateUser(&UserInput{
		Username: "import-restore-actor", Password: "correct-horse-battery", Role: models.RoleUser,
	})
	if err != nil {
		t.Fatalf("create the actor: %v", err)
	}
	actorCtx := first.WithPrincipal(auth.FromUser(actor))

	handle := "imp-restore-fail-1"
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

	group := &models.Group{Name: "restore-fail-scope"}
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

	// The handle read fails from here: the restore cannot find the consumed file.
	if err := other.db.Exec("ALTER TABLE job_legacy_handles RENAME TO job_legacy_handles_away").Error; err != nil {
		t.Fatalf("break the legacy handle read: %v", err)
	}
	restored := false
	defer func() {
		if !restored {
			other.db.Exec("ALTER TABLE job_legacy_handles_away RENAME TO job_legacy_handles")
		}
	}()
	for i := 0; i < 4; i++ {
		otherRuntime.tick(context.Background())
		time.Sleep(50 * time.Millisecond)
	}
	snap, err := other.JobService().Get(other.jobDeps(), jobs.Access{Administrator: true}, apply.CanonicalJobID)
	if err == nil && snap.State == jobs.StateBlocked {
		t.Fatalf("the apply was blocked while its plan could not be restored")
	}

	// The read recovers; the deferral runs out and the refusal lands with the plan back.
	if err := other.db.Exec("ALTER TABLE job_legacy_handles_away RENAME TO job_legacy_handles").Error; err != nil {
		t.Fatalf("repair the legacy handle read: %v", err)
	}
	restored = true
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		otherRuntime.tick(context.Background())
		snap, err = other.JobService().Get(other.jobDeps(), jobs.Access{Administrator: true}, apply.CanonicalJobID)
		if err == nil && snap.State == jobs.StateBlocked {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil || snap.State != jobs.StateBlocked {
		t.Fatalf("the apply never reached its refusal after the read recovered: %v %+v", err, snap.State)
	}
	assertRefusedApplyPlanRestored(t, other, handle, apply.QueueJobID)
}
