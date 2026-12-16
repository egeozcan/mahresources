package application_context

import (
	"testing"

	"mahresources/auth"
	"mahresources/models"
)

// The "new since computed" notice counts with the visibility a Recompute
// would cluster with: the Reduction owner's, not the reviewing administrator's
// (#133). No notice when the owner can no longer run one; the reviewer's own
// store for an ownerless Reduction or the owner reviewing it.
func TestReductionArrivalsCountWithTheOwnersVisibility(t *testing.T) {
	ctx := newJobHarnessContext(t, false)
	owner, mine, _ := scopedReviewerForTest(t, ctx, "arrival-owner")
	admin := ctx.WithPrincipal(&auth.Principal{Role: models.RoleAdmin})
	reviewer := admin.reductionStore()

	r := &models.ResourceReduction{Name: "arrivals", CreatedByUserId: &owner.ID}
	got, err := admin.arrivalStore(r, reviewer)
	if err != nil {
		t.Fatalf("arrivalStore: %v", err)
	}
	if got == nil || got.scope.mode != scopeSubtree || got.scope.root != mine {
		t.Fatalf("admin reviewing a confined owner's Reduction counts with %+v, want the owner's subtree %d", got, mine)
	}

	if got, _ := admin.arrivalStore(&models.ResourceReduction{Name: "ownerless"}, reviewer); got != reviewer {
		t.Fatal("an ownerless Reduction should count with the reviewer's own visibility")
	}
	self := ctx.WithPrincipal(auth.FromUser(owner))
	selfStore := self.reductionStore()
	if got, _ := self.arrivalStore(r, selfStore); got != selfStore {
		t.Fatal("the owner reviewing their own Reduction should count with their own store")
	}

	if err := ctx.db.Model(&models.User{}).Where("id = ?", owner.ID).Update("disabled", true).Error; err != nil {
		t.Fatalf("disable the owner: %v", err)
	}
	if got, err := admin.arrivalStore(r, reviewer); err != nil || got != nil {
		t.Fatalf("a disabled owner's Reduction = %+v, %v; want no notice", got, err)
	}
}
