package application_context

import (
	"errors"
	"fmt"
	"math"
	"sort"

	"gorm.io/gorm"
	"mahresources/contracts"
)

// Scores are evidence-sensitive ranking heuristics, not probabilities. Missing
// sources contribute zero; their weights are never redistributed.
//
// Co-occurrence and group evidence are associations, not frequencies: with n
// evidence resources, k of them carrying a tag, and the tag's background rate p,
// a tag scores (k + 5p)/(n + 5) - 0.75p. The evidence rate is shrunk toward p for
// small n, then most of p is subtracted, so a tag on nearly every resource keeps
// only a quarter of its base rate however often it co-occurs.
const (
	suggestedTagsDefaultLimit = 8
	suggestedTagsMaxSimilar   = 50
	suggestedTagsSourceLimit  = 20
	// Similar-resource tags that also receive co-occurrence and group scores.
	suggestedTagsMaxSimilarCandidates = 200
	suggestedTagWeightSimilar         = 0.5
	suggestedTagWeightCooccurrence    = 0.3
	suggestedTagWeightGroup           = 0.2
	suggestedTagSimilarityPrior       = 2.0
	suggestedTagPopulationPrior       = 5.0
	suggestedTagBaseRateDiscount      = 0.75
	suggestedTagLocalSupport          = 5
	// A mathematically zero association can come back as 1e-16 from floating
	// point; anything at or below this counts as no evidence.
	suggestedTagMinScore = 1e-12
)

type suggestAccumulator struct {
	name      string
	simWeight float64
	co        float64
	group     float64
}

// suggestionScope explicitly scopes a query that joins resources: Scan and SQL
// subqueries do not run the ORM Query callbacks.
func (ctx *MahresourcesContext) suggestionScope(db *gorm.DB, target uint, owner *uint) *gorm.DB {
	db = db.Where("resources.id <> ?", target)
	if sf := scopeFromContext(ctx.db.Statement.Context); sf != nil {
		if len(sf.allowed) == 0 {
			db = db.Where("1 = 0")
		} else {
			// The shortlist statement embeds this population four times
			// (pairs, totals, background rates and the seen subquery).
			cond, arg := sf.condition(db, "resources.owner_id", 4)
			db = db.Where(cond, arg)
		}
	}
	if owner != nil {
		db = db.Where("resources.owner_id = ?", *owner)
	}
	return db
}

// suggestionResources selects a population. Membership counts each resource only
// once, including when it shares several seed tags. Empty seeds select tagged resources.
func (ctx *MahresourcesContext) suggestionResources(target uint, owner *uint, seeds []uint) *gorm.DB {
	db := ctx.suggestionScope(ctx.db.Table("resources"), target, owner)
	if len(seeds) > 0 {
		// Starting with the tag index avoids a correlated probe of every resource
		// when a small seed set matches only a fraction of a large library.
		db = db.Where("resources.id IN (SELECT resource_id FROM resource_tags WHERE tag_id IN ?)", seeds)
	} else {
		// One probe of idx_resource_tags_resource_tag per resource, so a small owner
		// group costs its own size. Without that index SQLite rescans the join table
		// per resource; Postgres plans EXISTS as a semi-join and needs no index.
		db = db.Where("EXISTS (SELECT 1 FROM resource_tags WHERE resource_tags.resource_id = resources.id)")
	}
	return db
}

type suggestionPopulation struct {
	owner *uint
	seeds []uint
	total int64
}

func (ctx *MahresourcesContext) suggestionPopulation(target uint, owner *uint, seeds []uint) (*suggestionPopulation, error) {
	pop := &suggestionPopulation{owner: owner, seeds: seeds}
	err := ctx.suggestionStep(func() error {
		return ctx.suggestionResources(target, owner, seeds).Count(&pop.total).Error
	})
	return pop, err
}

// suggestionStep runs one statement of the association snapshot. A failed
// statement aborts a Postgres transaction, so there each runs under a savepoint
// that is rolled back on error, letting the other sources continue; SQLite
// transactions survive a failed statement as they are.
func (ctx *MahresourcesContext) suggestionStep(step func() error) error {
	if ctx.db.Dialector.Name() != "postgres" {
		return step()
	}
	// Raw statements: GORM's SavePoint and RollbackTo drop the SQL error.
	if err := ctx.db.Exec("SAVEPOINT suggestion_step").Error; err != nil {
		return err
	}
	err := step()
	if err != nil {
		if rbErr := ctx.db.Exec("ROLLBACK TO SAVEPOINT suggestion_step").Error; rbErr != nil {
			return errors.Join(err, rbErr)
		}
	}
	return err
}

// tagRates aggregates, per tag, the usage count c and the rate p within a
// population of total tagged resources. candidates, or else among (a subquery
// of tag ids), narrows it to the tags that can matter, so a small seed or group
// reads those tags through the tag index instead of every tag in the population.
func (ctx *MahresourcesContext) tagRates(target uint, owner *uint, total int64, candidates []uint, among *gorm.DB) *gorm.DB {
	db := ctx.suggestionScope(ctx.db.Table("resource_tags bt").
		Joins("JOIN resources ON resources.id = bt.resource_id"), target, owner)
	if candidates != nil {
		db = db.Where("bt.tag_id IN ?", candidates)
	} else if among != nil {
		db = db.Where("bt.tag_id IN (?)", among)
	}
	return db.Select(fmt.Sprintf("bt.tag_id AS id, COUNT(*) AS c, CAST(COUNT(*) AS DOUBLE PRECISION) / %d AS p", total)).
		Group("bt.tag_id")
}

type tagScore struct {
	ID    uint
	Name  string
	Score float64
}

// associationExpr is the association score in SQL, for hits k, evidence size n
// and background rate p given as SQL expressions.
func associationExpr(k, n, p string) string {
	return fmt.Sprintf("((%s) + %g * (%s)) / ((%s) + %g) - %g * (%s)",
		k, suggestedTagPopulationPrior, p, n, suggestedTagPopulationPrior, suggestedTagBaseRateDiscount, p)
}

// rankScores either shortlists the best positive scores, or scores exactly the
// given candidates. Scoring happens in SQL before the limit, so tags common
// everywhere cannot crowd a specific tag out of the shortlist. Ties break by name
// in byte order, then ID, as the final ranking does; Postgres would otherwise sort
// names by the database locale.
func (ctx *MahresourcesContext) rankScores(q *gorm.DB, idCol, expr string, candidates []uint) ([]tagScore, error) {
	q = q.Joins("JOIN tags tn ON tn.id = " + idCol)
	if candidates != nil {
		q = q.Where(idCol+" IN ?", candidates)
	} else {
		// The aggregate, not the alias: Postgres resolves a bare name in an ORDER BY
		// expression to the ungrouped input column.
		name := "MIN(tn.name)"
		if ctx.db.Dialector.Name() == "postgres" {
			name += ` COLLATE "C"`
		}
		q = q.Having(fmt.Sprintf("%s > %g", expr, suggestedTagMinScore)).
			Order("score DESC, " + name + " ASC, " + idCol + " ASC").Limit(suggestedTagsSourceLimit)
	}
	var rows []tagScore
	return rows, ctx.suggestionStep(func() error {
		return q.Select(idCol + " AS id, MIN(tn.name) AS name, " + expr + " AS score").Group(idCol).Scan(&rows).Error
	})
}

// coScores scores each tag by its strongest association with any seed, against
// the background population. Pair counts and seed totals come from one statement,
// so hits never exceed their evidence. Only tags seen with a seed are scored.
func (ctx *MahresourcesContext) coScores(target uint, co, background *suggestionPopulation, excluded, candidates []uint) ([]tagScore, error) {
	// The seeds drive: their resources through the tag index, then each resource's
	// tags through idx_resource_tags_resource_tag. Without that index SQLite nests
	// a scan of the join table inside every seed row (minutes at 10k seed matches).
	pairs := ctx.suggestionScope(ctx.db.Table("resource_tags sd").
		Joins("JOIN resources ON resources.id = sd.resource_id").
		Joins("JOIN resource_tags st ON st.resource_id = sd.resource_id"), target, co.owner).
		Where("sd.tag_id IN ?", co.seeds)
	if len(excluded) > 0 {
		pairs = pairs.Where("st.tag_id NOT IN ?", excluded)
	}
	if candidates != nil {
		pairs = pairs.Where("st.tag_id IN ?", candidates)
	}
	pairs = pairs.Select("sd.tag_id AS seed_id, st.tag_id AS id, COUNT(*) AS k").Group("sd.tag_id, st.tag_id")
	totals := ctx.suggestionScope(ctx.db.Table("resource_tags sd").
		Joins("JOIN resources ON resources.id = sd.resource_id"), target, co.owner).
		Where("sd.tag_id IN ?", co.seeds).
		Select("sd.tag_id AS seed_id, COUNT(*) AS n").Group("sd.tag_id")
	q := ctx.db.Table("(?) AS pairs", pairs).
		Joins("JOIN (?) AS tot ON tot.seed_id = pairs.seed_id", totals).
		// Narrowed to the tags the scoped pairs found: an unscoped seed join would also
		// walk resources the caller cannot see, costing time that reveals them.
		Joins("JOIN (?) AS bg ON bg.id = pairs.id", ctx.tagRates(target, background.owner, background.total, candidates,
			ctx.db.Table("(?) AS seen", pairs).Select("seen.id")))
	return ctx.rankScores(q, "pairs.id", "MAX("+associationExpr("pairs.k", "tot.n", "bg.p")+")", candidates)
}

// groupScores scores each tag the owner group uses by its association with the
// group, against the library.
func (ctx *MahresourcesContext) groupScores(target uint, group, library *suggestionPopulation, excluded, candidates []uint) ([]tagScore, error) {
	inGroup := ctx.tagRates(target, group.owner, group.total, candidates, nil)
	if len(excluded) > 0 {
		inGroup = inGroup.Where("bt.tag_id NOT IN ?", excluded)
	}
	q := ctx.db.Table("(?) AS g", inGroup).
		Joins("JOIN (?) AS lib ON lib.id = g.id", ctx.tagRates(target, nil, library.total, candidates,
			ctx.db.Table("resource_tags gx").Joins("JOIN resources rx ON rx.id = gx.resource_id").
				Where("rx.owner_id = ?", *group.owner).Select("gx.tag_id")))
	// MAX over a single row per id keeps the expression legal under GROUP BY.
	expr := "MAX(" + associationExpr("g.c", fmt.Sprint(group.total), "lib.p") + ")"
	return ctx.rankScores(q, "g.id", expr, candidates)
}

// scoreAssociations adds the co-occurrence and group signals to the candidates.
// Each source shortlists its best scores, then scores every candidate, so a
// candidate receives every source's contribution. A source that fails at either
// step contributes nothing; none widens scope on failure.
func (ctx *MahresourcesContext) scoreAssociations(target uint, owner *uint, seedIDs []uint, ensure func(uint, string) *suggestAccumulator, acc map[uint]*suggestAccumulator) {
	// Populations: the library (every accessible tagged resource), the exact owner
	// group, and the co-occurrence population. Co-occurrence stays in the owner
	// group when it has local support, with the group as its background; on
	// fallback (or ownerless) both widen to the library.
	var library, group, co *suggestionPopulation
	if owner != nil || len(seedIDs) > 0 {
		if pop, err := ctx.suggestionPopulation(target, nil, nil); err == nil {
			library = pop
		}
	}
	if owner != nil {
		if pop, err := ctx.suggestionPopulation(target, owner, nil); err == nil {
			group = pop
		}
	}
	coLocal := false
	if len(seedIDs) > 0 {
		pop, err := ctx.suggestionPopulation(target, owner, seedIDs)
		coLocal = owner != nil
		// An error must not widen scope: fallback requires a successful local count.
		if err == nil && owner != nil && pop.total < suggestedTagLocalSupport {
			pop, err = ctx.suggestionPopulation(target, nil, seedIDs)
			coLocal = false
		}
		if err == nil {
			co = pop
		}
	}
	coBackground := library
	if coLocal {
		coBackground = group
	}
	type source struct {
		score  func(candidates []uint) ([]tagScore, error)
		assign func(a *suggestAccumulator, score float64)
	}
	var sources []source
	if group != nil && library != nil && group.total > 0 {
		sources = append(sources, source{
			score:  func(c []uint) ([]tagScore, error) { return ctx.groupScores(target, group, library, seedIDs, c) },
			assign: func(a *suggestAccumulator, s float64) { a.group = s },
		})
	}
	if co != nil && coBackground != nil && co.total > 0 {
		sources = append(sources, source{
			score:  func(c []uint) ([]tagScore, error) { return ctx.coScores(target, co, coBackground, seedIDs, c) },
			assign: func(a *suggestAccumulator, s float64) { a.co = s },
		})
	}

	// Shortlists stay provisional until each source scores the whole candidate
	// set: a source whose shortlist or fill-in fails contributes nothing at all.
	// Similar resources can carry thousands of distinct tags, and the candidate
	// list is bound in several places per statement; only the strongest join the
	// set every source scores, the rest keep their similarity score alone.
	candidates := make(map[uint]struct{}, suggestedTagsMaxSimilarCandidates)
	similar := make([]uint, 0, len(acc))
	for id := range acc {
		similar = append(similar, id)
	}
	sort.Slice(similar, func(i, j int) bool {
		if acc[similar[i]].simWeight != acc[similar[j]].simWeight {
			return acc[similar[i]].simWeight > acc[similar[j]].simWeight
		}
		return similar[i] < similar[j]
	})
	if len(similar) > suggestedTagsMaxSimilarCandidates {
		similar = similar[:suggestedTagsMaxSimilarCandidates]
	}
	for _, id := range similar {
		candidates[id] = struct{}{}
	}
	shortlists := make([][]tagScore, len(sources))
	for i, src := range sources {
		rows, err := src.score(nil)
		if err != nil {
			sources[i].score = nil
			continue
		}
		shortlists[i] = rows
		for _, r := range rows {
			candidates[r.ID] = struct{}{}
		}
	}
	for i, src := range sources {
		if src.score == nil {
			continue
		}
		scored := make(map[uint]tagScore, len(shortlists[i]))
		for _, r := range shortlists[i] {
			scored[r.ID] = r
		}
		var rest []uint
		for id := range candidates {
			if _, ok := scored[id]; !ok {
				rest = append(rest, id)
			}
		}
		if len(rest) > 0 {
			sort.Slice(rest, func(a, b int) bool { return rest[a] < rest[b] })
			rows, err := src.score(rest)
			if err != nil {
				continue
			}
			for _, r := range rows {
				scored[r.ID] = r
			}
		}
		for _, r := range scored {
			if r.Score > suggestedTagMinScore {
				src.assign(ensure(r.ID, r.Name), r.Score)
			}
		}
	}

}

// GetSuggestedTags combines distance-weighted neighbors, per-seed tag
// association, and owner-group association. Each source shortlists its best
// scores, then scores every shortlisted candidate, so a candidate receives
// every source's contribution. Evidence counts never depend on those limits.
func (ctx *MahresourcesContext) GetSuggestedTags(resourceId uint, limit int) ([]contracts.SuggestedTag, error) {
	if limit <= 0 {
		limit = suggestedTagsDefaultLimit
	}
	res, err := ctx.GetResource(resourceId)
	if err != nil {
		return nil, err
	}
	excluded := make(map[uint]bool, len(res.Tags))
	seedIDs := make([]uint, 0, len(res.Tags))
	for _, t := range res.Tags {
		if t != nil && !excluded[t.ID] {
			excluded[t.ID] = true
			seedIDs = append(seedIDs, t.ID)
		}
	}
	sort.Slice(seedIDs, func(i, j int) bool { return seedIDs[i] < seedIDs[j] })
	acc := make(map[uint]*suggestAccumulator)
	ensure := func(id uint, name string) *suggestAccumulator {
		if acc[id] == nil {
			acc[id] = &suggestAccumulator{name: name}
		}
		return acc[id]
	}

	var neighborWeight float64
	if sims, err := ctx.getSimilarResourcesLimited(resourceId, suggestedTagsMaxSimilar); err == nil {
		for _, sr := range sims {
			if sr == nil || sr.ID == resourceId {
				continue
			}
			seen := make(map[uint]bool)
			weight := 0.25 // exact dHash fallback has no comparable distance
			if sr.SimilarityDistance != nil {
				weight = math.Exp2(-float64(*sr.SimilarityDistance) / 3)
			}
			for _, tag := range sr.Tags {
				if tag == nil || seen[tag.ID] {
					continue
				}
				seen[tag.ID] = true
				if !excluded[tag.ID] {
					ensure(tag.ID, tag.Name).simWeight += weight
				}
			}
			if len(seen) > 0 {
				neighborWeight += weight
			}
		}
	}

	// Every count and score reads one snapshot, so hits never exceed their evidence
	// and no rate exceeds 1. Association evidence is advisory: if the snapshot
	// cannot begin, the similar-resource signal still stands.
	_ = ctx.withReadSnapshot(func(snap *MahresourcesContext) error {
		snap.scoreAssociations(resourceId, res.OwnerId, seedIDs, ensure, acc)
		return nil
	})

	suggestions := make([]contracts.SuggestedTag, 0, len(acc))
	for id, a := range acc {
		score := suggestedTagWeightSimilar * a.simWeight / (neighborWeight + suggestedTagSimilarityPrior)
		sources := make([]string, 0, 3)
		if a.simWeight > 0 {
			sources = append(sources, "similar")
		}
		if a.co > 0 {
			score += suggestedTagWeightCooccurrence * a.co
			sources = append(sources, "cooccurrence")
		}
		if a.group > 0 {
			score += suggestedTagWeightGroup * a.group
			sources = append(sources, "group")
		}
		if len(sources) == 0 {
			continue
		}
		suggestions = append(suggestions, contracts.SuggestedTag{ID: id, Name: a.name, Score: score, Sources: sources})
	}
	sort.Slice(suggestions, func(i, j int) bool {
		if suggestions[i].Score != suggestions[j].Score {
			return suggestions[i].Score > suggestions[j].Score
		}
		if suggestions[i].Name != suggestions[j].Name {
			return suggestions[i].Name < suggestions[j].Name
		}
		return suggestions[i].ID < suggestions[j].ID
	})
	if len(suggestions) > limit {
		suggestions = suggestions[:limit]
	}
	return suggestions, nil
}
