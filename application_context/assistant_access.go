package application_context

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"gorm.io/gorm"

	"mahresources/auth"
	"mahresources/models"
)

// What the assistant may read (docs/adr/0016). A person adds items to a chat;
// bindAssistantReach turns them into the one context every tool of the
// assistant reads through. It is the only place that makes such a context, which
// internal/arch/assistant_reach_test.go pins.
//
// The bound context has two locks. Its database handle carries a scopeFilter
// with reach set, so every ORM statement is confined to the reach and every
// write fails. Its principal is a guest without a group, which everything that
// reads around the ORM (MRQL, search, tree queries) already answers with
// nothing. A reader that knows neither shows nothing.

// AssistantAccessItem is one thing a person added to a chat. Related adds what
// it links to and what links to it, one step out from the whole tree of a group.
type AssistantAccessItem struct {
	Kind    string `json:"kind"`
	ID      uint   `json:"id"`
	Related bool   `json:"related"`
}

// KnownAssistantAccess reports whether kind is one of models.AssistantAccess….
func KnownAssistantAccess(kind string) bool { return assistantKindWords[kind] != "" }

// maxAssistantRows is the most single rows (added, tagged or linked entities) a
// reach may hold beside its trees.
var maxAssistantRows = 200_000

var (
	// ErrAssistantReachTooLarge refuses access to more single rows than that.
	ErrAssistantReachTooLarge = errors.New("that is more than one chat can take in")
	// ErrAssistantAccessUnavailable is an item that does not exist, or that the
	// person may not see. The two are one error.
	ErrAssistantAccessUnavailable = errors.New("that item does not exist or you cannot see it")
	errReachReadOnly              = errors.New("the assistant's reading context cannot write")
)

// assistantReach is what a chat's access resolves to at one moment.
type assistantReach struct {
	// ctx is the context the assistant reads through.
	ctx *MahresourcesContext
	// roots are the added groups, whose trees are readable.
	roots []uint
}

// bindAssistantReach resolves items to a reach. ctx is bound to the person, and
// every id is read through it, so the reach never holds more than they can see.
// Items that are gone, or that the person no longer sees, add nothing.
func (ctx *MahresourcesContext) bindAssistantReach(parent context.Context, items []AssistantAccessItem) (*assistantReach, error) {
	person := ctx.WithParentContext(parent)
	rows := map[string][]uint{}
	add := func(table string, ids []uint) error {
		rows[table] = append(rows[table], ids...)
		if len(rows["groups"])+len(rows["notes"])+len(rows["resources"]) > maxAssistantRows {
			return ErrAssistantReachTooLarge
		}
		return nil
	}

	var roots, trees []uint
	var linked linkBase
	for _, item := range items {
		single := linkBase{}
		switch item.Kind {
		case models.AssistantAccessGroup:
			if visible, err := person.entityVisibleChecked(&models.Group{}, item.ID); err != nil {
				return nil, err
			} else if !visible {
				continue
			}
			// The descendants of a group the person sees are theirs to see too.
			tree, err := person.collectSubtreeGroupIDs(item.ID)
			if err != nil {
				return nil, err
			}
			roots = append(roots, item.ID)
			trees = append(trees, tree...)
			single.trees = tree
		case models.AssistantAccessNote, models.AssistantAccessResource:
			visible, err := person.entityVisibleChecked(relatedModel(item.Kind), item.ID)
			if err != nil {
				return nil, err
			}
			if !visible {
				continue
			}
			if item.Kind == models.AssistantAccessNote {
				single.notes = []uint{item.ID}
			} else {
				single.resources = []uint{item.ID}
			}
		case models.AssistantAccessTag:
			for _, t := range []struct {
				model     any
				joinTable string
				column    string
				into      *[]uint
			}{
				{&models.Group{}, "group_tags", "group_id", &single.groups},
				{&models.Note{}, "note_tags", "note_id", &single.notes},
				{&models.Resource{}, "resource_tags", "resource_id", &single.resources},
			} {
				err := person.db.Model(t.model).Limit(maxAssistantRows+1).
					Where("id IN (SELECT "+t.column+" FROM "+t.joinTable+" WHERE tag_id = ?)", item.ID).
					Pluck("id", t.into).Error
				if err != nil {
					return nil, err
				}
			}
		default:
			return nil, fmt.Errorf("unknown kind of access %q", item.Kind)
		}
		if err := errors.Join(add("groups", single.groups), add("notes", single.notes), add("resources", single.resources)); err != nil {
			return nil, err
		}
		if item.Related {
			linked.merge(single)
		}
	}

	if !linked.empty() {
		for _, t := range linked.sources() {
			cond, args := t.where(person.db)
			var ids []uint
			err := person.db.Model(t.model).Where(cond, args...).Limit(maxAssistantRows+1).Pluck("id", &ids).Error
			if err != nil {
				return nil, err
			}
			if err := add(t.table, ids); err != nil {
				return nil, err
			}
		}
	}

	slices.Sort(trees)
	trees = slices.Compact(trees)
	reach := &reachRows{rows: map[string][]uint{}, rowsJSON: map[string]string{}}
	for table, ids := range rows {
		if len(ids) == 0 {
			continue
		}
		slices.Sort(ids)
		reach.rows[table] = slices.Compact(ids)
		encoded, _ := json.Marshal(reach.rows[table]) // []uint always encodes
		reach.rowsJSON[table] = string(encoded)
	}

	bound := *person
	bound.principal = &auth.Principal{Role: models.RoleGuest}
	if ctx.principal != nil {
		bound.principal.UserID = ctx.principal.UserID
		bound.principal.Username = ctx.principal.Username
	}
	bound.listRequest = nil
	bound.db = person.db.WithContext(context.WithValue(person.db.Statement.Context, scopeCtxKey{},
		&scopeFilter{allowed: trees, reach: reach}))
	return &assistantReach{ctx: &bound, roots: roots}, nil
}

// sees reports whether the assistant may read the entity.
func (r *assistantReach) sees(kind string, id uint) (bool, error) {
	return r.ctx.entityVisibleChecked(relatedModel(kind), id)
}

// holdsTree reports whether the whole tree of a group is within the reach, and not
// only the group itself.
func (r *assistantReach) holdsTree(group uint) bool {
	return scopeFromContext(r.ctx.db.Statement.Context).containsGroup(group)
}

// AssistantReachCounts is how much a reach holds.
type AssistantReachCounts struct {
	Groups    int64 `json:"groups"`
	Notes     int64 `json:"notes"`
	Resources int64 `json:"resources"`
}

func (c AssistantReachCounts) minus(o AssistantReachCounts) AssistantReachCounts {
	return AssistantReachCounts{Groups: c.Groups - o.Groups, Notes: c.Notes - o.Notes, Resources: c.Resources - o.Resources}
}

// counts asks through the same filter the tools read through, so what the
// access window says is what the assistant gets.
func (r *assistantReach) counts() (AssistantReachCounts, error) {
	var c AssistantReachCounts
	return c, errors.Join(
		r.ctx.db.Model(&models.Group{}).Count(&c.Groups).Error,
		r.ctx.db.Model(&models.Note{}).Count(&c.Notes).Error,
		r.ctx.db.Model(&models.Resource{}).Count(&c.Resources).Error,
	)
}

// AssistantAccessPreview is what one item would let the assistant read.
type AssistantAccessPreview struct {
	AssistantAccessItem
	Name string `json:"name"`
	// Counts is the item without what it links to; Linked is what the links add.
	Counts AssistantReachCounts `json:"counts"`
	Linked AssistantReachCounts `json:"linked"`
	// LinkedTooMany says that the links add more than one chat can take in.
	LinkedTooMany bool `json:"linkedTooMany"`
}

// PreviewAssistantAccess says, for the access window, what each item to be added
// holds, and what all of them add to what the chat can read already.
func (ctx *MahresourcesContext) PreviewAssistantAccess(parent context.Context, current, added []AssistantAccessItem) ([]AssistantAccessPreview, AssistantReachCounts, error) {
	var none AssistantReachCounts
	count := func(items ...AssistantAccessItem) (AssistantReachCounts, error) {
		reach, err := ctx.bindAssistantReach(parent, items)
		if err != nil {
			return none, err
		}
		return reach.counts()
	}
	previews := make([]AssistantAccessPreview, 0, len(added))
	for _, item := range added {
		name, err := ctx.WithParentContext(parent).assistantAccessName(item)
		if err != nil {
			return nil, none, err
		}
		p := AssistantAccessPreview{AssistantAccessItem: item, Name: name}
		if p.Counts, err = count(AssistantAccessItem{Kind: item.Kind, ID: item.ID}); err != nil {
			return nil, none, err
		}
		all, err := count(AssistantAccessItem{Kind: item.Kind, ID: item.ID, Related: true})
		switch {
		case errors.Is(err, ErrAssistantReachTooLarge):
			p.LinkedTooMany = true
		case err != nil:
			return nil, none, err
		default:
			p.Linked = all.minus(p.Counts)
		}
		previews = append(previews, p)
	}
	before, err := count(current...)
	if err != nil {
		return nil, none, err
	}
	after, err := count(slices.Concat(current, added)...)
	if err != nil {
		return nil, none, err
	}
	return previews, after.minus(before), nil
}

// AssistantSees names an item that the person looks at, and says whether a chat (0: a new
// one) can read it already.
func (ctx *MahresourcesContext) AssistantSees(parent context.Context, chatID uint, item AssistantAccessItem) (name string, readable bool, err error) {
	if name, err = ctx.assistantAccessName(item); err != nil || chatID == 0 {
		return name, false, err
	}
	rows, err := ctx.AssistantAccess(chatID)
	if err != nil {
		return "", false, err
	}
	if slices.ContainsFunc(rows, func(row AssistantAccessItem) bool { return row.Kind == item.Kind && row.ID == item.ID }) {
		return name, true, nil
	}
	if item.Kind == models.AssistantAccessTag {
		return name, false, nil
	}
	reach, err := ctx.bindAssistantReach(parent, rows)
	if err != nil {
		return "", false, err
	}
	readable, err = reach.sees(item.Kind, item.ID)
	return name, readable, err
}

// AssistantAccess is what was added to one of the person's chats.
func (ctx *MahresourcesContext) AssistantAccess(chatID uint) ([]AssistantAccessItem, error) {
	if chatID == 0 {
		return nil, nil
	}
	if _, err := ctx.AssistantChat(chatID); err != nil {
		return nil, err
	}
	rows, err := assistantAccess(ctx.db, chatID)
	return assistantItems(rows), err
}

// assistantAccessName is the name of an item the person can see, or
// ErrAssistantAccessUnavailable.
func (ctx *MahresourcesContext) assistantAccessName(item AssistantAccessItem) (string, error) {
	var model any
	switch item.Kind {
	case models.AssistantAccessGroup, models.AssistantAccessNote, models.AssistantAccessResource:
		model = relatedModel(item.Kind)
	case models.AssistantAccessTag:
		model = &models.Tag{}
	default:
		return "", fmt.Errorf("unknown kind of access %q", item.Kind)
	}
	var names []string
	if err := ctx.db.Model(model).Where("id = ?", item.ID).Limit(1).Pluck("name", &names).Error; err != nil {
		return "", err
	}
	if len(names) == 0 {
		return "", ErrAssistantAccessUnavailable
	}
	return names[0], nil
}

// linkBase is where the one step along links starts: whole trees with what they
// own, and single entities.
type linkBase struct {
	trees, groups, notes, resources []uint
}

func (b *linkBase) merge(o linkBase) {
	b.trees = append(b.trees, o.trees...)
	b.groups = append(b.groups, o.groups...)
	b.notes = append(b.notes, o.notes...)
	b.resources = append(b.resources, o.resources...)
}

func (b *linkBase) empty() bool {
	return len(b.trees)+len(b.groups)+len(b.notes)+len(b.resources) == 0
}

// linkSource is one table of linked entities: those of model whose id comes up
// at the far end of a join table.
type linkSource struct {
	model any
	table string
	// selects are statements that answer far ids, each ending in "col IN (%s)"
	// over the near ids of the kind named.
	selects []linkSelect
	base    *linkBase
}

type linkSelect struct{ far, table, near, kind string }

// sources lists every join table between groups, notes and resources, both ways.
func (b *linkBase) sources() []linkSource {
	return []linkSource{
		{model: &models.Group{}, table: "groups", base: b, selects: []linkSelect{
			{"related_group_id", "group_related_groups", "group_id", "group"},
			{"group_id", "group_related_groups", "related_group_id", "group"},
			{"to_group_id", "group_relations", "from_group_id", "group"},
			{"from_group_id", "group_relations", "to_group_id", "group"},
			{"group_id", "groups_related_notes", "note_id", "note"},
			{"group_id", "groups_related_resources", "resource_id", "resource"},
		}},
		{model: &models.Note{}, table: "notes", base: b, selects: []linkSelect{
			{"note_id", "groups_related_notes", "group_id", "group"},
			{"note_id", "resource_notes", "resource_id", "resource"},
		}},
		{model: &models.Resource{}, table: "resources", base: b, selects: []linkSelect{
			{"resource_id", "groups_related_resources", "group_id", "group"},
			{"resource_id", "resource_notes", "note_id", "note"},
		}},
	}
}

func (s linkSource) where(db *gorm.DB) (string, []any) {
	set := scopeIDsSubquery(db)
	encode := func(ids []uint) string {
		if len(ids) == 0 {
			return "[]"
		}
		encoded, _ := json.Marshal(ids) // []uint always encodes
		return string(encoded)
	}
	trees := encode(s.base.trees)
	var parts []string
	var args []any
	for _, sel := range s.selects {
		head := "SELECT " + sel.far + " FROM " + sel.table + " WHERE " + sel.near + " IN ("
		owned, single := "", s.base.groups
		switch sel.kind {
		case "note":
			owned, single = "SELECT id FROM notes WHERE owner_id IN ("+set+")", s.base.notes
		case "resource":
			owned, single = "SELECT id FROM resources WHERE owner_id IN ("+set+")", s.base.resources
		default:
			owned = set // the tree's groups are themselves the near end
		}
		if len(s.base.trees) > 0 {
			parts, args = append(parts, head+owned+")"), append(args, trees)
		}
		if len(single) > 0 {
			parts, args = append(parts, head+set+")"), append(args, encode(single))
		}
	}
	if len(parts) == 0 {
		return "1 = 0", nil
	}
	return "id IN (" + strings.Join(parts, " UNION ALL ") + ")", args
}

// reachCondition confines a statement on table to the reach: what the trees own
// or are, and the single rows.
func (sf *scopeFilter) reachCondition(db *gorm.DB, table, ownerColumn string) (string, []any) {
	quoted := db.Statement.Quote(table)
	return "(" + quoted + "." + ownerColumn + " IN (" + scopeIDsSubquery(db) + ") OR " +
			quoted + ".id IN (" + scopeIDsSubquery(db) + "))",
		[]any{sf.relationScopeJSON(), sf.reach.json(table)}
}

func (r *reachRows) json(table string) string {
	if encoded := r.rowsJSON[table]; encoded != "" {
		return encoded
	}
	return "[]"
}

// refuseReachWrite fails every create, update and delete on a reach's handle,
// whatever the table.
func refuseReachWrite(db *gorm.DB) {
	if sf := scopeFromContext(db.Statement.Context); sf != nil && sf.reach != nil {
		_ = db.AddError(errReachReadOnly)
	}
}

// refuseReachExec does so for a raw statement, except the ones that only set up
// a read (timeouts, savepoints).
func refuseReachExec(db *gorm.DB) {
	sf := scopeFromContext(db.Statement.Context)
	if sf == nil || sf.reach == nil {
		return
	}
	word, _, _ := strings.Cut(strings.ToUpper(strings.TrimSpace(db.Statement.SQL.String())), " ")
	switch word {
	case "SET", "SAVEPOINT", "ROLLBACK", "RELEASE", "PRAGMA":
		return
	}
	_ = db.AddError(errReachReadOnly)
}
