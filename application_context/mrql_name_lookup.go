package application_context

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"mahresources/mrql"
)

// MRQLNameLookupTimeout bounds all the lookups made for one query's hints, or
// for the suggestion in one scope error. A lookup that runs out of time gives
// no answer: a hint is advice, and never worth waiting for.
var MRQLNameLookupTimeout = 100 * time.Millisecond

const (
	// maxLookupNames bounds the names of one table checked for one query.
	// SQLite allows 500 terms in a compound SELECT.
	maxLookupNames = 200
	// maxLookupNameBytes skips a value too long to be a name.
	maxLookupNameBytes = 1024
	// maxSuggestionCandidates bounds the names compared for one suggestion.
	maxSuggestionCandidates = 20000
	// maxSuggestionRunes is the longest name a suggestion is looked for:
	// comparing two names costs time in proportion to their length.
	maxSuggestionRunes = 200
	// suggestionCheckEvery is how many names are compared between two looks at
	// the time.
	suggestionCheckEvery = 256
	// maxSmallSubtree is the largest subtree that a confined principal's name
	// lookup reads from its root down. In a larger one, names are looked up
	// first and only the groups found are tested.
	maxSmallSubtree      = 2000
	maxSmallSubtreeDepth = 20
)

type mrqlNameTable struct {
	table string
	noun  string
}

// mrqlNameTables are the tables behind mrql.NameKind.
var mrqlNameTables = map[mrql.NameKind]mrqlNameTable{
	mrql.NameTag:              {"tags", "tag"},
	mrql.NameGroup:            {"groups", "group"},
	mrql.NameCategory:         {"categories", "category"},
	mrql.NameResourceCategory: {"resource_categories", "resource category"},
	mrql.NameNoteType:         {"note_types", "note type"},
}

// mrqlNameSource is the FROM of a name lookup: the named table as t, and for
// groups only those the principal may see. The confinement is written into the
// statement because the MRQL endpoints' handle carries no ORM scope filter.
// Tags, categories and note types belong to everyone.
func (ctx *MahresourcesContext) mrqlNameSource(kind mrql.NameKind) (with, visible string, args []any) {
	if kind != mrql.NameGroup {
		return "", "", nil
	}
	root, forced, deny := ctx.principalForcedScope()
	if deny {
		return "", " AND 1 = 0", nil
	}
	if !forced {
		return "", "", nil
	}
	return mrql.SubtreeCTEDefinition + " ", " AND t.id IN (SELECT id FROM scope_tree)", []any{root}
}

// nameLookupDB is a handle for one lookup. A timeout is expected here and is
// not worth a line in the log.
func (ctx *MahresourcesContext) nameLookupDB(reqCtx context.Context) *gorm.DB {
	return ctx.db.Session(&gorm.Session{NewDB: true, Logger: logger.Discard}).WithContext(reqCtx)
}

// subtreeIsLarge reports whether the subtree at root holds more than
// maxSmallSubtree groups or is deeper than maxSmallSubtreeDepth. It reads level
// by level with a limit, because a recursive query collects all the children of
// the rows it returns before it can stop.
func subtreeIsLarge(db *gorm.DB, root uint) (bool, error) {
	seen := map[uint]bool{root: true}
	level := []uint{root}
	for depth := 0; len(level) > 0; depth++ {
		if depth == maxSmallSubtreeDepth {
			return true, nil
		}
		var children []uint
		if err := db.Raw("SELECT id FROM groups WHERE owner_id IN ? LIMIT ?", level, maxSmallSubtree+1).Scan(&children).Error; err != nil {
			return false, err
		}
		level = level[:0]
		for _, id := range children {
			if !seen[id] {
				seen[id] = true
				level = append(level, id)
			}
		}
		if len(seen) > maxSmallSubtree {
			return true, nil
		}
	}
	return false, nil
}

// missingMRQLNames returns which of names no visible row carries, compared as
// MRQL compares names. A group outside the principal's subtree counts as
// missing.
func (ctx *MahresourcesContext) missingMRQLNames(reqCtx context.Context, kind mrql.NameKind, names []string) ([]string, error) {
	if len(names) == 0 {
		return nil, nil
	}
	if len(names) > maxLookupNames {
		names = names[:maxLookupNames]
	}
	if root, forced, _ := ctx.principalForcedScope(); forced && kind == mrql.NameGroup {
		visible, err := mrql.VisibleGroupNames(ctx.nameLookupDB(reqCtx), root, names)
		if err != nil {
			return nil, err
		}
		return slices.DeleteFunc(slices.Clone(names), func(name string) bool { return visible[name] }), nil
	}
	with, visible, args := ctx.mrqlNameSource(kind)
	for _, name := range names {
		args = append(args, name)
	}
	values := "SELECT CAST(? AS TEXT) AS n" + strings.Repeat(" UNION ALL SELECT CAST(? AS TEXT)", len(names)-1)
	var missing []string
	err := ctx.nameLookupDB(reqCtx).Raw(with+"SELECT v.n FROM ("+values+") v WHERE NOT EXISTS (SELECT 1 FROM "+
		mrqlNameTables[kind].table+" t WHERE LOWER(t.name) = LOWER(v.n)"+visible+")", args...).Scan(&missing).Error
	return missing, err
}

// closestMRQLName returns the visible name nearest to a missing one, or "" when
// none is close enough to be a likely typo.
func (ctx *MahresourcesContext) closestMRQLName(reqCtx context.Context, kind mrql.NameKind, name string) string {
	wanted := []rune(strings.ToLower(name))
	limit := 2
	if len(wanted) < 5 {
		limit = 1
	}
	if len(wanted) <= limit || len(wanted) > maxSuggestionRunes {
		return ""
	}
	db := ctx.nameLookupDB(reqCtx)
	with, visible, args := ctx.mrqlNameSource(kind)
	// largeRoot is the scope root when its subtree is too large to be read here.
	// The names then come from all groups, and each is tested before it is used.
	largeRoot := uint(0)
	if root, forced, _ := ctx.principalForcedScope(); forced && kind == mrql.NameGroup {
		large, err := subtreeIsLarge(db, root)
		if err != nil {
			return ""
		}
		if large {
			largeRoot, with, visible, args = root, "", "", nil
		}
	}
	statement := with + "SELECT t.id, t.name FROM " + mrqlNameTables[kind].table +
		" t WHERE LENGTH(t.name) BETWEEN ? AND ?" + visible
	// The CTE's bind comes first, then the length window.
	args = append(args, len(wanted)-limit, len(wanted)+limit)

	// Most typos keep the first letter, and that range has an index. The second
	// pass reads the names in the length window, whatever they start with.
	passes := []struct {
		where string
		args  []any
	}{
		{" AND LOWER(t.name) >= ? AND LOWER(t.name) < ?", []any{string(wanted[0]), string(wanted[0] + 1)}},
		{"", nil},
	}
	for _, pass := range passes {
		var candidates []nameCandidate
		passArgs := append(append(append([]any{}, args...), pass.args...), maxSuggestionCandidates)
		if err := db.Raw(statement+pass.where+" LIMIT ?", passArgs...).Scan(&candidates).Error; err != nil {
			return ""
		}
		closest := closestNames(reqCtx, wanted, candidates, limit)
		if largeRoot != 0 {
			var err error
			if closest, err = visibleCandidates(db, largeRoot, closest); err != nil {
				return ""
			}
		}
		if len(closest) > 0 {
			return closest[0].Name
		}
	}
	return ""
}

// nameCandidate is a row whose name may be suggested.
type nameCandidate struct {
	ID   uint
	Name string
}

// visibleCandidates keeps the first groups that lie in root's subtree. It tests
// a bounded number: a suggestion may be missed, and a hidden name is never used.
func visibleCandidates(db *gorm.DB, root uint, candidates []nameCandidate) ([]nameCandidate, error) {
	candidates = candidates[:min(len(candidates), maxLookupNames)]
	ids := make([]uint, len(candidates))
	for i, candidate := range candidates {
		ids[i] = candidate.ID
	}
	within, err := mrql.GroupsWithin(db, root, ids)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(candidates, func(c nameCandidate) bool { return !within[c.ID] }), nil
}

// closestNames returns the candidates within limit edits of wanted (lowercase),
// nearest first, ties going to the same first letter and then to alphabetical
// order. It returns none once reqCtx has ended.
func closestNames(reqCtx context.Context, wanted []rune, candidates []nameCandidate, limit int) []nameCandidate {
	type match struct {
		nameCandidate
		distance   int
		otherFirst int
	}
	var matches []match
	for i, candidate := range candidates {
		if i%suggestionCheckEvery == 0 && reqCtx.Err() != nil {
			return nil
		}
		runes := []rune(strings.ToLower(candidate.Name))
		distance := editDistance(wanted, runes, limit)
		if distance > limit {
			continue
		}
		m := match{nameCandidate: candidate, distance: distance}
		if len(runes) == 0 || runes[0] != wanted[0] {
			m.otherFirst = 1
		}
		matches = append(matches, m)
	}
	slices.SortFunc(matches, func(a, b match) int {
		return cmp.Or(cmp.Compare(a.distance, b.distance), cmp.Compare(a.otherFirst, b.otherFirst), cmp.Compare(a.Name, b.Name))
	})
	closest := make([]nameCandidate, len(matches))
	for i, m := range matches {
		closest[i] = m.nameCandidate
	}
	return closest
}

// editDistance counts the insertions, deletions, substitutions and swaps of
// neighbouring letters between a and b, or returns limit+1 once it is known to
// be more than limit.
func editDistance(a, b []rune, limit int) int {
	if diff := len(a) - len(b); diff > limit || -diff > limit {
		return limit + 1
	}
	before, previous, current := make([]int, len(b)+1), make([]int, len(b)+1), make([]int, len(b)+1)
	for j := range previous {
		previous[j] = j
	}
	for i := 1; i <= len(a); i++ {
		// A cell further than limit from the diagonal is worth more than limit,
		// so only the band around it is counted, with a wall on each side.
		from, to := max(1, i-limit), min(len(b), i+limit)
		current[from-1] = limit + 1
		if from == 1 {
			current[0] = i
		}
		lowest := current[from-1]
		for j := from; j <= to; j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			current[j] = min(previous[j]+1, current[j-1]+1, previous[j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				current[j] = min(current[j], before[j-2]+1)
			}
			lowest = min(lowest, current[j])
		}
		if to < len(b) {
			current[to+1] = limit + 1
		}
		if lowest > limit {
			return limit + 1
		}
		before, previous, current = previous, current, before
	}
	return min(previous[len(b)], limit+1)
}
