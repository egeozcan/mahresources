package application_context

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"gorm.io/gorm"

	"mahresources/auth"
	"mahresources/models"
)

// reachLibrary is a library in which every entity that must stay unreadable has
// a name starting with "no".
type reachLibrary struct {
	ctx                               *MahresourcesContext
	root, child, far, tagged, outside *models.Group
	rootNote, childNote, looseNote    *models.Note
	childFile, looseFile              *models.Resource
	tag                               *models.Tag
}

func newReachLibrary(t *testing.T, ctx *MahresourcesContext) *reachLibrary {
	t.Helper()
	l := &reachLibrary{ctx: ctx}
	group := func(name string, owner *models.Group) *models.Group {
		g := &models.Group{Name: name}
		if owner != nil {
			g.OwnerId = &owner.ID
		}
		mustCreate(t, ctx, g)
		return g
	}
	note := func(name string, owner *models.Group) *models.Note {
		n := &models.Note{Name: name, OwnerId: &owner.ID}
		mustCreate(t, ctx, n)
		return n
	}
	file := func(name string, owner *models.Group) *models.Resource {
		r := &models.Resource{Name: name, OwnerId: &owner.ID}
		mustCreate(t, ctx, r)
		return r
	}
	link := func(table, a, b string, x, y uint) {
		if err := ctx.db.Exec("INSERT INTO "+table+" ("+a+", "+b+") VALUES (?, ?)", x, y).Error; err != nil {
			t.Fatal(err)
		}
	}
	l.outside = group("no outside", nil)
	l.root = group("root", nil)
	l.child = group("child", l.root)
	l.rootNote, l.childNote = note("root note", l.root), note("child note", l.child)
	l.childFile = file("child file", l.child)
	l.looseNote, l.looseFile = note("loose note", l.outside), file("loose file", l.outside)
	note("no outside note", l.outside)
	file("no outside file", l.outside)

	// Linked from deep in the tree, each a different way and direction.
	l.far = group("far group", l.outside)
	note("no note of far group", l.far)
	group("no child of far group", l.far)
	link("group_related_groups", "group_id", "related_group_id", l.child.ID, l.far.ID)
	back := group("back group", l.outside)
	link("group_related_groups", "group_id", "related_group_id", back.ID, l.child.ID)
	typed := group("typed group", l.outside)
	rt := &models.GroupRelationType{Name: "knows"}
	mustCreate(t, ctx, rt)
	mustCreate(t, ctx, &models.GroupRelation{FromGroupId: &typed.ID, ToGroupId: &l.root.ID, RelationTypeId: &rt.ID})
	farNote := note("far note", l.outside)
	link("groups_related_notes", "group_id", "note_id", l.child.ID, farNote.ID)
	farFile := file("far file", l.outside)
	link("resource_notes", "resource_id", "note_id", farFile.ID, l.childNote.ID)
	noteGroup := group("group of a note", l.outside)
	link("groups_related_notes", "group_id", "note_id", noteGroup.ID, l.childNote.ID)
	// Two steps out.
	second := note("no second step", l.outside)
	link("resource_notes", "resource_id", "note_id", farFile.ID, second.ID)

	l.tag = &models.Tag{Name: "nature"}
	mustCreate(t, ctx, l.tag)
	l.tagged = group("tagged group", l.outside)
	note("no note of tagged group", l.tagged)
	link("group_tags", "group_id", "tag_id", l.tagged.ID, l.tag.ID)
	taggedNote := note("tagged note", l.outside)
	link("note_tags", "note_id", "tag_id", taggedNote.ID, l.tag.ID)
	taggedFile := file("tagged file", l.outside)
	link("resource_tags", "resource_id", "tag_id", taggedFile.ID, l.tag.ID)
	return l
}

func (r *assistantReach) names(t *testing.T) []string {
	t.Helper()
	var all []string
	for _, kind := range []string{"group", "note", "resource"} {
		var names []string
		if err := r.ctx.db.Model(relatedModel(kind)).Pluck("name", &names).Error; err != nil {
			t.Fatal(err)
		}
		all = append(all, names...)
	}
	slices.Sort(all)
	return all
}

func mustReach(t *testing.T, person *MahresourcesContext, items ...AssistantAccessItem) *assistantReach {
	t.Helper()
	reach, err := person.bindAssistantReach(context.Background(), items)
	if err != nil {
		t.Fatal(err)
	}
	return reach
}

func runAssistantReachHoldsWhatWasAdded(t *testing.T, newCtx func(*testing.T) *MahresourcesContext) {
	l := newReachLibrary(t, newCtx(t))
	person := l.ctx.WithPrincipal(auth.SystemPrincipal())
	tree := []string{"child", "child file", "child note", "root", "root note"}
	linked := []string{"back group", "far file", "far group", "far note", "group of a note", "typed group"}
	cases := []struct {
		name  string
		items []AssistantAccessItem
		want  []string
	}{
		{"nothing", nil, nil},
		{"a group and its tree", []AssistantAccessItem{{Kind: "group", ID: l.root.ID}}, tree},
		{"a group with what it links to", []AssistantAccessItem{{Kind: "group", ID: l.root.ID, Related: true}}, append(slices.Clone(tree), linked...)},
		{"a subgroup without its parent", []AssistantAccessItem{{Kind: "group", ID: l.child.ID}}, []string{"child", "child file", "child note"}},
		{"a single note", []AssistantAccessItem{{Kind: "note", ID: l.looseNote.ID}}, []string{"loose note"}},
		{"a single note with links", []AssistantAccessItem{{Kind: "note", ID: l.childNote.ID, Related: true}}, []string{"child note", "far file", "group of a note"}},
		{"a single resource", []AssistantAccessItem{{Kind: "resource", ID: l.looseFile.ID}}, []string{"loose file"}},
		{"everything with a tag", []AssistantAccessItem{{Kind: "tag", ID: l.tag.ID}}, []string{"tagged file", "tagged group", "tagged note"}},
		{"two items", []AssistantAccessItem{{Kind: "note", ID: l.looseNote.ID}, {Kind: "group", ID: l.child.ID}}, []string{"child", "child file", "child note", "loose note"}},
		{"a deleted item", []AssistantAccessItem{{Kind: "group", ID: 99999, Related: true}, {Kind: "tag", ID: 99999}, {Kind: "note", ID: 0}}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, want := mustReach(t, person, tc.items...).names(t), slices.Clone(tc.want)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("reads %q, want %q", got, want)
			}
		})
	}
}

func TestAssistantReachHoldsWhatWasAdded(t *testing.T) {
	runAssistantReachHoldsWhatWasAdded(t, createTestContext)
}

// A group-limited person cannot add what they do not see, and links do not lead
// out of their subtree.
func runAssistantReachStaysInsideThePersonsSubtree(t *testing.T, newCtx func(*testing.T) *MahresourcesContext) {
	l := newReachLibrary(t, newCtx(t))
	person := l.ctx.WithPrincipal(&auth.Principal{Role: models.RoleUser, ScopeGroupID: &l.child.ID})
	for name, items := range map[string][]AssistantAccessItem{
		"its parent":  {{Kind: "group", ID: l.root.ID, Related: true}},
		"a tag":       {{Kind: "tag", ID: l.tag.ID, Related: true}},
		"a note":      {{Kind: "note", ID: l.looseNote.ID, Related: true}},
		"another one": {{Kind: "group", ID: l.outside.ID}},
	} {
		if got := mustReach(t, person, items...).names(t); len(got) != 0 {
			t.Errorf("%s: reads %q, want nothing", name, got)
		}
	}
	got := mustReach(t, person, AssistantAccessItem{Kind: "group", ID: l.child.ID, Related: true}).names(t)
	if want := []string{"child", "child file", "child note"}; !slices.Equal(got, want) {
		t.Errorf("reads %q, want %q", got, want)
	}
	if _, _, err := person.PreviewAssistantAccess(context.Background(), nil, []AssistantAccessItem{{Kind: "note", ID: l.looseNote.ID}}); !errors.Is(err, ErrAssistantAccessUnavailable) {
		t.Errorf("the access window named a hidden note: %v", err)
	}
}

func TestAssistantReachStaysInsideThePersonsSubtree(t *testing.T) {
	runAssistantReachStaysInsideThePersonsSubtree(t, createTestContext)
}

// Access is what the library is now, not what it was when the item was added.
func TestAssistantReachFollowsTheLibrary(t *testing.T) {
	l := newReachLibrary(t, createTestContext(t))
	person := l.ctx.WithPrincipal(auth.SystemPrincipal())
	item := AssistantAccessItem{Kind: "group", ID: l.root.ID}
	mustCreate(t, l.ctx, &models.Note{Name: "written later", OwnerId: &l.child.ID})
	if got := mustReach(t, person, item).names(t); !slices.Contains(got, "written later") {
		t.Errorf("a note added to the group later is missing from %q", got)
	}
	if err := l.ctx.db.Model(l.child).Update("owner_id", l.outside.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got, want := mustReach(t, person, item).names(t), []string{"root", "root note"}; !slices.Equal(got, want) {
		t.Errorf("after moving a subgroup out it reads %q, want %q", got, want)
	}
}

// Names and ids of what lies outside do not come along with what lies inside.
func TestAssistantReachHidesOwnersOutside(t *testing.T) {
	l := newReachLibrary(t, createTestContext(t))
	person := l.ctx.WithPrincipal(auth.SystemPrincipal())
	reach := mustReach(t, person, AssistantAccessItem{Kind: "note", ID: l.looseNote.ID},
		AssistantAccessItem{Kind: "resource", ID: l.looseFile.ID}, AssistantAccessItem{Kind: "group", ID: l.child.ID})
	var note models.Note
	var file models.Resource
	var group models.Group
	if err := errors.Join(reach.ctx.db.Preload("Owner").First(&note, l.looseNote.ID).Error,
		reach.ctx.db.Preload("Owner").First(&file, l.looseFile.ID).Error,
		reach.ctx.db.Preload("Owner").First(&group, l.child.ID).Error); err != nil {
		t.Fatal(err)
	}
	if note.OwnerId != nil || note.Owner != nil || file.OwnerId != nil || file.Owner != nil || group.OwnerId != nil || group.Owner != nil {
		t.Errorf("an owner outside the reach shows: %v %v %v", note.OwnerId, file.OwnerId, group.OwnerId)
	}
	var inside models.Note
	if err := reach.ctx.db.Preload("Owner").First(&inside, l.childNote.ID).Error; err != nil {
		t.Fatal(err)
	}
	if inside.Owner == nil || inside.Owner.ID != l.child.ID {
		t.Error("an owner inside the reach is hidden")
	}
}

// Everything that reads around the ORM answers nothing on a reach's context,
// also for what is inside the reach: it cannot tell the two apart.
func TestAssistantReachClosesReadersThatSkipTheFilter(t *testing.T) {
	l := newReachLibrary(t, createTestContext(t))
	person := l.ctx.WithPrincipal(auth.SystemPrincipal())
	reach := mustReach(t, person, AssistantAccessItem{Kind: "tag", ID: l.tag.ID}, AssistantAccessItem{Kind: "group", ID: l.child.ID})
	if scope, forced, deny := reach.ctx.principalForcedScope(); forced || !deny {
		t.Errorf("principalForcedScope = %d, %v, %v; want deny", scope, forced, deny)
	}
	if ids, scoped, deny := reach.ctx.subtreeScopeIDs(); len(ids) != 0 || !scoped || !deny {
		t.Errorf("subtreeScopeIDs = %v, %v, %v; want deny", ids, scoped, deny)
	}
	// A tagged group shows itself. What it owns must not come with it.
	tree, err := reach.ctx.GetGroupTreeDown(l.tagged.ID, 3, 50)
	for _, row := range tree {
		if strings.HasPrefix(row.Name, "no") {
			t.Errorf("the tree of a tagged group shows %q (%v)", row.Name, err)
		}
	}
	// Handing the context on, to a request or another account, keeps the reach.
	for name, ctx := range map[string]*MahresourcesContext{
		"WithPrincipal":     reach.ctx.WithPrincipal(auth.SystemPrincipal()),
		"WithParentContext": reach.ctx.WithParentContext(context.Background()),
	} {
		if ctx.GroupVisible(l.outside.ID) || !ctx.GroupVisible(l.child.ID) {
			t.Errorf("%s changed what the context reads", name)
		}
	}
}

// The reading context writes nothing: not to the library, not to a table
// without an owner, and not with a raw statement.
func runAssistantReachWritesNothing(t *testing.T, newCtx func(*testing.T) *MahresourcesContext) {
	l := newReachLibrary(t, newCtx(t))
	person := l.ctx.WithPrincipal(auth.SystemPrincipal())
	db := mustReach(t, person, AssistantAccessItem{Kind: "group", ID: l.root.ID, Related: true}).ctx.db
	for name, err := range map[string]error{
		"create a note":  db.Create(&models.Note{Name: "x", OwnerId: &l.child.ID}).Error,
		"create a tag":   db.Create(&models.Tag{Name: "x"}).Error,
		"update a note":  db.Model(&models.Note{}).Where("id = ?", l.childNote.ID).Update("name", "x").Error,
		"update a tag":   db.Model(&models.Tag{}).Where("id = ?", l.tag.ID).Update("name", "x").Error,
		"delete a note":  db.Delete(&models.Note{}, l.childNote.ID).Error,
		"append a tag":   db.Model(l.childNote).Association("Tags").Append(l.tag),
		"delete by hand": db.Exec("DELETE FROM notes").Error,
		"write in a transaction": db.Transaction(func(tx *gorm.DB) error {
			return tx.Create(&models.Note{Name: "x", OwnerId: &l.child.ID}).Error
		}),
	} {
		if !errors.Is(err, errReachReadOnly) {
			t.Errorf("%s: %v, want a refusal", name, err)
		}
	}
}

func TestAssistantReachWritesNothing(t *testing.T) {
	runAssistantReachWritesNothing(t, createTestContext)
}

func TestAssistantReachRefusesTooMuch(t *testing.T) {
	l := newReachLibrary(t, createTestContext(t))
	old := maxAssistantRows
	maxAssistantRows = 4
	t.Cleanup(func() { maxAssistantRows = old })
	person := l.ctx.WithPrincipal(auth.SystemPrincipal())
	if _, err := person.bindAssistantReach(context.Background(), []AssistantAccessItem{{Kind: "group", ID: l.root.ID, Related: true}}); !errors.Is(err, ErrAssistantReachTooLarge) {
		t.Errorf("err = %v, want ErrAssistantReachTooLarge", err)
	}
	previews, _, err := person.PreviewAssistantAccess(context.Background(), nil, []AssistantAccessItem{{Kind: "group", ID: l.root.ID}})
	if err != nil || len(previews) != 1 || !previews[0].LinkedTooMany {
		t.Errorf("the access window does not say so: %+v, %v", previews, err)
	}
}

func runAssistantAccessPreviewCounts(t *testing.T, newCtx func(*testing.T) *MahresourcesContext) {
	l := newReachLibrary(t, newCtx(t))
	person := l.ctx.WithPrincipal(auth.SystemPrincipal())
	previews, adds, err := person.PreviewAssistantAccess(context.Background(),
		[]AssistantAccessItem{{Kind: "group", ID: l.child.ID}},
		[]AssistantAccessItem{{Kind: "group", ID: l.root.ID}, {Kind: "tag", ID: l.tag.ID, Related: true}})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := previews[0].Counts, (AssistantReachCounts{Groups: 2, Notes: 2, Resources: 1}); previews[0].Name != "root" || got != want {
		t.Errorf("root holds %+v, want %+v", got, want)
	}
	if got, want := previews[0].Linked, (AssistantReachCounts{Groups: 4, Notes: 1, Resources: 1}); got != want {
		t.Errorf("its links add %+v, want %+v", got, want)
	}
	if got, want := previews[1].Counts, (AssistantReachCounts{Groups: 1, Notes: 1, Resources: 1}); got != want {
		t.Errorf("the tag holds %+v, want %+v", got, want)
	}
	// The child's tree was there already: only the root and its note are new.
	if want := (AssistantReachCounts{Groups: 2, Notes: 2, Resources: 1}); adds != want {
		t.Errorf("together they add %+v, want %+v", adds, want)
	}
}

func TestAssistantAccessPreviewCounts(t *testing.T) {
	runAssistantAccessPreviewCounts(t, createTestContext)
}
