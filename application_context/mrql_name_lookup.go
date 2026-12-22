package application_context

import (
	"context"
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
	if len(wanted) <= limit || len(name) > maxLookupNameBytes {
		return ""
	}
	with, visible, args := ctx.mrqlNameSource(kind)
	statement := with + "SELECT t.name FROM " + mrqlNameTables[kind].table +
		" t WHERE LENGTH(t.name) BETWEEN ? AND ?" + visible
	// The CTE's bind comes first, then the length window.
	args = append(args, len(wanted)-limit, len(wanted)+limit)

	db := ctx.nameLookupDB(reqCtx)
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
		var candidates []string
		passArgs := append(append(append([]any{}, args...), pass.args...), maxSuggestionCandidates)
		if err := db.Raw(statement+pass.where+" LIMIT ?", passArgs...).Scan(&candidates).Error; err != nil {
			return ""
		}
		if best := closestName(wanted, candidates, limit); best != "" {
			return best
		}
	}
	return ""
}

// closestName picks the candidate within limit edits of wanted (lowercase),
// ties going to the same first letter and then to alphabetical order.
func closestName(wanted []rune, candidates []string, limit int) string {
	best, bestDistance, bestFirst := "", limit+1, false
	for _, candidate := range candidates {
		runes := []rune(strings.ToLower(candidate))
		distance := editDistance(wanted, runes, limit)
		if distance > limit || distance > bestDistance {
			continue
		}
		first := len(runes) > 0 && runes[0] == wanted[0]
		if distance == bestDistance && (bestFirst && !first || bestFirst == first && candidate >= best) {
			continue
		}
		best, bestDistance, bestFirst = candidate, distance, first
	}
	return best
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
		current[0] = i
		lowest := i
		for j := 1; j <= len(b); j++ {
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
		if lowest > limit {
			return limit + 1
		}
		before, previous, current = previous, current, before
	}
	return min(previous[len(b)], limit+1)
}
