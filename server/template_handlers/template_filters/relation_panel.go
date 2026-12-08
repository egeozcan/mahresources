package template_filters

import (
	"fmt"
	"sort"
	"strings"

	"github.com/flosch/pongo2/v4"

	"mahresources/models"
	"mahresources/shortcodes"
)

// RelationPanel is the group page's Relations section: the group's outgoing and
// incoming relations as sentences, a mirrored pair shown once.
type RelationPanel struct {
	// Count is Outgoing.Total + Incoming.Total: the rows after folding and before
	// the display caps. It is not a distinct-fact count.
	Count              int
	Outgoing, Incoming RelationSection
}

// RelationSection is one direction of the panel.
type RelationSection struct {
	Enabled bool // the section config shows this direction
	// Total is the rows after folding; Shown is how many are rendered (the cap);
	// Paired is how many incoming rows were folded into an outgoing row.
	Total, Shown, Paired int
	HasRaw               bool // the direction's preload is non-empty (offers "See all")
	Rows                 []RelationRow
}

// RelationRow is one rendered relation. Every control on the row targets Subject.
type RelationRow struct {
	Subject         *models.GroupRelation
	Reverse         *models.GroupRelation // the subject's reverse row (R1); nil when none exists
	Other           *models.Group         // the far group
	Sentence        string                // "Alice Moreau works at Acme Robotics"
	ReverseSentence string                // "" when Reverse is nil
	TypeHasReverse  bool
	// ReverseHasText is true when Reverse has a Name, or a Description that is
	// non-empty once [comment] regions are stripped and whitespace trimmed.
	ReverseHasText bool
	// DeleteConfirm is the literal text of the row's delete confirmation.
	DeleteConfirm string
}

// RelationListRow is one /relations row, resolved in Go because Pongo cannot index
// a map[uint]. Subject is the DB row the row's controls target.
type RelationListRow struct {
	Subject         *models.GroupRelation
	Reverse         *models.GroupRelation
	Sentence        string
	ReverseSentence string
	TypeHasReverse  bool
	ReverseHasText  bool
	DeleteConfirm   string
}

// RelationSentence reads a relation in order: From, type, To. A missing group or
// type reads "unknown group" / "unknown type", the wording accessible names and
// confirm texts use.
func RelationSentence(from, to *models.Group, typ *models.GroupRelationType) string {
	name := func(g *models.Group) string {
		if g == nil {
			return "unknown group"
		}
		return g.Name
	}
	typeName := "unknown type"
	if typ != nil {
		typeName = typ.Name
	}
	return name(from) + " " + typeName + " " + name(to)
}

// RelationDeleteConfirm is the confirm text of deleting one relation row. The
// reverse row is deleted with it (DeleteRelationship), so the text names it when
// it exists and says "if any" when the type promises one that was not found.
func RelationDeleteConfirm(sentence, reverseSentence string, typeHasReverse bool) string {
	switch {
	case reverseSentence != "":
		return `Delete "` + sentence + `"? This also deletes its reverse, "` + reverseSentence + `".`
	case typeHasReverse:
		return `Delete "` + sentence + `"? Its reverse, if any, is deleted too.`
	default:
		return `Delete "` + sentence + `"?`
	}
}

// RelationTypeDeleteConfirm is the confirm text of deleting a relation type. With
// counted set (the viewer is an editor and the principal is unscoped, so the
// counts exist) it names how many relations go with the type, and with a reverse
// type distinct from this one, how many of that type go too; the reverse type
// itself is kept, as DeleteRelationshipType does. Without counts it says only
// that the relations are deleted.
func RelationTypeDeleteConfirm(t *models.GroupRelationType, count, reverseCount int64, counted bool) string {
	if !counted {
		return `Delete the relation type "` + t.Name + `" and its relations?`
	}
	hasOtherReverse := t.BackRelationId != nil && *t.BackRelationId != t.ID
	if !hasOtherReverse {
		reverseCount = 0
	}
	if count == 0 && reverseCount == 0 {
		if !hasOtherReverse {
			return `Delete the relation type "` + t.Name + `"? It has no relations.`
		}
		reverseName := "its reverse type"
		if t.BackRelation != nil {
			reverseName += ` "` + t.BackRelation.Name + `"`
		}
		return `Delete the relation type "` + t.Name + `"? Neither it nor ` + reverseName + " has relations; the reverse type itself is kept."
	}
	plural := func(n int64) string {
		if n == 1 {
			return "1 relation"
		}
		return fmt.Sprintf("%d relations", n)
	}
	verb := func(n int64) string {
		if n == 1 {
			return "is"
		}
		return "are"
	}
	text := `Delete the relation type "` + t.Name + `"? Its ` + plural(count) + " " + verb(count) + " deleted too"
	if hasOtherReverse {
		reverseName := "its reverse type"
		if t.BackRelation != nil {
			reverseName = `its reverse type "` + t.BackRelation.Name + `"`
		}
		text += fmt.Sprintf(", and so %s the %s of %s; the reverse type itself is kept", verb(reverseCount), plural(reverseCount), reverseName)
	}
	return text + "."
}

func hasOwnText(r *models.GroupRelation) bool {
	if r == nil {
		return false
	}
	return r.Name != "" || strings.TrimSpace(shortcodes.StripTemplateComments(r.Description)) != ""
}

type panelKey struct{ far, typ uint }

// BuildRelationPanel builds the panel for g from its preloaded Relationships
// (g -> X, with ToGroup and RelationType) and BackRelations (X -> g, with
// FromGroup and RelationType). forward and reverse are the section config's
// flags; limit caps the rows rendered per direction.
//
// A pair is two DB rows: S (g -> X, type T) and, when T has a reverse type B, the
// row X -> g of type B. The reverse lookup runs in both directions whatever the
// flags say, each direction indexed once by (far group, type), so a row can name
// its pair even when the other direction is hidden. Folding happens only with
// both directions on, and removes an incoming row only when it is the reverse of
// a rendered outgoing row (the rule is directional, like DeleteRelationship).
func BuildRelationPanel(g *models.Group, forward, reverse bool, limit int) RelationPanel {
	var panel RelationPanel
	panel.Outgoing.Enabled, panel.Incoming.Enabled = forward, reverse
	if g == nil {
		return panel
	}
	panel.Outgoing.HasRaw = len(g.Relationships) > 0
	panel.Incoming.HasRaw = len(g.BackRelations) > 0
	if !forward && !reverse {
		// Neither list is shown, so nothing is indexed, sorted or folded.
		return panel
	}

	// Rows with a nil far group or type are skipped (and not counted): they would
	// dereference nil, and FK cascades make them unexpected.
	var outgoing, incoming []*models.GroupRelation
	outByKey := map[panelKey]*models.GroupRelation{}
	inByKey := map[panelKey]*models.GroupRelation{}
	for _, r := range g.Relationships {
		if r != nil && r.ToGroup != nil && r.RelationType != nil {
			outgoing = append(outgoing, r)
			outByKey[panelKey{r.ToGroup.ID, r.RelationType.ID}] = r
		}
	}
	for _, r := range g.BackRelations {
		if r != nil && r.FromGroup != nil && r.RelationType != nil {
			incoming = append(incoming, r)
			inByKey[panelKey{r.FromGroup.ID, r.RelationType.ID}] = r
		}
	}

	far := func(r *models.GroupRelation, isOutgoing bool) *models.Group {
		if isOutgoing {
			return r.ToGroup
		}
		return r.FromGroup
	}
	// sortRows orders rows by type name, far group name, then ID. The lowercase
	// names are computed once per row, not once per comparison.
	sortRows := func(rows []*models.GroupRelation, isOutgoing bool) {
		type keyed struct {
			r            *models.GroupRelation
			typ, farName string
		}
		keys := make([]keyed, len(rows))
		for i, r := range rows {
			keys[i] = keyed{r, strings.ToLower(r.RelationType.Name), strings.ToLower(far(r, isOutgoing).Name)}
		}
		sort.SliceStable(keys, func(i, j int) bool {
			a, b := keys[i], keys[j]
			if a.typ != b.typ {
				return a.typ < b.typ
			}
			if a.farName != b.farName {
				return a.farName < b.farName
			}
			return a.r.ID < b.r.ID
		})
		for i := range keys {
			rows[i] = keys[i].r
		}
	}
	row := func(r *models.GroupRelation, isOutgoing bool) RelationRow {
		other := far(r, isOutgoing)
		var rev *models.GroupRelation
		if back := r.RelationType.BackRelationId; back != nil {
			if isOutgoing {
				rev = inByKey[panelKey{other.ID, *back}]
			} else {
				rev = outByKey[panelKey{other.ID, *back}]
			}
		}
		if rev != nil && rev.ID == r.ID {
			// A self-edge of a self-reverse type swaps to its own key; it is not a
			// separate reverse row.
			rev = nil
		}
		out := RelationRow{Subject: r, Reverse: rev, Other: other, TypeHasReverse: r.RelationType.BackRelationId != nil, ReverseHasText: hasOwnText(rev)}
		if isOutgoing {
			out.Sentence = RelationSentence(g, other, r.RelationType)
			if rev != nil {
				out.ReverseSentence = RelationSentence(other, g, rev.RelationType)
			}
		} else {
			out.Sentence = RelationSentence(other, g, r.RelationType)
			if rev != nil {
				out.ReverseSentence = RelationSentence(g, other, rev.RelationType)
			}
		}
		out.DeleteConfirm = RelationDeleteConfirm(out.Sentence, out.ReverseSentence, out.TypeHasReverse)
		return out
	}

	if !forward {
		outgoing = nil
	}
	if !reverse {
		incoming = nil
	}
	sortRows(outgoing, true)
	sortRows(incoming, false)

	if limit < 0 {
		limit = 0
	}
	shownOut := outgoing[:min(limit, len(outgoing))]
	for _, r := range shownOut {
		panel.Outgoing.Rows = append(panel.Outgoing.Rows, row(r, true))
	}
	panel.Outgoing.Total, panel.Outgoing.Shown = len(outgoing), len(shownOut)

	if forward && reverse {
		// A self-edge (g -> g, only possible through import or legacy data) is the
		// same DB row in both preloads. Incoming drops it only when Outgoing
		// actually rendered it (so the page has one id="relation-N" for it); past
		// the Outgoing cap it stays in Incoming. Such rows are neither counted nor
		// Paired. Incoming.HasRaw stays true either way.
		folded := map[uint]bool{}
		rendered := map[uint]bool{}
		for _, r := range panel.Outgoing.Rows {
			rendered[r.Subject.ID] = true
			if r.Reverse != nil {
				folded[r.Reverse.ID] = true
			}
		}
		kept := incoming[:0:0]
		for _, r := range incoming {
			if rendered[r.ID] {
				continue
			}
			if folded[r.ID] {
				panel.Incoming.Paired++
			} else {
				kept = append(kept, r)
			}
		}
		incoming = kept
	}
	shownIn := incoming[:min(limit, len(incoming))]
	for _, r := range shownIn {
		panel.Incoming.Rows = append(panel.Incoming.Rows, row(r, false))
	}
	panel.Incoming.Total, panel.Incoming.Shown = len(incoming), len(shownIn)
	panel.Count = panel.Outgoing.Total + panel.Incoming.Total
	if forward && reverse {
		// A self-edge past the Outgoing cap is listed in both totals but is one relation.
		inOut := map[uint]bool{}
		for _, r := range outgoing {
			inOut[r.ID] = true
		}
		for _, r := range incoming {
			if inOut[r.ID] {
				panel.Count--
			}
		}
	}
	return panel
}

func relationPanelFilter(in, param *pongo2.Value) (*pongo2.Value, *pongo2.Error) {
	var group *models.Group
	switch g := in.Interface().(type) {
	case *models.Group:
		group = g
	case models.Group:
		group = &g
	}
	var cfg models.GroupRelationsConfig
	switch c := param.Interface().(type) {
	case models.GroupRelationsConfig:
		cfg = c
	case *models.GroupRelationsConfig:
		if c != nil {
			cfg = *c
		}
	default:
		return nil, &pongo2.Error{Sender: "filter:relationPanel", OrigError: fmt.Errorf("relationPanel needs the relations section config, got %T", param.Interface())}
	}
	return pongo2.AsValue(BuildRelationPanel(group, cfg.ForwardRelations, cfg.ReverseRelations, 50)), nil
}

// relationListRowsFilter resolves each /relations row's reverse row and sentences:
// relations|relationListRows:reverses, with reverses the provider's
// map[subject ID]*GroupRelation.
func relationListRowsFilter(in, param *pongo2.Value) (*pongo2.Value, *pongo2.Error) {
	relations, _ := in.Interface().([]*models.GroupRelation)
	reverses, _ := param.Interface().(map[uint]*models.GroupRelation)
	rows := make([]RelationListRow, 0, len(relations))
	for _, r := range relations {
		if r == nil {
			continue
		}
		rev := reverses[r.ID]
		row := RelationListRow{
			Subject:        r,
			Reverse:        rev,
			Sentence:       RelationSentence(r.FromGroup, r.ToGroup, r.RelationType),
			TypeHasReverse: r.RelationType != nil && r.RelationType.BackRelationId != nil,
			ReverseHasText: hasOwnText(rev),
		}
		if rev != nil {
			// The reverse row's endpoints are the subject's, swapped (R1), so its
			// groups are the subject's loaded ones: the reverse row itself carries none.
			row.ReverseSentence = RelationSentence(r.ToGroup, r.FromGroup, rev.RelationType)
		}
		row.DeleteConfirm = RelationDeleteConfirm(row.Sentence, row.ReverseSentence, row.TypeHasReverse)
		rows = append(rows, row)
	}
	return pongo2.AsValue(rows), nil
}

func init() {
	for name, fn := range map[string]pongo2.FilterFunction{
		"relationPanel":    relationPanelFilter,
		"relationListRows": relationListRowsFilter,
	} {
		if err := pongo2.RegisterFilter(name, fn); err != nil {
			fmt.Println("error when registering "+name+" filter", err)
		}
	}
}
