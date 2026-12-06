package application_context

import (
	"math"
	"sort"

	"gorm.io/gorm"
	"mahresources/contracts"
)

// Scores are evidence-sensitive ranking heuristics, not probabilities. Missing
// sources contribute zero; their weights are never redistributed.
//
// Co-occurrence and group evidence are associations, not frequencies: a tag
// scores by how much more often it appears with the evidence than its base rate
// across a background population, so a tag on nearly every resource ranks below
// one specific to the evidence, however often it co-occurs.
const (
	suggestedTagsDefaultLimit      = 8
	suggestedTagsMaxSimilar        = 50
	suggestedTagsSourceLimit       = 20
	suggestedTagsGroupSourceLimit  = 50
	suggestedTagWeightSimilar      = 0.5
	suggestedTagWeightCooccurrence = 0.3
	suggestedTagWeightGroup        = 0.2
	suggestedTagSimilarityPrior    = 2.0
	suggestedTagPopulationPrior    = 5.0
	suggestedTagBaseRateDiscount   = 0.75
	suggestedTagLocalSupport       = 5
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
			db = db.Where("resources.owner_id IN ?", sf.allowed)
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
		db = db.Where("EXISTS (SELECT 1 FROM resource_tags WHERE resource_id = resources.id)")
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
	err := ctx.suggestionResources(target, owner, seeds).Count(&pop.total).Error
	return pop, err
}

// suggestionTagCounts either selects the top eligible candidates, or fills in
// counts for the entire candidate union. Both paths aggregate in SQL, never per tag.
func (ctx *MahresourcesContext) suggestionTagCounts(target uint, pop *suggestionPopulation, excluded, candidates []uint, limit int) ([]PopularTag, error) {
	var counts []PopularTag
	// Aggregate before joining names: joining tags inside the aggregation lets
	// SQLite cross every tag with every matching resource (millions of probes
	// for common seeds). The grouped subquery bounds name lookups to actual tags.
	var aggregate *gorm.DB
	if len(pop.seeds) > 0 {
		aggregate = ctx.suggestionResources(target, pop.owner, pop.seeds).
			Joins("JOIN resource_tags st ON st.resource_id = resources.id")
	} else {
		// A resource_tags row already makes its resource tagged, so the population's
		// EXISTS probe is redundant here; resource_tags has no resource_id-leading index.
		aggregate = ctx.suggestionScope(ctx.db.Table("resource_tags st").
			Joins("JOIN resources ON resources.id = st.resource_id"), target, pop.owner)
	}
	aggregate = aggregate.Select("st.tag_id AS id, COUNT(*) AS count").Group("st.tag_id")
	if len(excluded) > 0 {
		aggregate = aggregate.Where("st.tag_id NOT IN ?", excluded)
	}
	if candidates != nil {
		aggregate = aggregate.Where("st.tag_id IN ?", candidates)
	}
	db := ctx.db.Table("(?) AS counts", aggregate).
		Joins("JOIN tags t ON t.id = counts.id").
		Select("counts.id AS id, t.name AS name, counts.count AS count")
	if candidates == nil {
		db = db.Order("counts.count DESC, t.name ASC, t.id ASC").Limit(limit)
	}
	return counts, db.Scan(&counts).Error
}

type seedTagCount struct {
	SeedID uint
	ID     uint
	Count  int64
}

// seedPairCounts counts, per seed, the resources of pop carrying both the seed
// and each tag. With candidates nil it keeps each seed's top limit tags, so a
// small seed's associations are not crowded out by a larger seed's.
func (ctx *MahresourcesContext) seedPairCounts(target uint, pop *suggestionPopulation, excluded, candidates []uint, limit int) ([]seedTagCount, error) {
	// resource_tags is keyed (tag_id, resource_id) with no resource_id-leading index,
	// so st must drive and sd be probed by both columns. Left to choose, SQLite
	// nests a scan of st inside every seed row (minutes at 10k seed matches);
	// CROSS JOIN pins that order in SQLite and is an ordinary join elsewhere.
	aggregate := ctx.suggestionScope(ctx.db.Table("resource_tags st").
		Joins("JOIN resources ON resources.id = st.resource_id").
		Joins("CROSS JOIN resource_tags sd"), target, pop.owner).
		Where("sd.resource_id = st.resource_id AND sd.tag_id IN ?", pop.seeds).
		Group("sd.tag_id, st.tag_id")
	if len(excluded) > 0 {
		aggregate = aggregate.Where("st.tag_id NOT IN ?", excluded)
	}
	var rows []seedTagCount
	if candidates != nil {
		err := aggregate.Where("st.tag_id IN ?", candidates).
			Select("sd.tag_id AS seed_id, st.tag_id AS id, COUNT(*) AS count").Scan(&rows).Error
		return rows, err
	}
	ranked := aggregate.Select("sd.tag_id AS seed_id, st.tag_id AS id, COUNT(*) AS count, " +
		"ROW_NUMBER() OVER (PARTITION BY sd.tag_id ORDER BY COUNT(*) DESC, st.tag_id ASC) AS rn")
	err := ctx.db.Table("(?) AS ranked", ranked).
		Select("seed_id, id, count").Where("rn <= ?", limit).Scan(&rows).Error
	return rows, err
}

// seedTotals counts the resources of pop carrying each seed.
func (ctx *MahresourcesContext) seedTotals(target uint, pop *suggestionPopulation) (map[uint]int64, error) {
	var rows []seedTagCount
	err := ctx.suggestionScope(ctx.db.Table("resource_tags sd").
		Joins("JOIN resources ON resources.id = sd.resource_id"), target, pop.owner).
		Where("sd.tag_id IN ?", pop.seeds).
		Select("sd.tag_id AS seed_id, COUNT(*) AS count").Group("sd.tag_id").Scan(&rows).Error
	totals := make(map[uint]int64, len(rows))
	for _, r := range rows {
		totals[r.SeedID] = r.Count
	}
	return totals, err
}

// association estimates a tag's rate within evidence of size n, shrunk toward its
// background rate for small n, minus most of that background rate. A tag no more
// frequent with the evidence than without it keeps only a quarter of its base
// rate, so common tags remain a weak fallback when nothing more specific exists.
func association(hits int64, n int64, background float64) float64 {
	rate := (float64(hits) + suggestedTagPopulationPrior*background) / (float64(n) + suggestedTagPopulationPrior)
	return math.Max(0, rate-suggestedTagBaseRateDiscount*background)
}

// GetSuggestedTags combines distance-weighted neighbors, per-seed tag
// association, and owner-group association. Every denominator includes the full
// evidence population, independent of candidate limits and applied-tag exclusion.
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

	// Populations: the library (every accessible tagged resource), the exact owner
	// group, and the co-occurrence population. Co-occurrence stays in the owner
	// group when it has local support, and its background is then the group; on
	// fallback (or ownerless) both widen to the library.
	var library, group, co *suggestionPopulation
	if res.OwnerId != nil || len(seedIDs) > 0 {
		if pop, err := ctx.suggestionPopulation(resourceId, nil, nil); err == nil {
			library = pop
		}
	}
	if res.OwnerId != nil {
		if pop, err := ctx.suggestionPopulation(resourceId, res.OwnerId, nil); err == nil {
			group = pop
		}
	}
	coLocal := false
	if len(seedIDs) > 0 {
		pop, err := ctx.suggestionPopulation(resourceId, res.OwnerId, seedIDs)
		coLocal = res.OwnerId != nil
		// An error must not widen scope: fallback requires a successful local count.
		if err == nil && res.OwnerId != nil && pop.total < suggestedTagLocalSupport {
			pop, err = ctx.suggestionPopulation(resourceId, nil, seedIDs)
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
	if coBackground == nil {
		co = nil
	}

	// Keep candidates provisional until every source's full count query succeeds.
	// A failed source must not leave zero-evidence candidates in the result.
	candidates := make(map[uint]struct{}, len(acc))
	for id := range acc {
		candidates[id] = struct{}{}
	}
	if group != nil {
		if counts, err := ctx.suggestionTagCounts(resourceId, group, seedIDs, nil, suggestedTagsGroupSourceLimit); err != nil {
			group = nil
		} else {
			for _, c := range counts {
				candidates[c.Id] = struct{}{}
			}
		}
	}
	var seedTotal map[uint]int64
	if co != nil {
		pairs, err := ctx.seedPairCounts(resourceId, co, seedIDs, nil, suggestedTagsSourceLimit)
		if err == nil {
			seedTotal, err = ctx.seedTotals(resourceId, co)
		}
		if err != nil {
			co = nil
		} else {
			for _, p := range pairs {
				candidates[p.ID] = struct{}{}
			}
		}
	}
	candidateIDs := make([]uint, 0, len(candidates))
	for id := range candidates {
		candidateIDs = append(candidateIDs, id)
	}
	sort.Slice(candidateIDs, func(i, j int) bool { return candidateIDs[i] < candidateIDs[j] })

	if len(candidateIDs) > 0 && (group != nil || co != nil) {
		// Base rates: library for the group signal, the co background for co-occurrence.
		rate := func(pop *suggestionPopulation) map[uint]float64 {
			if pop == nil || pop.total == 0 {
				return nil
			}
			counts, err := ctx.suggestionTagCounts(resourceId, pop, seedIDs, candidateIDs, 0)
			if err != nil {
				return nil
			}
			rates := make(map[uint]float64, len(counts))
			for _, c := range counts {
				rates[c.Id] = float64(c.Count) / float64(pop.total)
				// Fills in names for candidates found only by co-occurrence.
				ensure(c.Id, c.Name)
			}
			return rates
		}
		libraryRate := rate(library)
		coRate := libraryRate
		if coLocal {
			coRate = rate(group)
		}
		// Without library base rates the group keeps only its role as the local
		// co-occurrence background; its candidates then carry no evidence and drop.
		if group != nil && libraryRate != nil {
			if counts, err := ctx.suggestionTagCounts(resourceId, group, seedIDs, candidateIDs, 0); err == nil {
				for _, c := range counts {
					ensure(c.Id, c.Name).group = association(int64(c.Count), group.total, libraryRate[c.Id])
				}
			}
		}
		if co != nil && coRate != nil {
			if pairs, err := ctx.seedPairCounts(resourceId, co, seedIDs, candidateIDs, 0); err == nil {
				for _, p := range pairs {
					if a := acc[p.ID]; a != nil {
						a.co = math.Max(a.co, association(p.Count, seedTotal[p.SeedID], coRate[p.ID]))
					}
				}
			}
		}
	}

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
