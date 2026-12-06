package application_context

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"mahresources/models"
)

// A tag on nearly every resource is not evidence for this one: co-occurrence ranks
// a tag by how much more often it appears with a seed than across the library.
func TestSuggestedTags_CooccurrenceDiscountsLibraryWideTags(t *testing.T) {
	ctx := newSuggestTestContext(t)
	beach := suggestMakeTag(t, ctx, "beach")
	photo := suggestMakeTag(t, ctx, "photo")
	sand := suggestMakeTag(t, ctx, "sand")
	target := suggestMakeResource(t, ctx, "target", nil, beach)
	for i := 0; i < 10; i++ {
		tags := []*models.Tag{beach}
		if i < 8 {
			tags = append(tags, photo)
		}
		if i < 6 {
			tags = append(tags, sand)
		}
		suggestMakeResource(t, ctx, fmt.Sprint("beach", i), nil, tags...)
	}
	for i := 0; i < 32; i++ {
		suggestMakeResource(t, ctx, fmt.Sprint("photo", i), nil, photo)
	}
	got, err := ctx.GetSuggestedTags(target.ID, 8)
	require.NoError(t, err)
	// photo: 8 of 10 beach resources, but 40 of 42 overall, so almost no lift.
	require.Equal(t, []string{"sand", "photo"}, suggestNames(got))
	require.InDelta(t, .3*wantAssociation(6, 10, 6, 42), got[0].Score, 1e-12)
	require.InDelta(t, .3*wantAssociation(8, 10, 40, 42), got[1].Score, 1e-12)
	require.Greater(t, got[0].Score, 2*got[1].Score)
}

// Each applied tag is its own evidence: a tag strongly tied to one seed is not
// drowned by a larger seed's tags when the seeds' resources are pooled.
func TestSuggestedTags_CooccurrencePerSeed(t *testing.T) {
	ctx := newSuggestTestContext(t)
	cat := suggestMakeTag(t, ctx, "cat")
	beach := suggestMakeTag(t, ctx, "beach")
	indoor := suggestMakeTag(t, ctx, "indoor")
	sand := suggestMakeTag(t, ctx, "sand")
	target := suggestMakeResource(t, ctx, "target", nil, cat, beach)
	for i := 0; i < 30; i++ {
		tags := []*models.Tag{cat}
		if i < 12 {
			tags = append(tags, indoor)
		}
		suggestMakeResource(t, ctx, fmt.Sprint("cat", i), nil, tags...)
	}
	for i := 0; i < 5; i++ {
		tags := []*models.Tag{beach}
		if i < 4 {
			tags = append(tags, sand)
		}
		suggestMakeResource(t, ctx, fmt.Sprint("beach", i), nil, tags...)
	}
	got, err := ctx.GetSuggestedTags(target.ID, 8)
	require.NoError(t, err)
	require.Equal(t, []string{"sand", "indoor"}, suggestNames(got))
	require.InDelta(t, .3*wantAssociation(4, 5, 4, 35), got[0].Score, 1e-12)
	require.InDelta(t, .3*wantAssociation(12, 30, 12, 35), got[1].Score, 1e-12)
}

// The group signal names what sets the owner group apart from the library, so
// a tag every group uses ranks below one this group is known for.
func TestSuggestedTags_GroupDiscountsLibraryWideTags(t *testing.T) {
	ctx := newSuggestTestContext(t)
	owner := suggestMakeGroup(t, ctx, "owner", nil)
	other := suggestMakeGroup(t, ctx, "other", nil)
	common := suggestMakeTag(t, ctx, "common")
	trip := suggestMakeTag(t, ctx, "trip")
	target := suggestMakeResource(t, ctx, "target", &owner.ID)
	for i := 0; i < 10; i++ {
		tags := []*models.Tag{}
		if i < 8 {
			tags = append(tags, common)
		}
		if i < 5 {
			tags = append(tags, trip)
		}
		suggestMakeResource(t, ctx, fmt.Sprint("own", i), &owner.ID, tags...)
	}
	for i := 0; i < 30; i++ {
		suggestMakeResource(t, ctx, fmt.Sprint("other", i), &other.ID, common)
	}
	got, err := ctx.GetSuggestedTags(target.ID, 8)
	require.NoError(t, err)
	// Two owned resources are untagged: the group has 8 tagged, the library 38,
	// and common is on all 38.
	require.Equal(t, []string{"trip", "common"}, suggestNames(got))
	require.Equal(t, []string{"group"}, got[0].Sources)
	require.InDelta(t, .2*wantAssociation(5, 8, 5, 38), got[0].Score, 1e-12)
	require.InDelta(t, .2*wantAssociation(8, 8, 38, 38), got[1].Score, 1e-12)
}

// Local co-occurrence is measured against the owner group alone, so it survives
// a failed library count; only the group signal, which needs library rates, drops.
func TestSuggestedTags_LocalCooccurrenceWithoutLibraryRates(t *testing.T) {
	ctx := newSuggestTestContext(t)
	owner := suggestMakeGroup(t, ctx, "owner", nil)
	seed := suggestMakeTag(t, ctx, "seed")
	paired := suggestMakeTag(t, ctx, "paired")
	target := suggestMakeResource(t, ctx, "target", &owner.ID, seed)
	for i := 0; i < 5; i++ {
		suggestMakeResource(t, ctx, fmt.Sprint(i), &owner.ID, seed, paired)
	}
	var libraryFailures int
	require.NoError(t, ctx.db.Callback().Query().Before("gorm:query").Register("test:library-error", func(db *gorm.DB) {
		where := fmt.Sprint(db.Statement.Clauses["WHERE"])
		if strings.Contains(where, "EXISTS (SELECT 1 FROM resource_tags WHERE resource_tags.resource_id = resources.id)") && !strings.Contains(where, "resources.owner_id =") {
			libraryFailures++
			db.AddError(fmt.Errorf("library population unavailable"))
		}
	}))
	got, err := ctx.GetSuggestedTags(target.ID, 8)
	require.NoError(t, err)
	require.Equal(t, 1, libraryFailures)
	require.Len(t, got, 1)
	require.Equal(t, []string{"cooccurrence"}, got[0].Sources)
	require.InDelta(t, .3*wantAssociation(5, 5, 5, 5), got[0].Score, 1e-12)
}

// A tag exactly as frequent with the seed as its discounted base rate has no
// evidence, even when floating point leaves a residue of about 1e-16.
func TestSuggestedTags_ZeroAssociationIsNotEvidence(t *testing.T) {
	ctx := newSuggestTestContext(t)
	seed := suggestMakeTag(t, ctx, "seed")
	flat := suggestMakeTag(t, ctx, "flat")
	target := suggestMakeResource(t, ctx, "target", nil, seed)
	for i := 0; i < 6; i++ {
		tags := []*models.Tag{seed}
		if i < 3 {
			tags = append(tags, flat)
		}
		suggestMakeResource(t, ctx, fmt.Sprint("seed", i), nil, tags...)
	}
	for i := 0; i < 33; i++ {
		suggestMakeResource(t, ctx, fmt.Sprint("flat", i), nil, flat)
	}
	require.InDelta(t, 0, wantAssociation(3, 6, 36, 39), 1e-12)
	got, err := ctx.GetSuggestedTags(target.ID, 8)
	require.NoError(t, err)
	require.Empty(t, got)
}

// Similar resources with thousands of distinct tags must not push the candidate
// list past the bind limit and wipe out the co-occurrence signal.
func TestSuggestedTags_ManySimilarTagsKeepCooccurrence(t *testing.T) {
	ctx := newSuggestTestContext(t)
	seed := suggestMakeTag(t, ctx, "seed")
	paired := suggestMakeTag(t, ctx, "paired")
	target := suggestMakeResource(t, ctx, "target", nil, seed)
	suggestMakeResource(t, ctx, "peer", nil, seed, paired)
	require.NoError(t, ctx.db.Exec(`WITH RECURSIVE seq(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM seq WHERE n<11000)
  INSERT INTO tags (name) SELECT 'similar-' || n FROM seq`).Error)
	for i := 0; i < 50; i++ {
		r := suggestMakeResource(t, ctx, fmt.Sprint("similar", i), nil)
		require.NoError(t, ctx.db.Exec("INSERT INTO resource_tags (resource_id, tag_id) SELECT ?, id FROM tags WHERE name LIKE 'similar-%' AND id % 50 = ?", r.ID, i).Error)
		suggestLinkSimilar(t, ctx, target.ID, r.ID, 0)
	}
	got, err := ctx.GetSuggestedTags(target.ID, 100)
	require.NoError(t, err)
	require.Equal(t, []string{"cooccurrence"}, suggestionByName(t, got, "paired").Sources)
}
