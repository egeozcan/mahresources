package application_context

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/afero"

	"mahresources/archive"
	"mahresources/auth"
	"mahresources/download_queue"
	"mahresources/jobs"
	"mahresources/models"
	"mahresources/models/query_models"
)

// The tests in this file pin who an import executor acts as. Issue #192: a
// deferred apply, dispatched by another runtime, runs bound to its stored actor,
// so its rows are attributed to that actor and the #100 carrier gate judges that
// actor's role. Issue #172: an apply or parse admitted with a free Job slot but
// waiting on the queue's semaphore is checked again when it starts, as a
// dispatched one is.

// deferredImportApplyForTest parses archive as a fresh actor of role, holds the
// deployment's only Job slot, submits an apply the slot cannot take, frees the
// slot and has a second runtime dispatch the apply. It returns the context the
// apply ran in, the actor and the apply's final snapshot.
func deferredImportApplyForTest(t *testing.T, name string, role models.Role, tar []byte, decide func(*ImportPlan) *ImportDecisions) (*MahresourcesContext, *models.User, jobs.Snapshot) {
	t.Helper()
	first := newJobHarnessContext(t, false)
	first.Config.MaxJobConcurrency = 1
	key := sharedReplayKey(t)
	holdJobReplayKey(t, first, key)
	other, otherRuntime := newSecondProcessJobContext(t, first, key)

	actor, err := first.CreateUser(&UserInput{Username: name, Password: "correct-horse-battery", Role: role})
	if err != nil {
		t.Fatalf("create the actor: %v", err)
	}
	actorCtx := first.WithPrincipal(auth.FromUser(actor))

	handle := "imp-" + name
	staging := filepath.Join("_imports", "staging-"+handle)
	if err := first.GetDefaultFs().MkdirAll("_imports", 0755); err != nil {
		t.Fatal(err)
	}
	if err := afero.WriteFile(first.GetDefaultFs(), staging, tar, 0644); err != nil {
		t.Fatalf("stage the archive: %v", err)
	}
	parse := actorCtx.SubmitImportParse(handle, staging, "", "api")
	if parse.Err != nil {
		t.Fatalf("submit the parse: %v", parse.Err)
	}
	if parsed := waitForSnapshot(t, first, parse.CanonicalJobID, "the parse to finish", func(s jobs.Snapshot) bool {
		return s.State.Terminal()
	}); parsed.State != jobs.StateSucceeded {
		t.Fatalf("the parse ended %s (%+v)", parsed.State, parsed.Failure)
	}
	plan, err := actorCtx.LoadImportPlan(handle)
	if err != nil {
		t.Fatalf("load the plan: %v", err)
	}

	server, _, unblock := heldTransferServer(t)
	holder := first.SubmitRemoteDownloads(&query_models.ResourceFromRemoteCreator{URL: server.URL + "/holding.bin"}, nil, "", "api")
	if len(holder) != 1 || holder[0].Err != nil {
		t.Fatalf("the holding transfer: %+v", holder)
	}
	waitForSnapshot(t, first, holder[0].CanonicalJobID, "the holding transfer to start", func(s jobs.Snapshot) bool {
		return s.State == jobs.StateRunning
	})
	apply := actorCtx.SubmitImportApply(handle, decide(plan), "api")
	if apply.Err != nil {
		t.Fatalf("submit the apply: %v", apply.Err)
	}
	if _, found := first.queueEntryFor(apply.CanonicalJobID); found {
		t.Fatalf("setup: the apply started an executor while the only slot was taken")
	}

	unblock()
	waitForSnapshot(t, first, holder[0].CanonicalJobID, "the holding transfer to finish", func(s jobs.Snapshot) bool {
		return s.State.Terminal()
	})
	waitFor(t, "the other runtime to claim and dispatch the apply", func() bool {
		otherRuntime.tick(context.Background())
		snap, err := other.JobService().Get(other.jobDeps(), jobs.Access{Administrator: true}, apply.CanonicalJobID)
		return err == nil && (snap.State.Terminal() || snap.State == jobs.StateBlocked)
	})
	decided := waitForSnapshot(t, other, apply.CanonicalJobID, "the apply to end", func(s jobs.Snapshot) bool {
		return s.State.Terminal() || s.State == jobs.StateBlocked
	})
	return other, actor, decided
}

func emptyImportDecisions(*ImportPlan) *ImportDecisions {
	return &ImportDecisions{MappingActions: map[string]MappingAction{}, DanglingActions: map[string]DanglingAction{}}
}

func TestADeferredImportApplyIsAttributedToItsActor(t *testing.T) {
	scratch := newJobHarnessContext(t, false)
	tar, err := afero.ReadFile(scratch.GetDefaultFs(), writeImportArchiveForTest(t, scratch, "attribution-source"))
	if err != nil {
		t.Fatal(err)
	}
	ran, actor, decided := deferredImportApplyForTest(t, "deferred-attribution", models.RoleUser, tar, emptyImportDecisions)
	if decided.State != jobs.StateSucceeded {
		t.Fatalf("the deferred apply ended %s (%+v)", decided.State, decided.Failure)
	}
	var group models.Group
	if err := ran.db.Where("name = ?", "Imported").Take(&group).Error; err != nil {
		t.Fatalf("the apply created no group: %v", err)
	}
	if group.CreatedByUserId == nil || *group.CreatedByUserId != actor.ID {
		t.Fatalf("the imported group is attributed to %v, want the actor %d", group.CreatedByUserId, actor.ID)
	}
}

// exportCategoryCarrierForTest exports one group of a Category whose template
// payload only an admin may author. It carries no resource: this harness opens
// SQLite with deferred transactions, and the resource batch's read-then-write
// is refused when a claim heartbeat commits between the two.
func exportCategoryCarrierForTest(t *testing.T, name string) []byte {
	t.Helper()
	src := createFacadeContext(t, name)
	cat := &models.Category{Name: "GateCat", CustomHeader: "<h1>x</h1>", MetaSchema: `{"type":"object"}`}
	mustCreateFacade(t, src, cat)
	mustCreateFacade(t, src, &models.Group{Name: "gate-root", CategoryId: &cat.ID})
	var root models.Group
	src.db.Where("name = ?", "gate-root").Take(&root)
	var buf bytes.Buffer
	if err := src.StreamExport(context.Background(), &ExportRequest{
		RootGroupIDs: []uint{root.ID},
		Scope:        archive.ExportScope{Subtree: true},
		SchemaDefs:   archive.ExportSchemaDefs{CategoriesAndTypes: true},
	}, &buf, func(ProgressEvent) {}); err != nil {
		t.Fatalf("export: %v", err)
	}
	return buf.Bytes()
}

func TestADeferredImportApplyKeepsTheCarrierGate(t *testing.T) {
	tar := exportCategoryCarrierForTest(t, "deferred_carrier_gate_src")
	ran, _, decided := deferredImportApplyForTest(t, "deferred-carrier-gate", models.RoleUser, tar, facadeDecisions)
	if decided.State != jobs.StateSucceeded {
		t.Fatalf("the deferred apply ended %s (%+v)", decided.State, decided.Failure)
	}
	var cat models.Category
	if err := ran.db.Where("name = ?", "GateCat").Take(&cat).Error; err != nil {
		t.Fatalf("GateCat was not created: %v", err)
	}
	if cat.CustomHeader != "" || cat.MetaSchema != "" {
		t.Errorf("a user's deferred import kept GateCat's CustomHeader %q and MetaSchema %q", cat.CustomHeader, cat.MetaSchema)
	}
}

// holdQueueSemaphoreForTest fills every slot of the download queue's semaphore
// with generic work that holds no Job-plane claim, as plugin-scheduled
// downloads do, and returns the function that releases it.
func holdQueueSemaphoreForTest(t *testing.T, ctx *MahresourcesContext, slots int) func() {
	t.Helper()
	release := make(chan struct{})
	started := make(chan struct{}, slots)
	for i := 0; i < slots; i++ {
		if _, err := ctx.downloadManager.SubmitJobWithOptions(download_queue.JobOptions{Source: download_queue.JobSourcePlugin},
			func(context.Context, *download_queue.DownloadJob, download_queue.ProgressSink) error {
				started <- struct{}{}
				<-release
				return nil
			}); err != nil {
			t.Fatalf("hold a semaphore slot: %v", err)
		}
	}
	for i := 0; i < slots; i++ {
		<-started
	}
	var once bool
	unblock := func() {
		if !once {
			once = true
			close(release)
		}
	}
	t.Cleanup(unblock)
	return unblock
}

// queueSemaphoreSlots is the semaphore size a context with no
// -max-job-concurrency gets (download_queue.MaxConcurrentDownloads).
const queueSemaphoreSlots = 3

func TestAnOwnedImportApplyWaitingOnTheQueueIsRefusedWhenItsActorChanges(t *testing.T) {
	for _, tc := range []struct {
		name    string
		demote  bool
		refusal string
	}{
		{"confined", false, "scope-refused"},
		{"demoted_to_guest", true, "role-refused"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := newJobHarnessContext(t, false)
			actor, err := ctx.CreateUser(&UserInput{Username: "owned-apply-" + tc.name, Password: "correct-horse-battery", Role: models.RoleUser})
			if err != nil {
				t.Fatalf("create the actor: %v", err)
			}
			actorCtx := ctx.WithPrincipal(auth.FromUser(actor))
			handle := "imp-owned-apply-" + tc.name
			parse := actorCtx.SubmitImportParse(handle, writeImportArchiveForTest(t, ctx, handle), "", "api")
			if parse.Err != nil {
				t.Fatalf("submit the parse: %v", parse.Err)
			}
			waitForSnapshot(t, ctx, parse.CanonicalJobID, "the parse to finish", func(s jobs.Snapshot) bool { return s.State.Terminal() })

			unblock := holdQueueSemaphoreForTest(t, ctx, queueSemaphoreSlots)
			apply := actorCtx.SubmitImportApply(handle, emptyImportDecisions(nil), "api")
			if apply.Err != nil {
				t.Fatalf("submit the apply: %v", apply.Err)
			}
			if _, found := ctx.queueEntryFor(apply.CanonicalJobID); !found {
				t.Fatalf("setup: the apply was not admitted Owned")
			}

			scope := &models.Group{Name: "owned-apply-scope-" + tc.name}
			if err := ctx.db.Create(scope).Error; err != nil {
				t.Fatal(err)
			}
			update := &UserUpdate{ScopeGroupID: UserField[*uint]{Set: true, Value: &scope.ID}}
			if tc.demote {
				update.Role = UserField[models.Role]{Set: true, Value: models.RoleGuest}
			}
			if _, err := ctx.UpdateUser(actor.ID, update); err != nil {
				t.Fatalf("change the actor: %v", err)
			}
			// What the plan looks like the moment the Job is about to be blocked: a
			// client acting on Blocked must already find the plan at its review
			// path (#252), so the hand-back cannot follow the block.
			type planAtBlock struct{ review, consumed bool }
			atBlock := make(chan planAtBlock, 1)
			importRunBeforeBlockHook = func() {
				review, _ := afero.Exists(ctx.GetDefaultFs(), importPlanPathFor(handle))
				consumed, _ := afero.Exists(ctx.GetDefaultFs(), importConsumedPlanPathFor(handle, apply.QueueJobID))
				select {
				case atBlock <- planAtBlock{review, consumed}:
				default:
				}
			}
			t.Cleanup(func() { importRunBeforeBlockHook = nil })
			unblock()

			decided := waitForSnapshot(t, ctx, apply.CanonicalJobID, "the apply to be decided", func(s jobs.Snapshot) bool {
				return s.State.Terminal() || s.State == jobs.StateBlocked
			})
			if decided.State != jobs.StateBlocked {
				t.Fatalf("the apply ended %s, want blocked", decided.State)
			}
			select {
			case seen := <-atBlock:
				if !seen.review || seen.consumed {
					t.Fatalf("the apply was blocked before its plan was back at its review path (review %v, consumed %v)", seen.review, seen.consumed)
				}
			default:
				t.Fatalf("the refused run never reached its block")
			}
			if detail := blockedDetailForTest(t, ctx, apply.CanonicalJobID); !strings.Contains(detail, tc.refusal) {
				t.Fatalf("the blocked apply says %s, want %s", detail, tc.refusal)
			}
			var imported int64
			ctx.db.Model(&models.Group{}).Where("name = ?", "Imported").Count(&imported)
			if imported != 0 {
				t.Fatalf("a refused apply created %d groups", imported)
			}
			if exists, _ := afero.Exists(ctx.GetDefaultFs(), importPlanPathFor(handle)); !exists {
				t.Fatalf("a refused apply did not hand the plan it never read back to its review path")
			}
			if exists, _ := afero.Exists(ctx.GetDefaultFs(), importConsumedPlanPathFor(handle, apply.QueueJobID)); exists {
				t.Fatalf("a refused apply left the plan at its consumed path")
			}

			// Once the owner's authority is back, the same review can be applied.
			restore := &UserUpdate{ScopeGroupID: UserField[*uint]{Set: true, Value: nil}}
			if tc.demote {
				restore.Role = UserField[models.Role]{Set: true, Value: models.RoleUser}
			}
			if _, err := ctx.UpdateUser(actor.ID, restore); err != nil {
				t.Fatalf("restore the actor: %v", err)
			}
			again := actorCtx.SubmitImportApply(handle, emptyImportDecisions(nil), "api")
			if again.Err != nil {
				t.Fatalf("reapplying the same review after restoring the actor: %v", again.Err)
			}
			done := waitForSnapshot(t, ctx, again.CanonicalJobID, "the reapply to finish", func(s jobs.Snapshot) bool {
				return s.State.Terminal() || s.State == jobs.StateBlocked
			})
			if done.State != jobs.StateSucceeded {
				t.Fatalf("the reapply ended %s (%+v)", done.State, done.Failure)
			}
			ctx.db.Model(&models.Group{}).Where("name = ?", "Imported").Count(&imported)
			if imported == 0 {
				t.Fatalf("the reapply created no group")
			}
		})
	}
}

func TestAnOwnedImportParseWaitingOnTheQueueIsRefusedWhenItsActorIsConfined(t *testing.T) {
	ctx := newJobHarnessContext(t, false)
	actor, err := ctx.CreateUser(&UserInput{Username: "owned-parse-actor", Password: "correct-horse-battery", Role: models.RoleUser})
	if err != nil {
		t.Fatalf("create the actor: %v", err)
	}
	actorCtx := ctx.WithPrincipal(auth.FromUser(actor))

	unblock := holdQueueSemaphoreForTest(t, ctx, queueSemaphoreSlots)
	handle := "imp-owned-parse"
	parse := actorCtx.SubmitImportParse(handle, writeImportArchiveForTest(t, ctx, handle), "", "api")
	if parse.Err != nil {
		t.Fatalf("submit the parse: %v", parse.Err)
	}
	if _, found := ctx.queueEntryFor(parse.CanonicalJobID); !found {
		t.Fatalf("setup: the parse was not admitted Owned")
	}
	scope := &models.Group{Name: "owned-parse-scope"}
	if err := ctx.db.Create(scope).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := ctx.UpdateUser(actor.ID, &UserUpdate{ScopeGroupID: UserField[*uint]{Set: true, Value: &scope.ID}}); err != nil {
		t.Fatalf("confine the actor: %v", err)
	}
	unblock()

	decided := waitForSnapshot(t, ctx, parse.CanonicalJobID, "the parse to be decided", func(s jobs.Snapshot) bool {
		return s.State.Terminal() || s.State == jobs.StateBlocked
	})
	if decided.State != jobs.StateBlocked {
		t.Fatalf("the parse ended %s, want blocked", decided.State)
	}
	if detail := blockedDetailForTest(t, ctx, parse.CanonicalJobID); !strings.Contains(detail, "scope-refused") {
		t.Fatalf("the blocked parse says %s, want scope-refused", detail)
	}
	if exists, _ := afero.Exists(ctx.GetDefaultFs(), importPlanPathFor(handle)); exists {
		t.Fatalf("a refused parse wrote its plan")
	}
}

// An account deleted while an Owned apply waits is refused like any other change
// of authority, and the untouched review is handed back.
func TestAnOwnedImportApplyWaitingOnTheQueueRestoresItsPlanWhenItsActorIsDeleted(t *testing.T) {
	ctx := newJobHarnessContext(t, false)
	actor, err := ctx.CreateUser(&UserInput{Username: "owned-apply-deleted", Password: "correct-horse-battery", Role: models.RoleUser})
	if err != nil {
		t.Fatal(err)
	}
	actorCtx := ctx.WithPrincipal(auth.FromUser(actor))
	handle := "imp-owned-apply-deleted"
	parse := actorCtx.SubmitImportParse(handle, writeImportArchiveForTest(t, ctx, handle), "", "api")
	if parse.Err != nil {
		t.Fatal(parse.Err)
	}
	waitForSnapshot(t, ctx, parse.CanonicalJobID, "the parse to finish", func(s jobs.Snapshot) bool { return s.State.Terminal() })

	unblock := holdQueueSemaphoreForTest(t, ctx, queueSemaphoreSlots)
	apply := actorCtx.SubmitImportApply(handle, emptyImportDecisions(nil), "api")
	if apply.Err != nil {
		t.Fatal(apply.Err)
	}
	if _, found := ctx.queueEntryFor(apply.CanonicalJobID); !found {
		t.Fatalf("setup: the apply was not admitted Owned")
	}
	if err := ctx.DeleteUser(actor.ID); err != nil {
		t.Fatalf("delete the actor: %v", err)
	}
	unblock()

	decided := waitForSnapshot(t, ctx, apply.CanonicalJobID, "the apply to be decided", func(s jobs.Snapshot) bool {
		return s.State.Terminal() || s.State == jobs.StateBlocked
	})
	if decided.State != jobs.StateFailed {
		// A deleted actor's account read fails, and a failed read fails the run
		// (importRunBinding) rather than running it as the submission's principal.
		t.Fatalf("an apply whose actor was deleted ended %q, want %q", decided.State, jobs.StateFailed)
	}
	var imported int64
	ctx.db.Model(&models.Group{}).Where("name = ?", "Imported").Count(&imported)
	if imported != 0 {
		t.Fatalf("the apply of a deleted actor created %d groups", imported)
	}
	if exists, _ := afero.Exists(ctx.GetDefaultFs(), importPlanPathFor(handle)); !exists {
		t.Fatalf("the plan was not handed back to its review path")
	}
}

// An auth-off submission is ownerless: its principal is a super-user that only
// carries the root attribution account's ID. That account changing while the
// Owned apply waits must not refuse the apply.
func TestAnOwnerlessImportApplyIgnoresItsRootAttributionAccount(t *testing.T) {
	ctx := newJobHarnessContext(t, false)
	rootA, err := ctx.CreateUser(&UserInput{Username: "ownerless-root-a", Password: "correct-horse-battery", Role: models.RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ctx.CreateUser(&UserInput{Username: "ownerless-root-b", Password: "correct-horse-battery", Role: models.RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	hostCtx := ctx.WithPrincipal(&auth.Principal{UserID: rootA.ID, Username: rootA.Username, Role: models.RoleAdmin, SuperUser: true})
	handle := "imp-ownerless-apply"
	parse := hostCtx.SubmitImportParse(handle, writeImportArchiveForTest(t, ctx, handle), "", "api")
	if parse.Err != nil {
		t.Fatal(parse.Err)
	}
	waitForSnapshot(t, ctx, parse.CanonicalJobID, "the parse to finish", func(s jobs.Snapshot) bool { return s.State.Terminal() })

	unblock := holdQueueSemaphoreForTest(t, ctx, queueSemaphoreSlots)
	apply := hostCtx.SubmitImportApply(handle, emptyImportDecisions(nil), "api")
	if apply.Err != nil {
		t.Fatal(apply.Err)
	}
	if _, found := ctx.queueEntryFor(apply.CanonicalJobID); !found {
		t.Fatalf("setup: the apply was not admitted Owned")
	}
	if err := ctx.DeleteUser(rootA.ID); err != nil {
		t.Fatalf("delete the attribution account: %v", err)
	}
	unblock()

	decided := waitForSnapshot(t, ctx, apply.CanonicalJobID, "the apply to be decided", func(s jobs.Snapshot) bool {
		return s.State.Terminal() || s.State == jobs.StateBlocked
	})
	if decided.State != jobs.StateSucceeded {
		t.Fatalf("the ownerless apply ended %s (%+v)", decided.State, decided.Failure)
	}
}

// The refusal tests prove a changed account is refused; this one proves the apply
// that runs does so under the authority it reads when it starts.
func TestAnOwnedImportApplyRunsAsTheActorsDemotedRole(t *testing.T) {
	tar := exportCategoryCarrierForTest(t, "owned_demoted_carrier_src")
	ctx := newJobHarnessContext(t, false)
	actor, err := ctx.CreateUser(&UserInput{Username: "owned-demoted-admin", Password: "correct-horse-battery", Role: models.RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ctx.CreateUser(&UserInput{Username: "owned-demoted-other-admin", Password: "correct-horse-battery", Role: models.RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	actorCtx := ctx.WithPrincipal(auth.FromUser(actor))
	handle := "imp-owned-demoted"
	staging := filepath.Join("_imports", "staging-"+handle)
	if err := ctx.GetDefaultFs().MkdirAll("_imports", 0755); err != nil {
		t.Fatal(err)
	}
	if err := afero.WriteFile(ctx.GetDefaultFs(), staging, tar, 0644); err != nil {
		t.Fatal(err)
	}
	parse := actorCtx.SubmitImportParse(handle, staging, "", "api")
	if parse.Err != nil {
		t.Fatal(parse.Err)
	}
	if parsed := waitForSnapshot(t, ctx, parse.CanonicalJobID, "the parse to finish", func(s jobs.Snapshot) bool {
		return s.State.Terminal()
	}); parsed.State != jobs.StateSucceeded {
		t.Fatalf("the parse ended %s (%+v)", parsed.State, parsed.Failure)
	}
	plan, err := ctx.LoadImportPlan(handle)
	if err != nil {
		t.Fatalf("load the plan: %v", err)
	}

	unblock := holdQueueSemaphoreForTest(t, ctx, queueSemaphoreSlots)
	apply := actorCtx.SubmitImportApply(handle, facadeDecisions(plan), "api")
	if apply.Err != nil {
		t.Fatal(apply.Err)
	}
	if _, found := ctx.queueEntryFor(apply.CanonicalJobID); !found {
		t.Fatalf("setup: the apply was not admitted Owned")
	}
	if _, err := ctx.UpdateUser(actor.ID, &UserUpdate{Role: UserField[models.Role]{Set: true, Value: models.RoleUser}}); err != nil {
		t.Fatalf("demote the actor: %v", err)
	}
	unblock()

	decided := waitForSnapshot(t, ctx, apply.CanonicalJobID, "the apply to be decided", func(s jobs.Snapshot) bool {
		return s.State.Terminal() || s.State == jobs.StateBlocked
	})
	if decided.State != jobs.StateSucceeded {
		t.Fatalf("the apply ended %s (%+v)", decided.State, decided.Failure)
	}
	var cat models.Category
	if err := ctx.db.Where("name = ?", "GateCat").Take(&cat).Error; err != nil {
		t.Fatalf("GateCat was not created: %v", err)
	}
	if cat.CustomHeader != "" || cat.MetaSchema != "" {
		t.Errorf("an apply of a demoted admin kept GateCat's CustomHeader %q and MetaSchema %q", cat.CustomHeader, cat.MetaSchema)
	}
}
