package api_tests

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"mahresources/application_context"
	"mahresources/models"
	"mahresources/models/query_models"
)

// scopedTo builds a context bound to a user confined to one Group's subtree.
//
// Subtree confinement is not automatic for a new table — scopeColumn maps only
// groups, resources and notes — so a Reduction's own row is guarded by the owner
// predicate and everything it *reaches* is guarded by the db handle's scope. Both
// halves need proving, and only the second one is what stops a confined reviewer
// destroying somebody else's files.
//
// The user is a stored account: an apply merges, and a merge re-reads the
// account it was bound from (see rescopeTx).
func scopedTo(t *testing.T, tc *TestContext, groupID uint) *application_context.MahresourcesContext {
	t.Helper()
	scope := groupID
	return accountCtx(t, tc, models.RoleUser, &scope)
}

// A scope-limited reviewer sees and acts on only the Resources inside their
// subtree. A Resource outside it never enters the Extent, never becomes a Cluster
// member, and therefore can never be destroyed by their Reduction.
func TestAScopedReviewersReductionStopsAtTheirSubtree(t *testing.T) {
	tc := SetupTestEnv(t)
	owner, restricted := asAdmin()

	mine, err := tc.AppCtx.CreateGroup(&query_models.GroupCreator{Name: "Mine"})
	require.NoError(t, err)
	theirs, err := tc.AppCtx.CreateGroup(&query_models.GroupCreator{Name: "Theirs"})
	require.NoError(t, err)

	// Three Resources with one content hash: two inside the subtree, one outside.
	inside := addWithHash(t, tc, "inside.txt", "inside body", "shared-hash")
	insideToo := addWithHash(t, tc, "inside-too.txt", "inside too body", "shared-hash")
	outside := addWithHash(t, tc, "outside.txt", "outside body", "shared-hash")
	require.NoError(t, tc.DB.Model(&models.Resource{}).Where("id IN ?", []uint{inside.ID, insideToo.ID}).
		Update("owner_id", mine.ID).Error)
	require.NoError(t, tc.DB.Model(&models.Resource{}).Where("id = ?", outside.ID).
		Update("owner_id", theirs.ID).Error)
	// The one outside the subtree is the biggest, so an unscoped Reduction would
	// make it the Winner and this one would too if scope were not applied.
	setDimensions(t, tc, outside.ID, 900, 900)
	setDimensions(t, tc, inside.ID, 400, 400)
	setDimensions(t, tc, insideToo.ID, 100, 100)

	scoped := scopedTo(t, tc, mine.ID)

	// The reviewer names all three ids explicitly — a stored id is not a
	// permission, and the Extent has to drop the one they may not see.
	red, err := scoped.CreateOrExtendResourceReduction(&query_models.ResourceReductionCreator{
		Name:        "Confined",
		ResourceIds: []uint{inside.ID, insideToo.ID, outside.ID},
	}, owner, restricted)
	require.NoError(t, err)

	fresh, err := scoped.GetResourceReduction(red.ID, owner, restricted)
	require.NoError(t, err)
	_, err = scoped.RequestReductionCompute(red.ID, fresh.Version, owner, restricted, nil)
	require.NoError(t, err)
	plan := awaitReduction(t, tc, red.ID)

	require.Len(t, plan.Clusters, 1)
	cluster := plan.Clusters[0]
	assert.ElementsMatch(t, []uint{inside.ID, insideToo.ID}, memberIDs(cluster),
		"the Resource outside the subtree is not a member, whoever named its id")
	assert.Equal(t, inside.ID, cluster.WinnerID)
	assert.Equal(t, 2, plan.Coverage.ExtentSize, "and it never entered the Extent")

	// And applying destroys only what is inside.
	current, err := scoped.GetResourceReduction(red.ID, owner, restricted)
	require.NoError(t, err)
	result, err := scoped.ApplyResourceReduction(&query_models.ReductionApply{
		ID: red.ID, Version: current.Version,
	}, owner, restricted)
	require.NoError(t, err)

	require.Len(t, result.Applied, 1)
	assert.Equal(t, []uint{insideToo.ID}, result.Applied[0].LoserIDs)
	assert.True(t, resourceExists(t, tc, outside.ID), "nothing outside the subtree was destroyed")
	assert.True(t, resourceExists(t, tc, inside.ID))
	assert.False(t, resourceExists(t, tc, insideToo.ID))
}

// A Reduction computed while the reviewer could see a Resource must not still let
// them destroy it once they cannot. The re-check is against the *current*
// principal, at apply as well as at render.
func TestAClusterIsRefusedWhenTheReviewersScopeHasShrunk(t *testing.T) {
	tc := SetupTestEnv(t)
	owner, restricted := asAdmin()

	wide, err := tc.AppCtx.CreateGroup(&query_models.GroupCreator{Name: "Wide"})
	require.NoError(t, err)
	narrow, err := tc.AppCtx.CreateGroup(&query_models.GroupCreator{Name: "Narrow", OwnerId: wide.ID})
	require.NoError(t, err)

	winner := addWithHash(t, tc, "winner.txt", "winner body", "shared-hash")
	loser := addWithHash(t, tc, "loser.txt", "loser body", "shared-hash")
	setDimensions(t, tc, winner.ID, 400, 400)
	require.NoError(t, tc.DB.Model(&models.Resource{}).Where("id = ?", winner.ID).Update("owner_id", narrow.ID).Error)
	require.NoError(t, tc.DB.Model(&models.Resource{}).Where("id = ?", loser.ID).Update("owner_id", wide.ID).Error)

	// Computed while the reviewer could see the whole tree.
	wideCtx := scopedTo(t, tc, wide.ID)
	red, err := wideCtx.CreateOrExtendResourceReduction(&query_models.ResourceReductionCreator{
		Name:        "Shrinking",
		ResourceIds: []uint{winner.ID, loser.ID},
	}, owner, restricted)
	require.NoError(t, err)
	fresh, err := wideCtx.GetResourceReduction(red.ID, owner, restricted)
	require.NoError(t, err)
	_, err = wideCtx.RequestReductionCompute(red.ID, fresh.Version, owner, restricted, nil)
	require.NoError(t, err)
	plan := awaitReduction(t, tc, red.ID)
	require.Len(t, plan.Clusters, 1)
	require.Len(t, plan.Clusters[0].LoserIDs(), 1)

	// Their access is narrowed. The Loser is now outside what they may see.
	narrowCtx := scopedTo(t, tc, narrow.ID)

	review, err := narrowCtx.GetReductionReview(red.ID, owner, restricted, 1, nil)
	require.NoError(t, err)
	assert.Empty(t, review.Clusters, "a Cluster with a member outside what they may see is not on the page at all")
	assert.Zero(t, review.ClusterCount)

	current, err := narrowCtx.GetResourceReduction(red.ID, owner, restricted)
	require.NoError(t, err)
	result, err := narrowCtx.ApplyResourceReduction(&query_models.ReductionApply{
		ID: red.ID, Version: current.Version,
	}, owner, restricted)
	require.NoError(t, err)

	assert.Empty(t, result.Applied)
	assert.Empty(t, result.Stale, "a Cluster they can no longer see is left untouched and unreported")
	assert.True(t, resourceExists(t, tc, loser.ID),
		"a Resource they may no longer see is not destroyed by a Cluster computed when they could")
}

// A Cluster reaching outside the reviewer's access is invisible in every place a
// count or an identifier could carry it: the render, the checked totals that the
// apply confirmation names, and the apply result itself.
//
// The Cluster id is a SHA-1 of the tier and the member ids, and ids here are small
// integers, so publishing it beside one visible member recovers the hidden one.
func TestAWithheldClusterIsNeitherCountedNorNamed(t *testing.T) {
	tc := SetupTestEnv(t)
	owner, restricted := asAdmin()

	wide, err := tc.AppCtx.CreateGroup(&query_models.GroupCreator{Name: "Wide"})
	require.NoError(t, err)
	narrow, err := tc.AppCtx.CreateGroup(&query_models.GroupCreator{Name: "Narrow", OwnerId: wide.ID})
	require.NoError(t, err)

	winner := addWithHash(t, tc, "winner.txt", "winner body", "shared-hash")
	loser := addWithHash(t, tc, "loser.txt", "loser body", "shared-hash")
	setDimensions(t, tc, winner.ID, 400, 400)
	require.NoError(t, tc.DB.Model(&models.Resource{}).Where("id = ?", winner.ID).Update("owner_id", narrow.ID).Error)
	require.NoError(t, tc.DB.Model(&models.Resource{}).Where("id = ?", loser.ID).Update("owner_id", wide.ID).Error)

	wideCtx := scopedTo(t, tc, wide.ID)
	red, err := wideCtx.CreateOrExtendResourceReduction(&query_models.ResourceReductionCreator{
		Name:        "Hidden counts",
		ResourceIds: []uint{winner.ID, loser.ID},
	}, owner, restricted)
	require.NoError(t, err)
	fresh, err := wideCtx.GetResourceReduction(red.ID, owner, restricted)
	require.NoError(t, err)
	_, err = wideCtx.RequestReductionCompute(red.ID, fresh.Version, owner, restricted, nil)
	require.NoError(t, err)
	plan := awaitReduction(t, tc, red.ID)
	require.Len(t, plan.Clusters, 1)
	require.True(t, plan.Clusters[0].Checked, "an Identical Cluster arrives checked")

	narrowCtx := scopedTo(t, tc, narrow.ID)

	review, err := narrowCtx.GetReductionReview(red.ID, owner, restricted, 1, nil)
	require.NoError(t, err)
	assert.Equal(t, 0, review.CheckedCount,
		"a Cluster they cannot see is not in the total the apply confirmation names")
	assert.Equal(t, 0, review.CheckedLoserCount)

	current, err := narrowCtx.GetResourceReduction(red.ID, owner, restricted)
	require.NoError(t, err)
	result, err := narrowCtx.ApplyResourceReduction(&query_models.ReductionApply{
		ID: red.ID, Version: current.Version,
	}, owner, restricted)
	require.NoError(t, err)

	assert.Empty(t, result.Stale, "the id is derived from the member ids, so the result names nothing")
	assert.Empty(t, result.Applied)
	assert.True(t, resourceExists(t, tc, loser.ID))
	untouched := planOf(t, tc, red.ID).Clusters[0]
	assert.Equal(t, models.ReductionClusterOpen, untouched.State, "and writes nothing to it")
	assert.True(t, untouched.Checked)

	// The admin, who may see both, gets the whole picture.
	adminReview, err := tc.AppCtx.GetReductionReview(red.ID, owner, restricted, 1, nil)
	require.NoError(t, err)
	assert.Equal(t, 0, adminReview.Clusters[0].Withheld)
}

// The withheld rule holds on the JSON surface too.
//
// Every server-rendered page also answers `.json` by serialising its whole
// template context, so a placeholder in the HTML would leave the Cluster's id,
// tier, Winner, member ids and reviewed hashes one URL suffix away.
func TestAWithheldClusterIsRedactedOnTheJSONSurfaceToo(t *testing.T) {
	tc := SetupTestEnv(t)
	owner, restricted := asAdmin()

	wide, err := tc.AppCtx.CreateGroup(&query_models.GroupCreator{Name: "Wide"})
	require.NoError(t, err)
	narrow, err := tc.AppCtx.CreateGroup(&query_models.GroupCreator{Name: "Narrow", OwnerId: wide.ID})
	require.NoError(t, err)

	winner := addWithHash(t, tc, "winner.txt", "winner body", "hidden-content-hash")
	loser := addWithHash(t, tc, "loser.txt", "loser body", "hidden-content-hash")
	setDimensions(t, tc, winner.ID, 400, 400)
	require.NoError(t, tc.DB.Model(&models.Resource{}).Where("id = ?", winner.ID).Update("owner_id", narrow.ID).Error)
	require.NoError(t, tc.DB.Model(&models.Resource{}).Where("id = ?", loser.ID).Update("owner_id", wide.ID).Error)

	wideCtx := scopedTo(t, tc, wide.ID)
	red, err := wideCtx.CreateOrExtendResourceReduction(&query_models.ResourceReductionCreator{
		Name:        "JSON leak",
		ResourceIds: []uint{winner.ID, loser.ID},
	}, owner, restricted)
	require.NoError(t, err)
	fresh, err := wideCtx.GetResourceReduction(red.ID, owner, restricted)
	require.NoError(t, err)
	_, err = wideCtx.RequestReductionCompute(red.ID, fresh.Version, owner, restricted, nil)
	require.NoError(t, err)
	plan := awaitReduction(t, tc, red.ID)
	require.Len(t, plan.Clusters, 1)
	hiddenClusterID := plan.Clusters[0].ID

	narrowCtx := scopedTo(t, tc, narrow.ID)
	review, err := narrowCtx.GetReductionReview(red.ID, owner, restricted, 1, nil)
	require.NoError(t, err)
	assert.Empty(t, review.Clusters, "no stub either")

	// Whatever serialises this view — the HTML, or the .json twin of the same page
	// — finds nothing in it.
	body, err := json.Marshal(review.Clusters)
	require.NoError(t, err)
	rendered := string(body)
	assert.NotContains(t, rendered, hiddenClusterID, "not the derived Cluster id")
	assert.NotContains(t, rendered, "hidden-content-hash", "not the reviewed content hash")
	assert.NotContains(t, rendered, fmt.Sprintf(`"resourceId":%d`, loser.ID), "not the member ids")
	assert.NotContains(t, rendered, "identical", "not even the tier")
}

// The Extent counts the page shows are counted as the current principal sees
// them. The stored Extent is not filtered, so its raw lengths would state exactly
// how many Resources and Groups a reviewer whose subtree shrank may no longer
// open — on the page and on its .json twin alike.
func TestTheExtentCountsShrinkWithTheReviewersAccess(t *testing.T) {
	tc := SetupTestEnv(t)
	owner, restricted := asAdmin()

	wide, err := tc.AppCtx.CreateGroup(&query_models.GroupCreator{Name: "Wide"})
	require.NoError(t, err)
	narrow, err := tc.AppCtx.CreateGroup(&query_models.GroupCreator{Name: "Narrow", OwnerId: wide.ID})
	require.NoError(t, err)
	elsewhere, err := tc.AppCtx.CreateGroup(&query_models.GroupCreator{Name: "Elsewhere"})
	require.NoError(t, err)

	visible := addResourceWithBody(t, tc, "visible.txt", "visible")
	hidden := addResourceWithBody(t, tc, "hidden.txt", "hidden")
	require.NoError(t, tc.DB.Model(&models.Resource{}).Where("id = ?", visible.ID).Update("owner_id", narrow.ID).Error)
	require.NoError(t, tc.DB.Model(&models.Resource{}).Where("id = ?", hidden.ID).Update("owner_id", elsewhere.ID).Error)

	// A confined creator may not name a Group outside their subtree (refused whole),
	// so the selection that outgrows a reviewer's access is one an administrator
	// made, or one made before the reviewer's subtree shrank.
	wideCtx := scopedTo(t, tc, wide.ID)
	_, err = wideCtx.CreateOrExtendResourceReduction(&query_models.ResourceReductionCreator{
		Name: "Refused", GroupIds: []uint{wide.ID, elsewhere.ID},
	}, owner, restricted)
	require.ErrorIs(t, err, application_context.ErrReductionGroupNotVisible)

	red, err := tc.AppCtx.CreateOrExtendResourceReduction(&query_models.ResourceReductionCreator{
		Name:        "Shrinking extent",
		ResourceIds: []uint{visible.ID, hidden.ID},
		GroupIds:    []uint{wide.ID, elsewhere.ID},
	}, owner, restricted)
	require.NoError(t, err)

	admin, err := tc.AppCtx.GetReductionReview(red.ID, owner, restricted, 1, nil)
	require.NoError(t, err)
	assert.Equal(t, 2, admin.SelectedResources, "an administrator sees the whole selection")
	assert.Equal(t, 2, admin.SelectedGroups)

	confined, err := scopedTo(t, tc, narrow.ID).GetReductionReview(red.ID, owner, restricted, 1, nil)
	require.NoError(t, err)
	assert.Equal(t, 1, confined.SelectedResources,
		"and a confined reviewer sees only what is theirs, not a count of what is not")
	assert.Equal(t, 0, confined.SelectedGroups)
}

// Coverage answers a question about the *whole* Extent — how much of it could be
// examined — so it is answered only for a principal who can see the whole Extent.
//
// Comparing selection counts was not enough: narrowing a subtree can hide a
// Resource reached through a Group that is still visible, leaving every count
// unchanged while the figures describe more than the reviewer can now reach.
func TestCoverageIsWithheldFromEverySubtreeConfinedReviewer(t *testing.T) {
	tc := SetupTestEnv(t)
	owner, restricted := asAdmin()

	wide, err := tc.AppCtx.CreateGroup(&query_models.GroupCreator{Name: "Wide"})
	require.NoError(t, err)
	narrow, err := tc.AppCtx.CreateGroup(&query_models.GroupCreator{Name: "Narrow", OwnerId: wide.ID})
	require.NoError(t, err)

	visible := addResourceWithBody(t, tc, "visible.txt", "visible")
	hidden := addResourceWithBody(t, tc, "hidden.txt", "hidden")
	require.NoError(t, tc.DB.Model(&models.Resource{}).Where("id = ?", visible.ID).Update("owner_id", narrow.ID).Error)
	require.NoError(t, tc.DB.Model(&models.Resource{}).Where("id = ?", hidden.ID).Update("owner_id", wide.ID).Error)

	wideCtx := scopedTo(t, tc, wide.ID)
	red, err := wideCtx.CreateOrExtendResourceReduction(&query_models.ResourceReductionCreator{
		Name:        "Shrinking coverage",
		ResourceIds: []uint{visible.ID, hidden.ID},
	}, owner, restricted)
	require.NoError(t, err)
	fresh, err := wideCtx.GetResourceReduction(red.ID, owner, restricted)
	require.NoError(t, err)
	_, err = wideCtx.RequestReductionCompute(red.ID, fresh.Version, owner, restricted, nil)
	require.NoError(t, err)
	awaitReduction(t, tc, red.ID)

	adminReview, err := tc.AppCtx.GetReductionReview(red.ID, owner, restricted, 1, nil)
	require.NoError(t, err)
	assert.True(t, adminReview.CoverageTrusted, "an unconfined principal sees the whole Extent, so it sees the figures")
	assert.Equal(t, 2, adminReview.Coverage.ExtentSize)

	wideReview, err := wideCtx.GetReductionReview(red.ID, owner, restricted, 1, nil)
	require.NoError(t, err)
	assert.False(t, wideReview.CoverageTrusted,
		"even the reviewer who computed it is confined, so the figures are not theirs to read")

	narrowReview, err := scopedTo(t, tc, narrow.ID).GetReductionReview(red.ID, owner, restricted, 1, nil)
	require.NoError(t, err)
	assert.False(t, narrowReview.CoverageTrusted)

	// Redacted in the value, not only in the page. Every server-rendered page also
	// answers `.json` by serialising its whole template context, and this review is
	// what goes into it — so a figure hidden by a template condition would still be
	// one URL suffix away.
	assert.Zero(t, narrowReview.Coverage.ExtentSize)
	assert.Zero(t, narrowReview.Coverage.ContentHashed)
	assert.Zero(t, narrowReview.Coverage.PerceptualEligible)
	assert.Zero(t, narrowReview.ExtentSize)

	body, err := json.Marshal(narrowReview)
	require.NoError(t, err)
	assert.NotContains(t, string(body), `"extentSize":2`)
	assert.NotContains(t, string(body), `"contentHashed":2`)
}

// The review filter must not become an oracle for the fields the redaction
// strips. A withheld Cluster's tier is a statement about Resources the reviewer
// may not see, so filtering by tier must not reveal it: the stub disappears from
// every filtered result, and only fully visible Clusters answer a filter.
func TestReductionReviewFilterCannotProbeWithheldClusters(t *testing.T) {
	tc := SetupTestEnv(t)
	owner, restricted := asAdmin()

	mine, err := tc.AppCtx.CreateGroup(&query_models.GroupCreator{Name: "Mine"})
	require.NoError(t, err)
	theirs, err := tc.AppCtx.CreateGroup(&query_models.GroupCreator{Name: "Theirs"})
	require.NoError(t, err)

	// A visible Identical Cluster inside the subtree…
	a := addWithHash(t, tc, "a.txt", "a body", "visible-hash")
	b := addWithHash(t, tc, "b.txt", "b body", "visible-hash")
	// …and a Near-Identical Cluster outside it. Its tier is the secret the
	// filter must not give away.
	best := addImage(t, tc, "best.jpg", 800, 800)
	worse := addImage(t, tc, "worse.jpg", 400, 400)
	pairThem(t, tc, best, worse, 4)
	require.NoError(t, tc.DB.Model(&models.Resource{}).Where("id IN ?", []uint{a.ID, b.ID}).Update("owner_id", mine.ID).Error)
	require.NoError(t, tc.DB.Model(&models.Resource{}).Where("id IN ?", []uint{best.ID, worse.ID}).Update("owner_id", theirs.ID).Error)

	red := createReduction(t, tc, "Oracle", []uint{a.ID, b.ID, best.ID, worse.ID})
	plan := computeReduction(t, tc, red.ID)
	require.Len(t, plan.Clusters, 2)

	scoped := scopedTo(t, tc, mine.ID)

	// Unfiltered: the visible Cluster, and nothing for the other, not even a stub.
	unfiltered, err := scoped.GetReductionReview(red.ID, owner, restricted, 1, nil)
	require.NoError(t, err)
	require.Len(t, unfiltered.Clusters, 1)
	assert.Zero(t, unfiltered.Clusters[0].Withheld)
	assert.Equal(t, 1, unfiltered.ClusterCount)

	// Tier=identical: the visible one matches and the stub is absent.
	byTier, err := scoped.GetReductionReview(red.ID, owner, restricted, 1, &query_models.ResourceReductionReviewQuery{
		Tier: []string{models.ReductionTierIdentical},
	})
	require.NoError(t, err)
	require.Len(t, byTier.Clusters, 1)
	assert.Zero(t, byTier.Clusters[0].Withheld)
	assert.Equal(t, models.ReductionTierIdentical, byTier.Clusters[0].Tier)

	// Tier=near: the hidden Cluster's real tier must not surface it — the stub
	// is in no filtered result, and the count stays zero.
	byNear, err := scoped.GetReductionReview(red.ID, owner, restricted, 1, &query_models.ResourceReductionReviewQuery{
		Tier: []string{models.ReductionTierNear},
	})
	require.NoError(t, err)
	assert.Empty(t, byNear.Clusters, "the hidden near Cluster is not in the result, so its tier stays unknown")
	assert.Zero(t, byNear.ClusterCount)

	// The serialised review — what both the HTML and the .json response embed —
	// carries no trace of the hidden Cluster under the filter: its id is a hash
	// of the tier and member ids, so its absence is the whole disclosure test.
	body, err := json.Marshal(byNear)
	require.NoError(t, err)
	var hiddenID string
	for _, cluster := range plan.Clusters {
		if cluster.Tier == models.ReductionTierNear {
			hiddenID = cluster.ID
		}
	}
	require.NotEmpty(t, hiddenID)
	assert.NotContains(t, string(body), hiddenID,
		"the hidden Cluster's identity is not in the filtered result")
	assert.NotContains(t, string(body), `"Withheld":1`,
		"and neither is the stub that would state it exists")
	assert.NotContains(t, string(body), `"tier":"near"`,
		"its tier is redacted from every serialisation")
}

// A clustering run is scoped to the Reduction's owner, not to whoever presses
// Recompute. An administrator's handle is unscoped, so a run that took the
// administrator's scope found a duplicate outside a confined owner's subtree and
// stored a Cluster the owner's review could only show as a "Cluster unavailable"
// stub and count: one bit, that this content exists somewhere they may not look.
func TestAnAdministratorsRecomputeOfAConfinedOwnersReductionAddsNothingTheOwnerCannotSee(t *testing.T) {
	assertAdminRecomputeStaysInTheOwnersSubtree(t, SetupTestEnv(t))
}

func assertAdminRecomputeStaysInTheOwnersSubtree(t *testing.T, tc *TestContext) {
	t.Helper()
	owner, restricted := asAdmin()

	mine, err := tc.AppCtx.CreateGroup(&query_models.GroupCreator{Name: "Mine"})
	require.NoError(t, err)
	theirs, err := tc.AppCtx.CreateGroup(&query_models.GroupCreator{Name: "Theirs"})
	require.NoError(t, err)

	// O is older and in the group the owner cannot see; X is theirs. Same hash, so
	// an unscoped run clusters them and O wins on age.
	older := addWithHash(t, tc, "older.txt", "older body", "shared-hash")
	x := addWithHash(t, tc, "x.txt", "x body", "shared-hash")
	require.NoError(t, tc.DB.Model(&models.Resource{}).Where("id = ?", older.ID).Update("owner_id", theirs.ID).Error)
	require.NoError(t, tc.DB.Model(&models.Resource{}).Where("id = ?", x.ID).Update("owner_id", mine.ID).Error)

	scoped := scopedTo(t, tc, mine.ID)
	// Reductions are read under the creator's own owner predicate.
	creator := scoped.Principal().UserID
	ownerFilter := &creator

	red, err := scoped.CreateOrExtendResourceReduction(&query_models.ResourceReductionCreator{
		Name:        "Confined owner",
		ResourceIds: []uint{x.ID},
	}, ownerFilter, true)
	require.NoError(t, err)

	fresh, err := scoped.GetResourceReduction(red.ID, ownerFilter, true)
	require.NoError(t, err)
	_, err = scoped.RequestReductionCompute(red.ID, fresh.Version, ownerFilter, true, ownerFilter)
	require.NoError(t, err)
	plan := awaitReduction(t, tc, red.ID)
	require.Empty(t, plan.Clusters, "the owner's own compute finds nothing: O is outside their subtree")

	// The administrator presses Recompute on the unscoped handle.
	adminFresh, err := tc.AppCtx.GetResourceReduction(red.ID, owner, restricted)
	require.NoError(t, err)
	_, err = tc.AppCtx.RequestReductionCompute(red.ID, adminFresh.Version, owner, restricted, nil)
	require.NoError(t, err)
	plan = awaitReduction(t, tc, red.ID)

	for _, cluster := range plan.Clusters {
		assert.NotContains(t, memberIDs(cluster), older.ID,
			"the stored plan holds a Resource outside the owner's subtree")
	}
	assert.Empty(t, plan.Clusters, "the administrator's compute produces the plan the owner would get")

	review, err := scoped.GetReductionReview(red.ID, ownerFilter, true, 1, nil)
	require.NoError(t, err)
	assert.Zero(t, review.ClusterCount, "the owner's count must not reveal a duplicate outside their subtree")
	for _, view := range review.Clusters {
		assert.Zero(t, view.Withheld, "and no \"Cluster unavailable\" stub")
	}
}
