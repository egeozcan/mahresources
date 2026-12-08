package template_filters

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/flosch/pongo2/v4"

	"mahresources/models"
)

// panelFixture builds the seeded Alice page from the plan: Alice -> Acme (works
// at, reverse employs), Alice -> Orion (contributes to, reverse has contributor),
// Alice -> Bob (knows), Cara -> Alice (knows), plus the two auto-created reverse
// rows. IDs are assigned in creation order.
type panelFixture struct {
	alice                              *models.Group
	acme, orion, bob, cara             *models.Group
	worksAt, employs                   *models.GroupRelationType
	contributes, hasContributor, knows *models.GroupRelationType
	nextID                             uint
}

func u(v uint) *uint { return &v }

func newPanelFixture() *panelFixture {
	f := &panelFixture{}
	grp := func(id uint, name string) *models.Group { return &models.Group{ID: id, Name: name} }
	f.alice = grp(1, "Alice Moreau")
	f.acme, f.orion, f.bob, f.cara = grp(2, "Acme Robotics"), grp(3, "Project Orion"), grp(4, "Bob Tanaka"), grp(5, "Cara Lindqvist")
	f.worksAt = &models.GroupRelationType{ID: 1, Name: "works at", BackRelationId: u(2)}
	f.employs = &models.GroupRelationType{ID: 2, Name: "employs", BackRelationId: u(1)}
	f.contributes = &models.GroupRelationType{ID: 3, Name: "contributes to", BackRelationId: u(4)}
	f.hasContributor = &models.GroupRelationType{ID: 4, Name: "has contributor", BackRelationId: u(3)}
	f.knows = &models.GroupRelationType{ID: 5, Name: "knows", BackRelationId: u(5)}
	return f
}

func (f *panelFixture) rel(from, to *models.Group, typ *models.GroupRelationType) *models.GroupRelation {
	f.nextID++
	return &models.GroupRelation{ID: f.nextID, FromGroupId: u(from.ID), ToGroupId: u(to.ID), FromGroup: from, ToGroup: to, RelationTypeId: u(typ.ID), RelationType: typ}
}

// add files the row on the group page it belongs to.
func (f *panelFixture) add(r *models.GroupRelation) *models.GroupRelation {
	if *r.FromGroupId == f.alice.ID {
		f.alice.Relationships = append(f.alice.Relationships, r)
	} else {
		f.alice.BackRelations = append(f.alice.BackRelations, r)
	}
	return r
}

func (f *panelFixture) seed() (worksAt, employs *models.GroupRelation) {
	worksAt = f.add(f.rel(f.alice, f.acme, f.worksAt))
	employs = f.add(f.rel(f.acme, f.alice, f.employs))
	f.add(f.rel(f.alice, f.orion, f.contributes))
	f.add(f.rel(f.orion, f.alice, f.hasContributor))
	f.add(f.rel(f.alice, f.bob, f.knows))
	f.add(f.rel(f.cara, f.alice, f.knows))
	return
}

func sentences(rows []RelationRow) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Sentence
	}
	return out
}

func TestBuildRelationPanel_SeededAlice(t *testing.T) {
	f := newPanelFixture()
	worksAt, employs := f.seed()
	p := BuildRelationPanel(f.alice, true, true, 50)

	if got, want := sentences(p.Outgoing.Rows), []string{
		"Alice Moreau contributes to Project Orion",
		"Alice Moreau knows Bob Tanaka",
		"Alice Moreau works at Acme Robotics",
	}; !reflect.DeepEqual(got, want) {
		t.Errorf("outgoing = %q, want %q", got, want)
	}
	if p.Outgoing.Total != 3 || p.Outgoing.Shown != 3 || p.Outgoing.Paired != 0 {
		t.Errorf("outgoing counts = %+v", p.Outgoing)
	}
	if got, want := sentences(p.Incoming.Rows), []string{"Cara Lindqvist knows Alice Moreau"}; !reflect.DeepEqual(got, want) {
		t.Errorf("incoming = %q, want %q", got, want)
	}
	if p.Incoming.Total != 1 || p.Incoming.Shown != 1 || p.Incoming.Paired != 2 {
		t.Errorf("incoming counts = %+v, want Total 1 Shown 1 Paired 2", p.Incoming)
	}
	if p.Count != 4 {
		t.Errorf("Count = %d, want 4", p.Count)
	}
	if !p.Outgoing.Enabled || !p.Incoming.Enabled || !p.Outgoing.HasRaw || !p.Incoming.HasRaw {
		t.Errorf("flags: %+v %+v", p.Outgoing, p.Incoming)
	}

	works := p.Outgoing.Rows[2]
	if works.Subject != worksAt || works.Reverse != employs {
		t.Errorf("works at row: subject %v reverse %v", works.Subject, works.Reverse)
	}
	if works.Other != f.acme {
		t.Errorf("Other = %v", works.Other)
	}
	if works.ReverseSentence != "Acme Robotics employs Alice Moreau" {
		t.Errorf("ReverseSentence = %q", works.ReverseSentence)
	}
	if !works.TypeHasReverse {
		t.Error("works at has a reverse type")
	}
	if want := `Delete "Alice Moreau works at Acme Robotics"? This also deletes its reverse, "Acme Robotics employs Alice Moreau".`; works.DeleteConfirm != want {
		t.Errorf("DeleteConfirm = %q, want %q", works.DeleteConfirm, want)
	}
	// knows is its own reverse type, but Alice -> Cara does not exist.
	knows := p.Outgoing.Rows[1]
	if knows.Reverse != nil || knows.ReverseSentence != "" || !knows.TypeHasReverse {
		t.Errorf("knows row: reverse %v %q hasReverse %v", knows.Reverse, knows.ReverseSentence, knows.TypeHasReverse)
	}
	if want := `Delete "Alice Moreau knows Bob Tanaka"? Its reverse, if any, is deleted too.`; knows.DeleteConfirm != want {
		t.Errorf("DeleteConfirm = %q, want %q", knows.DeleteConfirm, want)
	}
}

func TestBuildRelationPanel_SelfReverseTypePairFoldsOnce(t *testing.T) {
	f := newPanelFixture()
	out := f.add(f.rel(f.alice, f.bob, f.knows))
	in := f.add(f.rel(f.bob, f.alice, f.knows))
	p := BuildRelationPanel(f.alice, true, true, 50)
	if len(p.Outgoing.Rows) != 1 || p.Outgoing.Rows[0].Reverse != in {
		t.Fatalf("outgoing = %+v", p.Outgoing.Rows)
	}
	if p.Incoming.Total != 0 || p.Incoming.Paired != 1 || len(p.Incoming.Rows) != 0 {
		t.Errorf("incoming = %+v, want the mirrored row folded", p.Incoming)
	}
	if p.Count != 1 {
		t.Errorf("Count = %d, want 1", p.Count)
	}
	_ = out
	// With reverse hidden, nothing is folded and the Outgoing row still knows its pair.
	q := BuildRelationPanel(f.alice, true, false, 50)
	if q.Outgoing.Rows[0].Reverse != in || q.Incoming.Enabled || len(q.Incoming.Rows) != 0 || q.Count != 1 {
		t.Errorf("forward-only: %+v", q)
	}
}

func TestBuildRelationPanel_BackTypeWithNoReverseRowIsNotFolded(t *testing.T) {
	f := newPanelFixture()
	f.add(f.rel(f.alice, f.acme, f.worksAt)) // no employs row
	p := BuildRelationPanel(f.alice, true, true, 50)
	row := p.Outgoing.Rows[0]
	if row.Reverse != nil || !row.TypeHasReverse || row.ReverseSentence != "" {
		t.Errorf("row = %+v", row)
	}
	if want := `Delete "Alice Moreau works at Acme Robotics"? Its reverse, if any, is deleted too.`; row.DeleteConfirm != want {
		t.Errorf("DeleteConfirm = %q", row.DeleteConfirm)
	}
}

func TestBuildRelationPanel_OneWayTypeHasNoSuffix(t *testing.T) {
	f := newPanelFixture()
	sponsors := &models.GroupRelationType{ID: 9, Name: "sponsors"}
	f.add(f.rel(f.alice, f.acme, sponsors))
	row := BuildRelationPanel(f.alice, true, true, 50).Outgoing.Rows[0]
	if row.TypeHasReverse || row.DeleteConfirm != `Delete "Alice Moreau sponsors Acme Robotics"?` {
		t.Errorf("row = %+v", row)
	}
}

func TestBuildRelationPanel_ReverseRowKeepsItsOwnText(t *testing.T) {
	f := newPanelFixture()
	f.add(f.rel(f.alice, f.acme, f.worksAt))
	back := f.add(f.rel(f.acme, f.alice, f.employs))
	back.Name, back.Description = "Since 2021", "robotics division"
	row := BuildRelationPanel(f.alice, true, true, 50).Outgoing.Rows[0]
	if row.Reverse != back || row.Reverse.Name != "Since 2021" || row.Reverse.Description != "robotics division" {
		t.Errorf("reverse = %+v", row.Reverse)
	}
}

func TestBuildRelationPanel_SharedBackTypeCountsTheSharedRowOnce(t *testing.T) {
	f := newPanelFixture()
	worksFor := &models.GroupRelationType{ID: 8, Name: "works for", BackRelationId: u(2)}
	f.add(f.rel(f.alice, f.acme, f.worksAt))
	f.add(f.rel(f.alice, f.acme, worksFor))
	shared := f.add(f.rel(f.acme, f.alice, f.employs))
	p := BuildRelationPanel(f.alice, true, true, 50)
	for _, r := range p.Outgoing.Rows {
		if r.Reverse != shared {
			t.Errorf("%s: reverse %v, want the shared row", r.Sentence, r.Reverse)
		}
	}
	if p.Incoming.Paired != 1 || p.Incoming.Total != 0 {
		t.Errorf("incoming = %+v, want Paired 1 Total 0", p.Incoming)
	}
	if p.Count != 2 {
		t.Errorf("Count = %d, want 2", p.Count)
	}
}

// An incoming row whose own type points back, while the outgoing row's type does
// not, is not folded: the delete rule is directional.
func TestBuildRelationPanel_AsymmetricPairIsNotFolded(t *testing.T) {
	f := newPanelFixture()
	sponsors := &models.GroupRelationType{ID: 20, Name: "sponsors"}                               // no back type
	sponsoredBy := &models.GroupRelationType{ID: 21, Name: "sponsored by", BackRelationId: u(20)} // points back at sponsors
	out := f.add(f.rel(f.alice, f.acme, sponsors))
	in := f.add(f.rel(f.acme, f.alice, sponsoredBy))
	p := BuildRelationPanel(f.alice, true, true, 50)
	if len(p.Outgoing.Rows) != 1 || len(p.Incoming.Rows) != 1 || p.Incoming.Paired != 0 {
		t.Fatalf("outgoing %d incoming %d paired %d, want 1 1 0", len(p.Outgoing.Rows), len(p.Incoming.Rows), p.Incoming.Paired)
	}
	if p.Outgoing.Rows[0].Reverse != nil {
		t.Error("sponsors has no back type, so its row has no reverse")
	}
	if p.Incoming.Rows[0].Subject != in || p.Incoming.Rows[0].Reverse != out {
		t.Errorf("the incoming row's own reverse is the outgoing row: %+v", p.Incoming.Rows[0])
	}
	if want := "Acme Robotics sponsored by Alice Moreau"; p.Incoming.Rows[0].Sentence != want {
		t.Errorf("sentence = %q", p.Incoming.Rows[0].Sentence)
	}
	if want := "Alice Moreau sponsors Acme Robotics"; p.Incoming.Rows[0].ReverseSentence != want {
		t.Errorf("reverse sentence = %q", p.Incoming.Rows[0].ReverseSentence)
	}
	if p.Count != 2 {
		t.Errorf("Count = %d", p.Count)
	}
}

func TestBuildRelationPanel_FlagStates(t *testing.T) {
	cases := []struct {
		name                         string
		forward, reverse             bool
		outRows, inRows, count, paid int
	}{
		{"both", true, true, 3, 1, 4, 2},
		{"forward only", true, false, 3, 0, 3, 0},
		{"reverse only", false, true, 0, 3, 3, 0},
		{"neither", false, false, 0, 0, 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newPanelFixture()
			f.seed()
			p := BuildRelationPanel(f.alice, tc.forward, tc.reverse, 50)
			if len(p.Outgoing.Rows) != tc.outRows || len(p.Incoming.Rows) != tc.inRows || p.Count != tc.count || p.Incoming.Paired != tc.paid {
				t.Errorf("out %d in %d count %d paired %d; want %d %d %d %d",
					len(p.Outgoing.Rows), len(p.Incoming.Rows), p.Count, p.Incoming.Paired, tc.outRows, tc.inRows, tc.count, tc.paid)
			}
			if p.Outgoing.Enabled != tc.forward || p.Incoming.Enabled != tc.reverse {
				t.Errorf("Enabled = %v %v", p.Outgoing.Enabled, p.Incoming.Enabled)
			}
			// "See all" depends on the raw preload, not on the flags.
			if !p.Outgoing.HasRaw || !p.Incoming.HasRaw {
				t.Errorf("HasRaw = %v %v", p.Outgoing.HasRaw, p.Incoming.HasRaw)
			}
		})
	}
}

// With both directions off nothing is built: the panel keeps only what "See all"
// needs, and no section carries rows, totals or a count.
func TestBuildRelationPanel_BothDirectionsOffBuildsNothing(t *testing.T) {
	f := newPanelFixture()
	f.seed()
	p := BuildRelationPanel(f.alice, false, false, 50)
	if p.Outgoing.Enabled || p.Incoming.Enabled {
		t.Errorf("Enabled = %v %v", p.Outgoing.Enabled, p.Incoming.Enabled)
	}
	if !p.Outgoing.HasRaw || !p.Incoming.HasRaw {
		t.Errorf("HasRaw = %v %v", p.Outgoing.HasRaw, p.Incoming.HasRaw)
	}
	for name, sec := range map[string]RelationSection{"outgoing": p.Outgoing, "incoming": p.Incoming} {
		if sec.Rows != nil || sec.Total != 0 || sec.Shown != 0 || sec.Paired != 0 {
			t.Errorf("%s section was built: %+v", name, sec)
		}
	}
	if p.Count != 0 {
		t.Errorf("Count = %d", p.Count)
	}
}

func TestBuildRelationPanel_ReverseOnlyStillFindsPairs(t *testing.T) {
	f := newPanelFixture()
	worksAt, employs := f.seed()
	p := BuildRelationPanel(f.alice, false, true, 50)
	for _, r := range p.Incoming.Rows {
		if r.Subject == employs && r.Reverse != worksAt {
			t.Errorf("the employs row lost its reverse when forward is off: %+v", r)
		}
	}
}

func TestBuildRelationPanel_SubjectPastTheCapKeepsItsIncomingRow(t *testing.T) {
	f := newPanelFixture()
	// Three outgoing, sorted by far-group name; the paired one sorts last.
	f.add(f.rel(f.alice, f.bob, f.knows))
	f.add(f.rel(f.alice, f.cara, f.knows))
	f.add(f.rel(f.alice, f.acme, f.worksAt)) // type "works at" sorts after "knows"
	employs := f.add(f.rel(f.acme, f.alice, f.employs))
	p := BuildRelationPanel(f.alice, true, true, 2)
	if p.Outgoing.Total != 3 || p.Outgoing.Shown != 2 || len(p.Outgoing.Rows) != 2 {
		t.Fatalf("outgoing = %+v", p.Outgoing)
	}
	if p.Incoming.Paired != 0 || p.Incoming.Total != 1 || len(p.Incoming.Rows) != 1 || p.Incoming.Rows[0].Subject != employs {
		t.Errorf("incoming = %+v, want the employs row kept (its subject is past the cap)", p.Incoming)
	}
	if p.Count != 4 {
		t.Errorf("Count = %d, want 4 (rows after folding, before the display caps)", p.Count)
	}
}

func TestBuildRelationPanel_IncomingCap(t *testing.T) {
	f := newPanelFixture()
	for i := 0; i < 5; i++ {
		other := &models.Group{ID: uint(100 + i), Name: string(rune('A' + i))}
		f.add(f.rel(other, f.alice, f.knows))
	}
	p := BuildRelationPanel(f.alice, true, true, 3)
	if p.Incoming.Total != 5 || p.Incoming.Shown != 3 || len(p.Incoming.Rows) != 3 {
		t.Errorf("incoming = %+v", p.Incoming)
	}
}

func TestBuildRelationPanel_NilFarGroupOrTypeIsSkippedAndNotCounted(t *testing.T) {
	f := newPanelFixture()
	f.add(f.rel(f.alice, f.acme, f.worksAt))
	noGroup := f.rel(f.alice, f.bob, f.knows)
	noGroup.ToGroup = nil
	noType := f.rel(f.alice, f.orion, f.contributes)
	noType.RelationType = nil
	noFrom := f.rel(f.cara, f.alice, f.knows)
	noFrom.FromGroup = nil
	f.alice.Relationships = append(f.alice.Relationships, noGroup, noType)
	f.alice.BackRelations = append(f.alice.BackRelations, noFrom)
	p := BuildRelationPanel(f.alice, true, true, 50)
	if p.Outgoing.Total != 1 || p.Incoming.Total != 0 || p.Count != 1 {
		t.Errorf("panel = %+v", p)
	}
	// "See all" still lists every DB row, so the raw preload decides HasRaw.
	if !p.Incoming.HasRaw {
		t.Error("HasRaw false although BackRelations is non-empty")
	}
}

func TestBuildRelationPanel_Ordering(t *testing.T) {
	f := newPanelFixture()
	zed := &models.Group{ID: 50, Name: "zed"}
	ann := &models.Group{ID: 51, Name: "Ann"}
	a1 := f.add(f.rel(f.alice, zed, f.knows))
	a2 := f.add(f.rel(f.alice, ann, f.knows))
	// Same type and far group (impossible in the DB, but the ID tie-break is part of the contract).
	a3 := f.add(f.rel(f.alice, ann, f.knows))
	a4 := f.add(f.rel(f.alice, f.acme, f.contributes))
	p := BuildRelationPanel(f.alice, true, false, 50)
	var got []uint
	for _, r := range p.Outgoing.Rows {
		got = append(got, r.Subject.ID)
	}
	want := []uint{a4.ID, a2.ID, a3.ID, a1.ID} // "contributes to", then knows: Ann, Ann (by ID), zed (case-insensitive)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}

func TestBuildRelationPanel_NilGroupAndEmpty(t *testing.T) {
	if p := BuildRelationPanel(nil, true, true, 50); p.Count != 0 {
		t.Errorf("nil group: %+v", p)
	}
	f := newPanelFixture()
	p := BuildRelationPanel(f.alice, true, true, 50)
	if p.Count != 0 || p.Outgoing.HasRaw || p.Incoming.HasRaw {
		t.Errorf("empty group: %+v", p)
	}
}

func TestRelationSentenceFallbacks(t *testing.T) {
	a, b := &models.Group{Name: "Alice"}, &models.Group{Name: "Acme"}
	typ := &models.GroupRelationType{Name: "works at"}
	if got := RelationSentence(a, b, typ); got != "Alice works at Acme" {
		t.Errorf("got %q", got)
	}
	if got := RelationSentence(nil, b, typ); got != "unknown group works at Acme" {
		t.Errorf("got %q", got)
	}
	if got := RelationSentence(a, nil, typ); got != "Alice works at unknown group" {
		t.Errorf("got %q", got)
	}
	if got := RelationSentence(a, b, nil); got != "Alice unknown type Acme" {
		t.Errorf("got %q", got)
	}
}

func TestRelationDeleteConfirmKeepsNamesVerbatim(t *testing.T) {
	name := "Bar \"Quotes\" 👩‍💻 {count}"
	if got, want := RelationDeleteConfirm(name+" r X", "X rr "+name, true), `Delete "`+name+` r X"? This also deletes its reverse, "X rr `+name+`".`; got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if got, want := RelationDeleteConfirm(name, "", true), `Delete "`+name+`"? Its reverse, if any, is deleted too.`; got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if got, want := RelationDeleteConfirm(name, "", false), `Delete "`+name+`"?`; got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestRelationTypeDeleteConfirm(t *testing.T) {
	works := &models.GroupRelationType{ID: 1, Name: "works at", BackRelationId: u(2), BackRelation: &models.GroupRelationType{ID: 2, Name: "employs"}}
	cases := []struct {
		name       string
		typ        *models.GroupRelationType
		count, rev int64
		counted    bool
		want       string
	}{
		{"counted with a different reverse", works, 12, 12, true,
			`Delete the relation type "works at"? Its 12 relations are deleted too, and so are the 12 relations of its reverse type "employs"; the reverse type itself is kept.`},
		{"singulars", works, 1, 1, true,
			`Delete the relation type "works at"? Its 1 relation is deleted too, and so is the 1 relation of its reverse type "employs"; the reverse type itself is kept.`},
		{"uncounted", works, 0, 0, false, `Delete the relation type "works at" and its relations?`},
		{"one-way counted", &models.GroupRelationType{ID: 3, Name: "sponsors"}, 4, 0, true,
			`Delete the relation type "sponsors"? Its 4 relations are deleted too.`},
		{"self reverse counted", &models.GroupRelationType{ID: 5, Name: "knows", BackRelationId: u(5)}, 2, 2, true,
			`Delete the relation type "knows"? Its 2 relations are deleted too.`},
		{"zero relations", &models.GroupRelationType{ID: 6, Name: "unused"}, 0, 0, true,
			`Delete the relation type "unused"? It has no relations.`},
		{"zero relations with a different reverse", works, 0, 0, true,
			`Delete the relation type "works at"? Neither it nor its reverse type "employs" has relations; the reverse type itself is kept.`},
		{"zero own, counted reverse", works, 0, 3, true,
			`Delete the relation type "works at"? Its 0 relations are deleted too, and so are the 3 relations of its reverse type "employs"; the reverse type itself is kept.`},
		{"zero relations self reverse", &models.GroupRelationType{ID: 5, Name: "knows", BackRelationId: u(5)}, 0, 0, true,
			`Delete the relation type "knows"? It has no relations.`},
		{"verbatim quotes and emoji", &models.GroupRelationType{ID: 7, Name: "Bar \"Quotes\" 👩‍💻 {count}"}, 4, 0, true,
			`Delete the relation type "Bar "Quotes" 👩‍💻 {count}"? Its 4 relations are deleted too.`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := RelationTypeDeleteConfirm(tc.typ, tc.count, tc.rev, tc.counted); got != tc.want {
				t.Errorf("got  %q\nwant %q", got, tc.want)
			}
		})
	}
}

func TestRelationFiltersRenderThroughPongo(t *testing.T) {
	f := newPanelFixture()
	worksAt, employs := f.seed()
	tpl, err := pongo2.FromString(`{% with panel=group|relationPanel:sc %}{{ panel.Count }}|{{ panel.Outgoing.Total }}|{{ panel.Incoming.Paired }}|{% for row in panel.Outgoing.Rows %}{{ row.Sentence }};{% endfor %}{% endwith %}`)
	if err != nil {
		t.Fatal(err)
	}
	for name, sc := range map[string]any{
		"value":   models.GroupRelationsConfig{State: "default", ForwardRelations: true, ReverseRelations: true},
		"pointer": &models.GroupRelationsConfig{State: "default", ForwardRelations: true, ReverseRelations: true},
	} {
		out, err := tpl.Execute(pongo2.Context{"group": f.alice, "sc": sc})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if want := "4|3|2|Alice Moreau contributes to Project Orion;Alice Moreau knows Bob Tanaka;Alice Moreau works at Acme Robotics;"; out != want {
			t.Errorf("%s: got %q, want %q", name, out, want)
		}
	}

	list, err := pongo2.FromString(`{% for row in relations|relationListRows:reverses %}{{ row.Sentence }}|{{ row.ReverseSentence }}|{{ row.TypeHasReverse }}|{{ row.Subject.ID }};{% endfor %}`)
	if err != nil {
		t.Fatal(err)
	}
	subjects := []*models.GroupRelation{worksAt, employs, {ID: 77, RelationTypeId: u(5)}}
	reverses := map[uint]*models.GroupRelation{worksAt.ID: employs, employs.ID: worksAt}
	out, err := list.Execute(pongo2.Context{"relations": subjects, "reverses": reverses})
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("Alice Moreau works at Acme Robotics|Acme Robotics employs Alice Moreau|True|%d;"+
		"Acme Robotics employs Alice Moreau|Alice Moreau works at Acme Robotics|True|%d;"+
		"unknown group unknown type unknown group||False|77;", worksAt.ID, employs.ID)
	if out != want {
		t.Errorf("got  %q\nwant %q", out, want)
	}
}

// A self-edge (reachable through import) is one row in both preloads. With
// Outgoing on it is listed once there and left out of Incoming entirely.
func TestBuildRelationPanel_SelfEdgeAppearsOnceWhenBothDirectionsAreOn(t *testing.T) {
	f := newPanelFixture()
	self := f.rel(f.alice, f.alice, f.knows)
	f.alice.Relationships = append(f.alice.Relationships, self)
	f.alice.BackRelations = append(f.alice.BackRelations, self)
	other := f.add(f.rel(f.cara, f.alice, f.knows))

	p := BuildRelationPanel(f.alice, true, true, 50)
	if len(p.Outgoing.Rows) != 1 || p.Outgoing.Rows[0].Subject != self || p.Outgoing.Total != 1 {
		t.Fatalf("outgoing = %+v, want the self-edge once", p.Outgoing)
	}
	if len(p.Incoming.Rows) != 1 || p.Incoming.Rows[0].Subject != other || p.Incoming.Total != 1 || p.Incoming.Shown != 1 || p.Incoming.Paired != 0 {
		t.Errorf("incoming = %+v, want only the other row", p.Incoming)
	}
	if p.Count != 2 {
		t.Errorf("Count = %d, want 2", p.Count)
	}
	if !p.Incoming.HasRaw {
		t.Error("Incoming.HasRaw = false, want true: See all lists the row under that direction")
	}

	// Only the only incoming row being the self-edge: Incoming is empty but See all stays.
	g := newPanelFixture()
	s2 := g.rel(g.alice, g.alice, g.knows)
	g.alice.Relationships = append(g.alice.Relationships, s2)
	g.alice.BackRelations = append(g.alice.BackRelations, s2)
	q := BuildRelationPanel(g.alice, true, true, 50)
	if q.Incoming.Total != 0 || len(q.Incoming.Rows) != 0 || !q.Incoming.HasRaw || q.Count != 1 {
		t.Errorf("self-edge only: %+v", q)
	}
}

func TestBuildRelationPanel_SelfEdgeShowsInIncomingWhenOnlyIncomingIsOn(t *testing.T) {
	f := newPanelFixture()
	self := f.rel(f.alice, f.alice, f.knows)
	f.alice.Relationships = append(f.alice.Relationships, self)
	f.alice.BackRelations = append(f.alice.BackRelations, self)
	p := BuildRelationPanel(f.alice, false, true, 50)
	if len(p.Incoming.Rows) != 1 || p.Incoming.Rows[0].Subject != self || p.Incoming.Total != 1 || len(p.Outgoing.Rows) != 0 {
		t.Errorf("incoming-only = %+v", p)
	}
}

// R6-40: the self-edge sits just past the Outgoing cap, so Outgoing does not
// render it. It must then stay in Incoming (the only place the page lists it)
// instead of vanishing from both sections.
func TestBuildRelationPanel_SelfEdgePastOutgoingCapStaysInIncoming(t *testing.T) {
	f := newPanelFixture()
	for i := 0; i < 50; i++ {
		far := &models.Group{ID: uint(100 + i), Name: fmt.Sprintf("Far %03d", i)}
		f.add(f.rel(f.alice, far, f.knows))
	}
	// "works at" sorts after "knows", so the self-edge is Outgoing row 51.
	self := f.rel(f.alice, f.alice, f.worksAt)
	f.alice.Relationships = append(f.alice.Relationships, self)
	f.alice.BackRelations = append(f.alice.BackRelations, self)

	p := BuildRelationPanel(f.alice, true, true, 50)
	if p.Outgoing.Total != 51 || p.Outgoing.Shown != 50 {
		t.Fatalf("outgoing total/shown = %d/%d, want 51/50", p.Outgoing.Total, p.Outgoing.Shown)
	}
	for _, r := range p.Outgoing.Rows {
		if r.Subject == self {
			t.Fatal("the self-edge is inside the Outgoing cap; the fixture does not exercise the bug")
		}
	}
	if len(p.Incoming.Rows) != 1 || p.Incoming.Rows[0].Subject != self || p.Incoming.Total != 1 || p.Incoming.Shown != 1 || p.Incoming.Paired != 0 {
		t.Errorf("incoming = %+v, want the self-edge listed once", p.Incoming)
	}
	if p.Count != 51 {
		t.Errorf("Count = %d, want 51 (50 shown outgoing + the self-edge incoming)", p.Count)
	}
}

// R6-41: a self-reverse type on a self-edge resolves to the same row; that is
// not a separate reverse.
func TestBuildRelationPanel_SelfEdgeIsNotItsOwnReverse(t *testing.T) {
	for _, dirs := range [][2]bool{{true, true}, {true, false}, {false, true}} {
		f := newPanelFixture()
		self := f.rel(f.alice, f.alice, f.knows) // knows is its own reverse type
		f.alice.Relationships = append(f.alice.Relationships, self)
		f.alice.BackRelations = append(f.alice.BackRelations, self)
		p := BuildRelationPanel(f.alice, dirs[0], dirs[1], 50)
		rows := append(append([]RelationRow{}, p.Outgoing.Rows...), p.Incoming.Rows...)
		if len(rows) != 1 {
			t.Fatalf("dirs %v: %d rows, want 1", dirs, len(rows))
		}
		if rows[0].Reverse != nil || rows[0].ReverseSentence != "" || rows[0].ReverseHasText {
			t.Errorf("dirs %v: row presents the stored self-edge as its own reverse: %+v", dirs, rows[0])
		}
	}
}
