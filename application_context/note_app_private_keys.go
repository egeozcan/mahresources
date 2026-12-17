package application_context

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"gorm.io/gorm"

	"mahresources/models"
	"mahresources/mrql"
)

// Private fields and query grants. A private field is write-only: visitors never
// read it. A query grant reads notes by their Meta, so two things keep a private
// key out of its answers: the key is dropped from every row, and no $param may be
// compared against it, because the rows that match a probed value would show the
// value anyway.

// appMetaKey is the top-level meta key a field path names: "meta.email" and
// "meta.email.x" are both "email". Anything else is "".
func appMetaKey(field string) string {
	if len(field) <= len("meta.") || !strings.EqualFold(field[:len("meta.")], "meta.") {
		return ""
	}
	key, _, _ := strings.Cut(field[len("meta."):], ".")
	return key
}

// appQueryWhereMetaKeys returns every meta key the query's filter references,
// whatever the operator and whatever the value is (a fixed literal, a $param, a
// list, IS EMPTY). A filter on a private key is an oracle even when the value is
// fixed: which rows match shows the value although the key is dropped from every
// row. A query that does not parse yields none; the dispatcher refuses it anyway.
func appQueryWhereMetaKeys(q *AppQueryConfig) []string {
	parsed, err := mrql.Parse(q.MRQL)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var keys []string
	var walk func(n mrql.Node)
	add := func(f *mrql.FieldExpr) {
		if f == nil {
			return
		}
		if k := appMetaKey(f.Name()); k != "" && !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	walk = func(n mrql.Node) {
		switch x := n.(type) {
		case *mrql.BinaryExpr:
			walk(x.Left)
			walk(x.Right)
		case *mrql.NotExpr:
			walk(x.Expr)
		case *mrql.ComparisonExpr:
			add(x.Field)
		case *mrql.InExpr:
			add(x.Field)
		case *mrql.IsExpr:
			add(x.Field)
		}
	}
	walk(parsed.Where)
	sort.Strings(keys)
	return keys
}

// appQueryOrderMetaKeys returns the meta keys a query sorts by. A fixed sort on a
// private key shows the ranking of its values even with the key dropped from
// every row. A query that does not parse yields none.
func appQueryOrderMetaKeys(q *AppQueryConfig) []string {
	parsed, err := mrql.Parse(q.MRQL)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var keys []string
	for _, ob := range parsed.OrderBy {
		if ob.Field == nil {
			continue
		}
		if k := appMetaKey(ob.Field.Name()); k != "" && !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

// appQueryPrivateConflicts lists the meta keys the query projects, filters on or
// sorts by, that are in private. Sorted, each key once.
func appQueryPrivateConflicts(q *AppQueryConfig, private map[string]bool) []string {
	seen := map[string]bool{}
	var out []string
	add := func(k string) {
		if k != "" && private[k] && !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	for _, f := range q.Fields {
		add(appMetaKey(f))
	}
	for _, k := range appQueryWhereMetaKeys(q) {
		add(k)
	}
	for _, k := range appQueryOrderMetaKeys(q) {
		add(k)
	}
	sort.Strings(out)
	return out
}

// noteAppEntryPrivateKeys returns, for each of the notes that is an entry of a
// collection grant, the keys that grant declares private. It follows the entry,
// not its group: an entry moved out of the collection's group is still the
// grant's entry. Every state of the grant counts, so pausing or removing the
// approval does not reopen the key.
func (ctx *MahresourcesContext) noteAppEntryPrivateKeys(noteIDs []uint) (map[uint]map[string]bool, error) {
	out := map[uint]map[string]bool{}
	if len(noteIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		NoteID  uint
		GrantID uint
	}
	if err := ctx.unscopedDB().Model(&models.AppEntry{}).Select("note_id, grant_id").
		Where("note_id IN ?", noteIDs).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return out, nil
	}
	grantIDs := map[uint]bool{}
	for _, r := range rows {
		grantIDs[r.GrantID] = true
	}
	ids := make([]uint, 0, len(grantIDs))
	for id := range grantIDs {
		ids = append(ids, id)
	}
	privateOf, err := ctx.noteAppCollectionPrivateKeys(ids)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		for _, k := range privateOf[r.GrantID] {
			if out[r.NoteID] == nil {
				out[r.NoteID] = map[string]bool{}
			}
			out[r.NoteID][k] = true
		}
	}
	return out, nil
}

// noteAppCollectionPrivateKeys returns the private keys each collection grant
// declares, in any state, for the given grant ids.
func (ctx *MahresourcesContext) noteAppCollectionPrivateKeys(grantIDs []uint) (map[uint][]string, error) {
	out := map[uint][]string{}
	if len(grantIDs) == 0 {
		return out, nil
	}
	var grants []models.NoteAppGrant
	if err := ctx.unscopedDB().Where("id IN ? AND kind = ?", grantIDs, models.NoteAppGrantKindCollection).Find(&grants).Error; err != nil {
		return nil, err
	}
	for _, gr := range grants {
		g, err := AppGrantFromStored(gr.Name, gr.Kind, gr.Label, json.RawMessage(gr.Config))
		if err != nil || g.Collection == nil {
			continue
		}
		out[gr.ID] = g.Collection.PrivateFieldNames()
	}
	return out, nil
}

// noteAppScopedEntryPrivateKeys returns the keys that are private in a
// collection grant (any state) with at least one entry whose note now sits inside
// the query's scope (anywhere for "everything"). An entry follows its grant when
// it is moved, so a collection in one group can have private entries in another.
// It reads grants and entries only, never the rows a query matched, so a check
// built on it gives the same answer whether or not anything matched.
func (ctx *MahresourcesContext) noteAppScopedEntryPrivateKeys(scopeGroupID uint, everything bool) (map[string]bool, error) {
	q := ctx.unscopedDB().Model(&models.AppEntry{}).Joins("JOIN notes ON notes.id = app_entries.note_id")
	if !everything {
		// The same uncapped subtree CTE the visitor's MRQL query confines
		// with: a materialised list stops at collectSubtreeGroupIDs' cap, and
		// a private entry past it would go unchecked while the query reads it.
		q = q.Where("notes.owner_id IN ("+mrql.SubtreeCTE+")", scopeGroupID)
	}
	var grantIDs []uint
	if err := q.Distinct().Pluck("app_entries.grant_id", &grantIDs).Error; err != nil {
		return nil, err
	}
	privateOf, err := ctx.noteAppCollectionPrivateKeys(grantIDs)
	if err != nil {
		return nil, err
	}
	keys := map[string]bool{}
	for _, ks := range privateOf {
		for _, k := range ks {
			keys[k] = true
		}
	}
	return keys, nil
}

// noteAppQueryPrivateProblem is the text for a query grant that projects, or is
// probed through a $param on, a key that is private in a collection grant it
// reaches. Empty when there is none.
func (ctx *MahresourcesContext) noteAppQueryPrivateProblem(noteID, blockID uint, q *AppQueryConfig) string {
	private, label, err := ctx.noteAppQueryReachablePrivate(noteID, blockID, q)
	if err != nil {
		return ""
	}
	conflicts := appQueryPrivateConflicts(q, private)
	if len(conflicts) == 0 {
		return ""
	}
	parts := make([]string, len(conflicts))
	for i, k := range conflicts {
		parts[i] = fmt.Sprintf("meta.%s (private in '%s')", k, label[k])
	}
	return "This query now projects a private field: " + strings.Join(parts, ", ") + ". Visitors never see it; remove it from the query."
}

// noteAppQueryReachablePrivate returns the private keys of every collection
// grant outside blockID that the query could reach, and a grant label for each.
func (ctx *MahresourcesContext) noteAppQueryReachablePrivate(noteID, blockID uint, q *AppQueryConfig) (map[string]bool, map[string]string, error) {
	fields, err := ctx.NoteAppGrantEnv().PrivateFieldsElsewhere(noteID, blockID, q.ScopeGroupID, q.Scope == AppScopeEverything)
	if err != nil {
		return nil, nil, err
	}
	private := map[string]bool{}
	label := map[string]string{}
	for _, f := range fields {
		private[f.Field] = true
		if _, ok := label[f.Field]; !ok {
			label[f.Field] = f.Grant
		}
	}
	return private, label, nil
}

// noteAppDemoteInterleave lets a test change a grant on the transaction's own
// handle between the judgment and the write of a demote (a second connection
// would wait on the writer lock the transaction holds).
var noteAppDemoteInterleave func(db *gorm.DB, grantID uint)

// noteAppDemoteConflictingQueries moves to pending every enabled query grant in
// a block other than exceptBlockID that now projects, or is probed on, a private
// key of a collection grant it reaches, and returns the names it moved. The
// version goes up, so an approval prepared before sees the change. Called after
// a collection grant was saved or approved: saving a query validates against the
// private fields that already exist, and this is the same check the other way.
//
// Lock order: the caller already holds its own block row (and, on approve, the
// note row), and this writes grant rows of other blocks without taking those
// blocks' rows. Two saves in different blocks can therefore reach the same
// foreign grant from opposite ends. The grants are visited in ascending grant
// id, so two such calls take any shared pair in the same order, and each write
// is conditional on the version that was judged (DemoteNoteAppGrantToPending):
// a grant that changed since is read again and judged again, never overwritten
// from a stale read.
func (ctx *MahresourcesContext) noteAppDemoteConflictingQueries(db *gorm.DB, exceptBlockID uint) ([]string, error) {
	type row struct {
		models.NoteAppGrant
		NoteID uint
	}
	var rows []row
	if err := db.Table("note_app_grants AS g").Select("g.*, b.note_id AS note_id").
		Joins("JOIN note_blocks AS b ON b.id = g.block_id").
		Where("g.kind = ? AND g.state = ? AND g.block_id <> ?", models.NoteAppGrantKindQuery, models.NoteAppGrantEnabled, exceptBlockID).
		Order("g.id ASC").Scan(&rows).Error; err != nil {
		return nil, err
	}
	var moved []string
	for _, r := range rows {
		// A grant that changed under this write is judged again at its new
		// version; the loop is bounded so a grant being rewritten without pause
		// cannot hold the save.
		for attempt := 0; attempt < 4; attempt++ {
			g, err := AppGrantFromStored(r.Name, r.Kind, r.Label, json.RawMessage(r.Config))
			if err != nil || g.Query == nil {
				break
			}
			private, _, err := ctx.noteAppQueryReachablePrivate(r.NoteID, r.BlockID, g.Query)
			if err != nil {
				return nil, err
			}
			if len(appQueryPrivateConflicts(g.Query, private)) == 0 {
				break
			}
			if noteAppDemoteInterleave != nil {
				noteAppDemoteInterleave(db, r.ID)
			}
			done, err := DemoteNoteAppGrantToPending(db, r.ID, r.Version)
			if err != nil {
				return nil, err
			}
			if done {
				moved = append(moved, r.Name)
				break
			}
			var cur models.NoteAppGrant
			res := db.Where("id = ? AND state = ?", r.ID, models.NoteAppGrantEnabled).Limit(1).Find(&cur)
			if res.Error != nil {
				return nil, res.Error
			}
			if res.RowsAffected == 0 || cur.Kind != models.NoteAppGrantKindQuery {
				break // no longer an enabled query grant: nothing to demote
			}
			r.NoteAppGrant = cur
		}
	}
	return moved, nil
}
