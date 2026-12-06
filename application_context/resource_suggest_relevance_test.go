package application_context

import (
	"context"
	"fmt"
	"gorm.io/gorm/logger"
	"math"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"mahresources/auth"
	"mahresources/contracts"
	"mahresources/models"
)

// wantAssociation restates the association formula from its inputs: evidence of n
// resources, hits of them carrying the tag, against a background of bgHits in bgTotal.
func wantAssociation(hits, n, bgHits, bgTotal float64) float64 {
	p := bgHits / bgTotal
	return math.Max(0, (hits+5*p)/(n+5)-.75*p)
}

func suggestionByName(t *testing.T, suggestions []contracts.SuggestedTag, name string) contracts.SuggestedTag {
	t.Helper()
	for _, s := range suggestions {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("missing %q in %+v", name, suggestions)
	return contracts.SuggestedTag{}
}

func TestSuggestedTags_DistanceAndSupport(t *testing.T) {
	ctx := newSuggestTestContext(t)
	near := suggestMakeTag(t, ctx, "near")
	far := suggestMakeTag(t, ctx, "far")
	target := suggestMakeResource(t, ctx, "target", nil)
	for i, row := range []struct {
		tag      *models.Tag
		distance uint8
	}{{near, 0}, {far, 3}, {nil, 0}} {
		var tags []*models.Tag
		if row.tag != nil {
			tags = append(tags, row.tag)
		}
		r := suggestMakeResource(t, ctx, fmt.Sprint(i), nil, tags...)
		suggestLinkSimilar(t, ctx, target.ID, r.ID, row.distance)
	}
	got, err := ctx.GetSuggestedTags(target.ID, 8)
	require.NoError(t, err)
	require.Equal(t, []string{"near", "far"}, suggestNames(got))
	require.InDelta(t, .5/3.5, got[0].Score, 1e-12)
	require.InDelta(t, .25/3.5, got[1].Score, 1e-12)
	peer := suggestMakeResource(t, ctx, "another", nil, near)
	suggestLinkSimilar(t, ctx, target.ID, peer.ID, 0)
	more, err := ctx.GetSuggestedTags(target.ID, 8)
	require.NoError(t, err)
	require.Greater(t, more[0].Score, got[0].Score)
}

func TestSuggestedTags_WeakSimilarityAndLegacyFallback(t *testing.T) {
	t.Run("weak match does not overwhelm group", func(t *testing.T) {
		ctx := newSuggestTestContext(t)
		owner := suggestMakeGroup(t, ctx, "owner", nil)
		common := suggestMakeTag(t, ctx, "common")
		weak := suggestMakeTag(t, ctx, "weak")
		target := suggestMakeResource(t, ctx, "target", &owner.ID)
		for i := 0; i < 20; i++ {
			suggestMakeResource(t, ctx, fmt.Sprint(i), &owner.ID, common)
		}
		peer := suggestMakeResource(t, ctx, "peer", nil, weak)
		suggestLinkSimilar(t, ctx, target.ID, peer.ID, 9)
		got, err := ctx.GetSuggestedTags(target.ID, 8)
		require.NoError(t, err)
		require.Equal(t, "common", got[0].Name)
		// The ownerless peer makes the library 21 tagged resources, 20 of them common.
		require.InDelta(t, .2*wantAssociation(20, 20, 20, 21), got[0].Score, 1e-12)
		require.InDelta(t, .5*.125/2.125, got[1].Score, 1e-12)
	})
	t.Run("unavailable distance", func(t *testing.T) {
		ctx := newSuggestTestContext(t)
		tag := suggestMakeTag(t, ctx, "legacy")
		target := suggestMakeResource(t, ctx, "target", nil)
		peer := suggestMakeResource(t, ctx, "peer", nil, tag)
		for _, id := range []uint{target.ID, peer.ID} {
			require.NoError(t, ctx.db.Create(&models.ImageHash{ResourceId: &id, DHash: "abcdef"}).Error)
		}
		got, err := ctx.GetSuggestedTags(target.ID, 8)
		require.NoError(t, err)
		require.Len(t, got, 1)
		require.InDelta(t, .5*.25/2.25, got[0].Score, 1e-12)
	})
}

func TestSuggestedTags_ExclusionBeforeBothCandidateLimits(t *testing.T) {
	ctx := newSuggestTestContext(t)
	owner := suggestMakeGroup(t, ctx, "owner", nil)
	var applied []*models.Tag
	for i := 0; i < 20; i++ {
		applied = append(applied, suggestMakeTag(t, ctx, fmt.Sprintf("applied%02d", i)))
	}
	next := suggestMakeTag(t, ctx, "zzz-next")
	target := suggestMakeResource(t, ctx, "target", &owner.ID, applied...)
	suggestMakeResource(t, ctx, "peer", &owner.ID, append(applied, next)...)
	got, err := ctx.GetSuggestedTags(target.ID, 8)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, next.ID, got[0].ID)
	require.Equal(t, []string{"cooccurrence", "group"}, got[0].Sources)
	// Target is excluded from every denominator, and the best seed is the vote:
	// one peer, so one seed resource and a one-resource background.
	require.InDelta(t, .3*wantAssociation(1, 1, 1, 1)+.2*wantAssociation(1, 1, 1, 1), got[0].Score, 1e-12)
}

func TestSuggestedTags_CooccurrenceLocalThresholdAndAnySeed(t *testing.T) {
	for _, n := range []int{4, 5} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			ctx := newSuggestTestContext(t)
			owner := suggestMakeGroup(t, ctx, "owner", nil)
			seeds := []*models.Tag{suggestMakeTag(t, ctx, "seed-a"), suggestMakeTag(t, ctx, "seed-b")}
			local := suggestMakeTag(t, ctx, "local")
			global := suggestMakeTag(t, ctx, "global")
			target := suggestMakeResource(t, ctx, "target", &owner.ID, seeds...)
			for i := 0; i < n; i++ {
				suggestMakeResource(t, ctx, fmt.Sprint(i), &owner.ID, seeds[i%2], local)
			}
			// Ownerless peers are included in the unrestricted fallback, counted once.
			suggestMakeResource(t, ctx, "outside", nil, seeds[0], seeds[1], global)
			got, err := ctx.GetSuggestedTags(target.ID, 8)
			require.NoError(t, err)
			// Each seed has its own evidence. Below local support (n=4) both seeds
			// widen to the library: two local peers plus the shared outside one, of
			// five tagged resources. At n=5 they stay in the group, whose background
			// is the group itself.
			f := float64(n)
			var co float64
			if n == 4 {
				s := suggestionByName(t, got, "global")
				require.InDelta(t, .3*wantAssociation(1, 3, 1, 5), s.Score, 1e-12)
				co = wantAssociation(2, 3, 4, 5)
			} else {
				require.False(t, suggestHas(got, "global"))
				co = math.Max(wantAssociation(3, 3, 5, 5), wantAssociation(2, 2, 5, 5))
			}
			group := wantAssociation(f, f, f, f+1)
			require.InDelta(t, .3*co+.2*group, suggestionByName(t, got, "local").Score, 1e-12)
		})
	}
}

func TestSuggestedTags_OwnerlessCooccurrenceAndSparseSmoothing(t *testing.T) {
	ctx := newSuggestTestContext(t)
	seed := suggestMakeTag(t, ctx, "seed")
	paired := suggestMakeTag(t, ctx, "paired")
	target := suggestMakeResource(t, ctx, "target", nil, seed)
	suggestMakeResource(t, ctx, "peer", nil, seed, paired)
	got, err := ctx.GetSuggestedTags(target.ID, 8)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, []string{"cooccurrence"}, got[0].Sources)
	// One peer is the whole library: no lift, but a quarter of a certain base rate.
	require.InDelta(t, .3*wantAssociation(1, 1, 1, 1), got[0].Score, 1e-12)
}

// A candidate shortlisted by one source still receives every other source's
// score, though it ranks below that source's own shortlist.
func TestSuggestedTags_CountsBeyondSourceCandidateLimit(t *testing.T) {
	for _, source := range []string{"group", "cooccurrence"} {
		t.Run(source, func(t *testing.T) {
			ctx := newSuggestTestContext(t)
			owner := suggestMakeGroup(t, ctx, "owner", nil)
			seed := suggestMakeTag(t, ctx, "seed")
			tail := suggestMakeTag(t, ctx, "zzz-tail")
			hotCount := suggestedTagsSourceLimit
			if source == "group" {
				hotCount++
			}
			var hot []*models.Tag
			for i := 0; i < hotCount; i++ {
				hot = append(hot, suggestMakeTag(t, ctx, fmt.Sprintf("hot%02d", i)))
			}
			target := suggestMakeResource(t, ctx, "target", &owner.ID, seed)
			// Every resource is in the owner group, so the group is the library.
			if source == "cooccurrence" {
				// Hot tags fill the co-occurrence shortlist: 2 of 3 seed resources and
				// 2 of 13 overall. tail is on 1 seed resource and 11 overall, which is
				// still positive but lower, and the most-used tag in the group.
				suggestMakeResource(t, ctx, "co-hot-1", &owner.ID, append(hot, seed)...)
				suggestMakeResource(t, ctx, "co-hot-2", &owner.ID, append(hot, seed)...)
				suggestMakeResource(t, ctx, "co-tail", &owner.ID, seed, tail)
				for i := 0; i < 10; i++ {
					suggestMakeResource(t, ctx, fmt.Sprint("tail", i), &owner.ID, tail)
				}
			} else {
				// One more hot tag than the group shortlist holds, each on 3 of 9
				// resources; tail is on 1, so only co-occurrence shortlists it.
				for i := 0; i < 3; i++ {
					suggestMakeResource(t, ctx, fmt.Sprint("hot", i), &owner.ID, hot...)
				}
				for i := 0; i < 5; i++ {
					suggestMakeResource(t, ctx, fmt.Sprint(i), &owner.ID, seed)
				}
				suggestMakeResource(t, ctx, "co-tail", &owner.ID, seed, tail)
			}
			got, err := ctx.GetSuggestedTags(target.ID, 100)
			require.NoError(t, err)
			s := suggestionByName(t, got, "zzz-tail")
			require.Equal(t, []string{"cooccurrence", "group"}, s.Sources)
			if source == "cooccurrence" {
				require.InDelta(t, .3*wantAssociation(1, 3, 11, 13)+.2*wantAssociation(11, 13, 11, 13), s.Score, 1e-12)
				for _, h := range hot {
					require.Greater(t, suggestionByName(t, got, h.Name).Score, s.Score-.2*wantAssociation(11, 13, 11, 13))
				}
			} else {
				require.InDelta(t, .3*wantAssociation(1, 6, 1, 9)+.2*wantAssociation(1, 9, 1, 9), s.Score, 1e-12)
			}
		})
	}
}

func TestSuggestedTags_ScopedEvidenceAndNeighborWindow(t *testing.T) {
	ctx := newSuggestTestContext(t)
	root := suggestMakeGroup(t, ctx, "root", nil)
	child := suggestMakeGroup(t, ctx, "child", &root.ID)
	outside := suggestMakeGroup(t, ctx, "outside", nil)
	seed := suggestMakeTag(t, ctx, "seed")
	inside := suggestMakeTag(t, ctx, "inside")
	secret := suggestMakeTag(t, ctx, "secret")
	target := suggestMakeResource(t, ctx, "target", &child.ID, seed)
	for i := 0; i < 51; i++ {
		r := suggestMakeResource(t, ctx, fmt.Sprint("outside", i), &outside.ID, seed, secret)
		suggestLinkSimilar(t, ctx, target.ID, r.ID, 0)
	}
	peer := suggestMakeResource(t, ctx, "visible", &root.ID, seed, inside)
	suggestLinkSimilar(t, ctx, target.ID, peer.ID, 3)
	scoped := ctx.WithPrincipal(&auth.Principal{Role: models.RoleUser, ScopeGroupID: &root.ID})
	got, err := scoped.GetSuggestedTags(target.ID, 8)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, inside.ID, got[0].ID)
	require.Equal(t, []string{"similar", "cooccurrence"}, got[0].Sources)
	// The child has no local seed support, so co-occurrence widens to the
	// visible library: the one peer.
	require.InDelta(t, .5*.5/2.5+.3*wantAssociation(1, 1, 1, 1), got[0].Score, 1e-12)
}

func TestSuggestedTags_AllSignalsAndStableDenominators(t *testing.T) {
	ctx := newSuggestTestContext(t)
	owner := suggestMakeGroup(t, ctx, "owner", nil)
	seed := suggestMakeTag(t, ctx, "seed")
	candidate := suggestMakeTag(t, ctx, "candidate")
	target := suggestMakeResource(t, ctx, "target", &owner.ID, seed)
	peer := suggestMakeResource(t, ctx, "peer", &owner.ID, seed, candidate)
	suggestLinkSimilar(t, ctx, target.ID, peer.ID, 0)
	got, err := ctx.GetSuggestedTags(target.ID, 8)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, []string{"similar", "cooccurrence", "group"}, got[0].Sources)
	require.InDelta(t, .5/3+.3*wantAssociation(1, 1, 1, 1)+.2*wantAssociation(1, 1, 1, 1), got[0].Score, 1e-12)
}

func TestSuggestedTags_SourceFailureDoesNotWidenOrLeak(t *testing.T) {
	ctx := newSuggestTestContext(t)
	owner := suggestMakeGroup(t, ctx, "owner", nil)
	seed := suggestMakeTag(t, ctx, "seed")
	outside := suggestMakeTag(t, ctx, "outside")
	target := suggestMakeResource(t, ctx, "target", &owner.ID, seed)
	suggestMakeResource(t, ctx, "peer", nil, seed, outside)
	var localFailures, fallbackQueries int
	require.NoError(t, ctx.db.Callback().Query().Before("gorm:query").Register("test:co-error", func(db *gorm.DB) {
		where := fmt.Sprint(db.Statement.Clauses["WHERE"])
		if !strings.Contains(where, "SELECT resource_id FROM resource_tags WHERE tag_id IN") {
			return
		}
		if strings.Contains(where, "resources.owner_id =") {
			localFailures++
			db.AddError(fmt.Errorf("local population unavailable"))
		} else {
			fallbackQueries++
		}
	}))
	got, err := ctx.GetSuggestedTags(target.ID, 8)
	require.NoError(t, err)
	require.Empty(t, got)
	require.Equal(t, 1, localFailures)
	require.Zero(t, fallbackQueries)
}

func TestSuggestedTags_CandidateTieDeterminism(t *testing.T) {
	ctx := newSuggestTestContext(t)
	owner := suggestMakeGroup(t, ctx, "owner", nil)
	target := suggestMakeResource(t, ctx, "target", &owner.ID)
	for i := suggestedTagsSourceLimit + 4; i >= 0; i-- {
		tag := suggestMakeTag(t, ctx, fmt.Sprintf("tag%02d", i))
		suggestMakeResource(t, ctx, tag.Name, &owner.ID, tag)
	}
	got, err := ctx.GetSuggestedTags(target.ID, 100)
	require.NoError(t, err)
	require.Len(t, got, suggestedTagsSourceLimit)
	for i, s := range got {
		require.Equal(t, fmt.Sprintf("tag%02d", i), s.Name)
		require.False(t, math.IsNaN(s.Score))
	}
}

// Capture real queries so EXPLAIN inspects the production query shape, and the
// constant-query assertion catches accidental per-candidate lookups.
type suggestionQueryRecorder struct {
	logger.Interface
	queries []string
}

func (r *suggestionQueryRecorder) Trace(_ context.Context, _ time.Time, sql func() (string, int64), _ error) {
	query, _ := sql()
	r.queries = append(r.queries, query)
}

// explainSuggestionCounts checks the plan of every tag-aggregating query: none
// scans resources, and a per-seed query probes sd by both key columns. Left to
// choose, SQLite nests a scan of resource_tags inside every seed row instead,
// which took minutes at 10000 seed matches. It returns each plan for logging.
func explainSuggestionCounts(t *testing.T, db *gorm.DB, queries []string) []string {
	t.Helper()
	var plans []string
	for _, query := range queries {
		if !strings.Contains(query, "resource_tags st") {
			continue
		}
		var plan []struct{ Detail string }
		require.NoError(t, db.Raw("EXPLAIN QUERY PLAN "+query).Scan(&plan).Error)
		var details []string
		for _, row := range plan {
			details = append(details, row.Detail)
		}
		joined := strings.Join(details, "\n")
		require.NotContains(t, joined, "SCAN resources")
		if strings.Contains(query, "resource_tags sd") {
			require.Regexp(t, `SEARCH sd USING (COVERING )?INDEX .*\(tag_id=\? AND resource_id=\?\)`, joined)
			require.NotContains(t, joined, "SCAN sd")
			// st drives: its pass precedes the sd probe nested inside it.
			st := regexp.MustCompile(`(SCAN|SEARCH) st\b`).FindStringIndex(joined)
			require.NotNil(t, st)
			require.Less(t, st[0], strings.Index(joined, "SEARCH sd"), "resource_tags st must drive the per-seed join")
		} else {
			require.Regexp(t, `SEARCH st USING (COVERING )?INDEX .*\(tag_id=\?\)`, joined)
		}
		plans = append(plans, joined)
	}
	return plans
}

func TestSuggestedTags_LargePopulationQueryPlan(t *testing.T) {
	ctx := newSuggestTestContext(t)
	require.NoError(t, ctx.db.AutoMigrate(&models.LogEntry{}, &models.GroupRelationType{}, &models.GroupRelation{}))
	require.NoError(t, models.EnsureSupplementalIndexes(ctx.db))
	seed := suggestMakeTag(t, ctx, "seed")
	paired := suggestMakeTag(t, ctx, "paired")
	background := suggestMakeTag(t, ctx, "background")
	target := suggestMakeResource(t, ctx, "target", nil, seed)
	require.NoError(t, ctx.db.Exec(`WITH RECURSIVE seq(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM seq WHERE n<10000)
  INSERT INTO resources (name, meta, own_meta) SELECT 'fixture-' || n, '{}', '{}' FROM seq`).Error)
	require.NoError(t, ctx.db.Exec("INSERT INTO resource_tags (resource_id, tag_id) SELECT id, ? FROM resources WHERE id <> ?", background.ID, target.ID).Error)
	for _, tagID := range []uint{seed.ID, paired.ID} {
		require.NoError(t, ctx.db.Exec("INSERT INTO resource_tags (resource_id, tag_id) SELECT id, ? FROM resources WHERE id <> ? ORDER BY id LIMIT 100", tagID, target.ID).Error)
	}
	require.NoError(t, ctx.db.Exec("ANALYZE").Error)
	recorder := &suggestionQueryRecorder{Interface: logger.Discard}
	ctx.db = ctx.db.Session(&gorm.Session{Logger: recorder})
	got, err := ctx.GetSuggestedTags(target.ID, 8)
	require.NoError(t, err)
	// paired is on every seed resource and 1% of the library; background is on all.
	require.Equal(t, []string{"paired", "background"}, suggestNames(got))
	queryCount := len(recorder.queries)
	// One co-occurrence statement; both suggestions are on its shortlist, so no
	// fill-in, and the target is ownerless, so there is no group query.
	plans := explainSuggestionCounts(t, ctx.db, append([]string(nil), recorder.queries...))
	require.Len(t, plans, 1)
	for _, plan := range plans {
		t.Logf("candidate query plan:\n%s", plan)
	}
	// Growing the candidate set must not grow the number of database round trips.
	for i := 0; i < 40; i++ {
		tag := suggestMakeTag(t, ctx, fmt.Sprintf("extra%02d", i))
		require.NoError(t, ctx.db.Exec("INSERT INTO resource_tags (resource_id, tag_id) SELECT id, ? FROM resources WHERE id <> ? ORDER BY id LIMIT 100", tag.ID, target.ID).Error)
	}
	recorder.queries = nil
	got, err = ctx.GetSuggestedTags(target.ID, 8)
	require.NoError(t, err)
	require.Len(t, got, 8)
	require.Len(t, recorder.queries, queryCount)
	t.Logf("10000 resources, 100 matching peers: %d queries for both 2 and 20 candidates", queryCount)
}

func TestSuggestedTags_ManyDistinctTagsAvoidCrossProduct(t *testing.T) {
	ctx := newSuggestTestContext(t)
	seed := suggestMakeTag(t, ctx, "seed")
	target := suggestMakeResource(t, ctx, "target", nil, seed)
	require.NoError(t, ctx.db.Exec(`WITH RECURSIVE seq(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM seq WHERE n<20000)
  INSERT INTO tags (name) SELECT 'fixture-tag-' || n FROM seq`).Error)
	require.NoError(t, ctx.db.Exec(`WITH RECURSIVE seq(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM seq WHERE n<100000)
  INSERT INTO resources (name, meta, own_meta) SELECT 'fixture-' || n, '{}', '{}' FROM seq`).Error)
	require.NoError(t, ctx.db.Exec("INSERT INTO resource_tags (resource_id, tag_id) SELECT id, 2 + (id % 20000) FROM resources WHERE id <> ?", target.ID).Error)
	require.NoError(t, ctx.db.Exec("INSERT INTO resource_tags (resource_id, tag_id) SELECT id, ? FROM resources WHERE id <> ? ORDER BY id LIMIT 10000", seed.ID, target.ID).Error)
	require.NoError(t, ctx.db.Exec("ANALYZE").Error)
	recorder := &suggestionQueryRecorder{Interface: logger.Discard}
	ctx.db = ctx.db.Session(&gorm.Session{Logger: recorder})
	got, err := ctx.GetSuggestedTags(target.ID, 8)
	require.NoError(t, err)
	require.Len(t, got, 8)
	plans := explainSuggestionCounts(t, ctx.db, append([]string(nil), recorder.queries...))
	require.Len(t, plans, 1)
	for _, plan := range plans {
		require.NotRegexp(t, `SCAN tn?(?:\s|$)`, plan, "do not cross every tag with every matching resource")
		t.Logf("100000 resources, 20000 tags, 10000 seed matches:\n%s", plan)
	}
}
