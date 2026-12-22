package mrql

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"gorm.io/gorm"
)

// scopeLookupChunk bounds the values bound in one lookup statement.
const scopeLookupChunk = 500

// scopeMatch is a group with the name or ID that was looked up.
type scopeMatch struct {
	ID         uint
	Lowered    string
	CategoryID *uint
	OwnerID    *uint
}

// ScopeLookup finds the groups that scope values name, and remembers them, so
// that a request which translates one filter several times reads each group
// once. Names are found through the index on groups first, and only the groups
// found are tested against the caller's subtree. Its cost therefore follows the
// number of names, and not the size of the subtree.
type ScopeLookup struct {
	allowedRoot uint

	mu    sync.Mutex
	names map[string][]scopeMatch // by the name as written; empty for none
	ids   map[uint]bool
}

// NewScopeLookup returns a lookup for one caller. allowedRoot, when non-zero, is
// a confined caller's scope root: a group outside its subtree reads as one that
// does not exist.
func NewScopeLookup(allowedRoot uint) *ScopeLookup {
	return &ScopeLookup{allowedRoot: allowedRoot, names: map[string][]scopeMatch{}, ids: map[uint]bool{}}
}

// Condition returns the IDs of the groups cond names, or the error about the
// first value that names none or several. The scope conditions of the whole
// query q, when given, are looked up with it.
func (l *ScopeLookup) Condition(db *gorm.DB, q *Query, cond *ScopeCondition) ([]uint, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	values := slices.Clone(cond.Values)
	visitScopeConditions(q, func(other *ScopeCondition) { values = append(values, other.Values...) })
	if err := l.load(db, values); err != nil {
		return nil, err
	}
	ids := make([]uint, 0, len(cond.Values))
	for _, value := range cond.Values {
		id, err := l.group(value, "scope = <id>")
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// load reads the groups of the values not looked up before. Nothing is
// remembered when a statement fails.
func (l *ScopeLookup) load(db *gorm.DB, values []Node) error {
	var names []string
	var ids []uint
	for _, value := range values {
		switch v := value.(type) {
		case *StringLiteral:
			if _, known := l.names[v.Value]; !known {
				names = append(names, v.Value)
			}
		case *NumberLiteral:
			if _, known := l.ids[uint(v.Value)]; !known {
				ids = append(ids, uint(v.Value))
			}
		}
	}
	slices.Sort(names)
	names = slices.Compact(names)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	matches, err := groupsNamed(db, l.allowedRoot, names)
	if err != nil {
		return fmt.Errorf("scope resolution failed: %w", err)
	}
	present, err := groupsPresent(db, l.allowedRoot, ids)
	if err != nil {
		return fmt.Errorf("scope resolution failed: %w", err)
	}
	for _, name := range names {
		l.names[name] = matches[name]
	}
	for _, id := range ids {
		l.ids[id] = present[id]
	}
	return nil
}

// group returns the one group a loaded value names. byID is how the caller
// writes a scope by ID, for the message about an ambiguous name.
func (l *ScopeLookup) group(value Node, byID string) (uint, error) {
	switch v := value.(type) {
	case *NumberLiteral:
		id := uint(v.Value)
		if !l.ids[id] {
			return 0, scopeNotFound(fmt.Sprintf("id %d", id), v.Token, l.allowedRoot)
		}
		return id, nil

	case *StringLiteral:
		matches := l.names[v.Value]
		if len(matches) == 1 {
			return matches[0].ID, nil
		}
		if len(matches) > 1 {
			return 0, ambiguousScope(v, matches, l.allowedRoot, byID)
		}
		missing := scopeNotFound(strconv.Quote(v.Value), v.Token, l.allowedRoot)
		missing.MissingName = v.Value
		if strings.EqualFold(v.Value, "root") {
			// A word of the shortcodes' scope attribute, but a name in a query.
			missing.Message += `; for the current root group use the attribute scope="root"`
		}
		return 0, missing

	default:
		return 0, fmt.Errorf("unexpected scope value type: %T", value)
	}
}

// ambiguousScope lists the groups that share a name. The scope root's own
// parent lies outside a confined caller's subtree, so it is left out (#158).
func ambiguousScope(v *StringLiteral, matches []scopeMatch, allowedRoot uint, byID string) *ScopeError {
	var lines []string
	for _, m := range matches {
		line := fmt.Sprintf("  - id=%d", m.ID)
		if m.CategoryID != nil {
			line += fmt.Sprintf(", categoryId=%d", *m.CategoryID)
		}
		if m.OwnerID != nil && (allowedRoot == 0 || m.ID != allowedRoot) {
			line += fmt.Sprintf(", parentId=%d", *m.OwnerID)
		}
		lines = append(lines, line)
	}
	return &ScopeError{
		Message: fmt.Sprintf("ambiguous scope %q: found %d groups:\n%s\nUse %s to specify which group.",
			v.Value, len(matches), strings.Join(lines, "\n"), byID),
		Pos:    v.Token.Pos,
		Length: v.Token.Length,
	}
}

// VisibleGroupNames returns which of names a group carries that the caller may
// see, compared as a scope compares names.
func VisibleGroupNames(db *gorm.DB, allowedRoot uint, names []string) (map[string]bool, error) {
	matches, err := groupsNamed(db, allowedRoot, names)
	if err != nil {
		return nil, err
	}
	visible := make(map[string]bool, len(matches))
	for name, groups := range matches {
		visible[name] = len(groups) > 0
	}
	return visible, nil
}

// groupsNamed returns the visible groups with each of the distinct names, by ID.
// The database lowercases the names too, because it and Go disagree on some.
func groupsNamed(db *gorm.DB, allowedRoot uint, names []string) (map[string][]scopeMatch, error) {
	found := make(map[string][]scopeMatch, len(names))
	for chunk := range slices.Chunk(names, scopeLookupChunk) {
		args := make([]any, len(chunk))
		for i, name := range chunk {
			args[i] = name
		}
		rows := make([]string, len(chunk))
		for i := range chunk {
			rows[i] = fmt.Sprintf("(%d, CAST(? AS TEXT))", i)
		}
		var wanted []struct {
			N       int
			Lowered string
		}
		if err := db.Raw("WITH wanted(n, name) AS (VALUES "+strings.Join(rows, ", ")+") SELECT n, LOWER(name) AS lowered FROM wanted", args...).
			Scan(&wanted).Error; err != nil {
			return nil, err
		}
		lowered := make([]string, 0, len(wanted))
		for _, w := range wanted {
			lowered = append(lowered, w.Lowered)
		}
		slices.Sort(lowered)
		var matches []scopeMatch
		if err := db.Raw("SELECT id, LOWER(name) AS lowered, category_id, owner_id FROM groups WHERE LOWER(name) IN ?", slices.Compact(lowered)).
			Scan(&matches).Error; err != nil {
			return nil, err
		}
		if allowedRoot > 0 {
			ids := make([]uint, 0, len(matches))
			for _, m := range matches {
				ids = append(ids, m.ID)
			}
			visible, err := GroupsWithin(db, allowedRoot, ids)
			if err != nil {
				return nil, err
			}
			matches = slices.DeleteFunc(matches, func(m scopeMatch) bool { return !visible[m.ID] })
		}
		slices.SortFunc(matches, func(a, b scopeMatch) int { return cmp.Compare(a.ID, b.ID) })
		byName := map[string][]scopeMatch{}
		for _, m := range matches {
			byName[m.Lowered] = append(byName[m.Lowered], m)
		}
		for _, w := range wanted {
			found[chunk[w.N]] = byName[w.Lowered]
		}
	}
	return found, nil
}

// groupsPresent returns which of ids are groups the caller may see.
func groupsPresent(db *gorm.DB, allowedRoot uint, ids []uint) (map[uint]bool, error) {
	if allowedRoot > 0 {
		return GroupsWithin(db, allowedRoot, ids)
	}
	present := make(map[uint]bool, len(ids))
	for chunk := range slices.Chunk(ids, scopeLookupChunk) {
		var found []uint
		if err := db.Raw("SELECT id FROM groups WHERE id IN ?", chunk).Scan(&found).Error; err != nil {
			return nil, err
		}
		for _, id := range found {
			present[id] = true
		}
	}
	return present, nil
}

// ancestorsCTE reads some groups and every group above them, each once, and
// stops at a root. UNION ends it on a cycle, as in SubtreeCTE.
const ancestorsCTE = `WITH RECURSIVE ancestors(id, owner_id) AS (
	SELECT id, owner_id FROM groups WHERE id IN ?
	UNION
	SELECT g.id, g.owner_id FROM ancestors a CROSS JOIN groups g WHERE g.id = a.owner_id AND a.id <> ?
) SELECT id, owner_id FROM ancestors`

// GroupsWithin returns which of ids are in the subtree SubtreeCTE reads from
// allowedRoot. It walks up from each group instead of reading the subtree, so a
// few groups are tested quickly however large the subtree is.
func GroupsWithin(db *gorm.DB, allowedRoot uint, ids []uint) (map[uint]bool, error) {
	within := make(map[uint]bool, len(ids))
	if allowedRoot == 0 {
		return within, nil
	}
	for chunk := range slices.Chunk(ids, scopeLookupChunk) {
		var groups []struct {
			ID      uint
			OwnerID *uint
		}
		if err := db.Raw(ancestorsCTE, chunk, allowedRoot).Scan(&groups).Error; err != nil {
			return nil, err
		}
		owners := make(map[uint]uint, len(groups))
		for _, g := range groups {
			owners[g.ID] = 0
			if g.OwnerID != nil {
				owners[g.ID] = *g.OwnerID
			}
		}
		known := make(map[uint]bool, len(groups))
		for _, id := range chunk {
			var path []uint
			answer := false
			for at := id; ; at = owners[at] {
				if _, exists := owners[at]; !exists {
					break
				}
				if at == allowedRoot {
					answer = true
					break
				}
				if seen, ok := known[at]; ok {
					answer = seen
					break
				}
				known[at] = false // until the walk ends; a cycle stops here
				path = append(path, at)
			}
			for _, at := range path {
				known[at] = answer
			}
			within[id] = answer
		}
	}
	return within, nil
}
