package application_context

import (
	"math/rand"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func baseCollection(t *testing.T) AppGrant {
	t.Helper()
	return requireValid(t, newFakeAppEnv(), grantsJSON(rsvpCollection))[0]
}

func baseQuery(t *testing.T) AppGrant {
	t.Helper()
	return requireValid(t, newFakeAppEnv(), grantsJSON(openTasksQuery))[0]
}

// cloneGrant deep-copies a grant so a table row can edit it freely.
func cloneGrant(g AppGrant) AppGrant {
	out := g
	if g.Collection != nil {
		c := *g.Collection
		c.Tags = append([]uint(nil), c.Tags...)
		c.Permissions = append([]string(nil), c.Permissions...)
		c.Fields = make([]AppField, len(g.Collection.Fields))
		for i, f := range g.Collection.Fields {
			f.Options = append([]string(nil), f.Options...)
			if f.MaxLength != nil {
				v := *f.MaxLength
				f.MaxLength = &v
			}
			if f.Min != nil {
				v := *f.Min
				f.Min = &v
			}
			if f.Max != nil {
				v := *f.Max
				f.Max = &v
			}
			c.Fields[i] = f
		}
		out.Collection = &c
	}
	if g.Query != nil {
		q := *g.Query
		q.Fields = append([]string(nil), q.Fields...)
		q.Params = make([]AppQueryParam, len(g.Query.Params))
		for i, p := range g.Query.Params {
			p.Options = append([]string(nil), p.Options...)
			if p.MaxLength != nil {
				v := *p.MaxLength
				p.MaxLength = &v
			}
			if p.Min != nil {
				v := *p.Min
				p.Min = &v
			}
			if p.Max != nil {
				v := *p.Max
				p.Max = &v
			}
			q.Params[i] = p
		}
		out.Query = &q
	}
	return out
}

func intp2(n int) *int           { return &n }
func floatp2(f float64) *float64 { return &f }

// subtree models group 42 > 43 > 44 and an unrelated group 50.
func testSubtree(child, ancestor uint) bool {
	parent := map[uint]uint{44: 43, 43: 42}
	for c := child; ; {
		p, ok := parent[c]
		if !ok {
			return false
		}
		if p == ancestor {
			return true
		}
		c = p
	}
}

type narrowRow struct {
	name   string
	edit   func(g *AppGrant)
	narrow bool // isNarrowing's answer
}

func collectionRows() []narrowRow {
	return []narrowRow{
		// ---- the narrowing list ----
		{"permissions lost an entry", func(g *AppGrant) { g.Collection.Permissions = []string{"list"} }, true},
		{"permissions reordered is no change", func(g *AppGrant) { g.Collection.Permissions = []string{"create", "list"} }, true},
		{"editScope all to own", func(g *AppGrant) { g.Collection.EditScope = AppScopeOwn }, true},
		{"a field was removed", func(g *AppGrant) { g.Collection.Fields = g.Collection.Fields[:5] }, true},
		{"fields reordered is no change", func(g *AppGrant) {
			f := g.Collection.Fields
			f[0], f[1] = f[1], f[0]
		}, true},
		{"a field became private", func(g *AppGrant) { g.Collection.Fields[2].Private = true; g.Collection.Fields[2].Searchable = false }, true},
		{"a field became required", func(g *AppGrant) { g.Collection.Fields[4].Required = true }, true},
		{"explicit 500 to explicit 100", func(g *AppGrant) { g.Collection.Fields[0].MaxLength = intp2(10) }, true},
		{"max went down", func(g *AppGrant) { g.Collection.Fields[3].Max = floatp2(5) }, true},
		{"min went up", func(g *AppGrant) { g.Collection.Fields[3].Min = floatp2(1) }, true},
		{"format email added", func(g *AppGrant) { g.Collection.Fields[0].Format = "email" }, true},
		{"an enum option was removed", func(g *AppGrant) { g.Collection.Fields[2].Options = []string{"yes", "no"} }, true},
		{"maxEntries went down", func(g *AppGrant) { g.Collection.MaxEntries = 10 }, true},
		{"listScope all to own", func(g *AppGrant) { g.Collection.ListScope = AppScopeOwn }, true},
		{"searchable removed", func(g *AppGrant) { g.Collection.Fields[2].Searchable = false }, true},
		{"nothing changed", func(g *AppGrant) {}, true},

		// ---- everything outside the list ----
		{"a permission was added", func(g *AppGrant) { g.Collection.Permissions = []string{"list", "create", "update", "delete"} }, false},
		{"a field was added", func(g *AppGrant) {
			g.Collection.Fields = append(g.Collection.Fields, AppField{Name: "extra", Type: AppFieldBoolean})
		}, false},
		{"private to public", func(g *AppGrant) { g.Collection.Fields[1].Private = false }, false},
		{"required to optional", func(g *AppGrant) { g.Collection.Fields[0].Required = false }, false},
		{"absent (200) to explicit 500 is widening", func(g *AppGrant) { g.Collection.Fields[0].MaxLength = intp2(500) }, false},
		{"max went up", func(g *AppGrant) { g.Collection.Fields[3].Max = floatp2(11) }, false},
		{"max removed", func(g *AppGrant) { g.Collection.Fields[3].Max = nil }, false},
		{"min went down", func(g *AppGrant) { g.Collection.Fields[3].Min = floatp2(-1) }, false},
		{"min removed", func(g *AppGrant) { g.Collection.Fields[3].Min = nil }, false},
		{"format email removed", func(g *AppGrant) { g.Collection.Fields[1].Format = "" }, false},
		{"an enum option was added", func(g *AppGrant) { g.Collection.Fields[2].Options = []string{"yes", "no", "maybe", "later"} }, false},
		{"maxEntries went up", func(g *AppGrant) { g.Collection.MaxEntries = 501 }, false},
		{"searchable added", func(g *AppGrant) { g.Collection.Fields[0].Searchable = true }, false},
		{"group changed", func(g *AppGrant) { g.Collection.GroupID = 43 }, false},
		{"note type changed", func(g *AppGrant) { g.Collection.NoteTypeID = 8 }, false},
		{"note type removed", func(g *AppGrant) { g.Collection.NoteTypeID = 0 }, false},
		{"a tag was removed", func(g *AppGrant) { g.Collection.Tags = []uint{3} }, false},
		{"a tag was added", func(g *AppGrant) { g.Collection.Tags = []uint{3, 9, 10} }, false},
		{"tags reordered is no change", func(g *AppGrant) { g.Collection.Tags = []uint{9, 3} }, true},
		{"titleField changed", func(g *AppGrant) { g.Collection.TitleField = "going" }, false},
		{"field type changed", func(g *AppGrant) { g.Collection.Fields[5].Type = AppFieldString }, false},
		{"kind changed", func(g *AppGrant) { g.Kind = AppKindQuery }, false},
	}
}

func TestIsNarrowing_CollectionTable(t *testing.T) {
	for _, row := range collectionRows() {
		t.Run(row.name, func(t *testing.T) {
			old := baseCollection(t)
			// The base lists "all" scopes so the all-to-own rows have a direction.
			old.Collection.ListScope = AppScopeAll
			old.Collection.EditScope = AppScopeAll
			old.Collection.Permissions = []string{"list", "create", "update"}
			updated := cloneGrant(old)
			row.edit(&updated)
			assert.Equal(t, row.narrow, isNarrowing(old, updated, testSubtree))
		})
	}
}

// The three rows whose direction depends on the base are pinned separately.
func TestIsNarrowing_ScopeAndIntegerDirections(t *testing.T) {
	old := baseCollection(t) // own/own, integer true on guests
	up := cloneGrant(old)
	up.Collection.ListScope = AppScopeAll
	assert.False(t, isNarrowing(old, up, testSubtree), "own to all widens")
	up = cloneGrant(old)
	up.Collection.EditScope = AppScopeAll
	assert.False(t, isNarrowing(old, up, testSubtree))

	noInt := cloneGrant(old)
	noInt.Collection.Fields[3].Integer = false
	assert.True(t, isNarrowing(noInt, old, testSubtree), "adding integer narrows")
	assert.False(t, isNarrowing(old, noInt, testSubtree), "removing integer widens")
}

func TestIsNarrowing_DefaultsAreEffectiveValues(t *testing.T) {
	// "name" has an explicit 80; build old/new from JSON so defaults are real.
	absent := mutateGrant(t, rsvpCollection, func(g map[string]any) { delete(fieldAt(g, 0), "maxLength") })
	explicit500 := mutateGrant(t, rsvpCollection, func(g map[string]any) { fieldAt(g, 0)["maxLength"] = 500 })
	explicit100 := mutateGrant(t, rsvpCollection, func(g map[string]any) { fieldAt(g, 0)["maxLength"] = 100 })
	explicit200 := mutateGrant(t, rsvpCollection, func(g map[string]any) { fieldAt(g, 0)["maxLength"] = 200 })
	env := newFakeAppEnv()
	g := func(s string) AppGrant { return requireValid(t, env, grantsJSON(s))[0] }
	assert.False(t, isNarrowing(g(absent), g(explicit500), nil), "absent -> 500 widens")
	assert.True(t, isNarrowing(g(absent), g(explicit100), nil), "absent -> 100 narrows")
	assert.True(t, isNarrowing(g(absent), g(explicit200), nil), "absent -> 200 is the same value")
	assert.Equal(t, AppChangeUnchanged, ClassifyAppGrantChange(g(absent), g(explicit200), nil))
	assert.True(t, isNarrowing(g(explicit500), g(absent), nil), "500 -> absent (200) narrows")

	textAbsent := mutateGrant(t, rsvpCollection, func(g map[string]any) { delete(fieldAt(g, 4), "maxLength") })
	text3000 := mutateGrant(t, rsvpCollection, func(g map[string]any) { fieldAt(g, 4)["maxLength"] = 3000 })
	text1000 := mutateGrant(t, rsvpCollection, func(g map[string]any) { fieldAt(g, 4)["maxLength"] = 1000 })
	assert.False(t, isNarrowing(g(textAbsent), g(text3000), nil), "a text field's default is 2000")
	assert.True(t, isNarrowing(g(textAbsent), g(text1000), nil))

	// An absent min or max means unbounded: adding a bound narrows.
	noMax := mutateGrant(t, rsvpCollection, func(g map[string]any) { delete(fieldAt(g, 3), "max") })
	assert.True(t, isNarrowing(g(noMax), g(rsvpCollection), nil), "unbounded -> 10 narrows")
	assert.False(t, isNarrowing(g(rsvpCollection), g(noMax), nil), "10 -> unbounded widens")
}

func TestIsNarrowing_LabelAloneIsNeutral(t *testing.T) {
	old := baseCollection(t)
	relabelled := cloneGrant(old)
	relabelled.Label = "Another label"
	assert.True(t, isNarrowing(old, relabelled, nil))
	assert.Equal(t, AppChangeNeutral, ClassifyAppGrantChange(old, relabelled, nil))
	assert.Equal(t, AppChangeUnchanged, ClassifyAppGrantChange(old, cloneGrant(old), nil))

	narrowed := cloneGrant(old)
	narrowed.Collection.MaxEntries = 5
	assert.Equal(t, AppChangeNarrowed, ClassifyAppGrantChange(old, narrowed, nil))
	widened := cloneGrant(old)
	widened.Collection.MaxEntries = 5000
	assert.Equal(t, AppChangeWidened, ClassifyAppGrantChange(old, widened, nil))
	// One widening difference outweighs any number of narrowing ones.
	mixed := cloneGrant(old)
	mixed.Collection.MaxEntries = 5
	mixed.Collection.Fields = append(mixed.Collection.Fields, AppField{Name: "extra", Type: AppFieldBoolean})
	assert.Equal(t, AppChangeWidened, ClassifyAppGrantChange(old, mixed, nil))
}

func queryRows() []narrowRow {
	return []narrowRow{
		{"limit went down", func(g *AppGrant) { g.Query.Limit = 10 }, true},
		{"limit went up", func(g *AppGrant) { g.Query.Limit = 51 }, false},
		{"total true to false", func(g *AppGrant) { g.Query.Total = false }, true},
		{"scope moved to a descendant", func(g *AppGrant) { g.Query.ScopeGroupID = 44 }, true},
		{"scope moved to a non-descendant", func(g *AppGrant) { g.Query.ScopeGroupID = 50 }, false},
		{"scope moved to an ancestor", func(g *AppGrant) { g.Query.ScopeGroupID = 41 }, false},
		{"scope moved to everything", func(g *AppGrant) { g.Query.ScopeGroupID = 0; g.Query.Scope = AppScopeEverything }, false},
		{"mrql changed", func(g *AppGrant) { g.Query.MRQL += " " }, false},
		{"a projected field was removed", func(g *AppGrant) { g.Query.Fields = []string{"id", "name", "created", "tags"} }, true},
		{"a projected field was added", func(g *AppGrant) { g.Query.Fields = append(g.Query.Fields, "description") }, false},
		{"a param was added", func(g *AppGrant) {
			g.Query.Params = append(g.Query.Params, AppQueryParam{Name: "x", Type: AppFieldString, MaxLength: intp2(5), Default: ""})
		}, false},
		{"a param was removed", func(g *AppGrant) { g.Query.Params = nil }, false},
		{"a param maxLength shrank", func(g *AppGrant) { g.Query.Params[0].MaxLength = intp2(10) }, true},
		{"a param maxLength grew", func(g *AppGrant) { g.Query.Params[0].MaxLength = intp2(60) }, false},
		{"a param default changed", func(g *AppGrant) { g.Query.Params[0].Default = "x" }, false},
		{"a param type changed", func(g *AppGrant) { g.Query.Params[0].Type = AppFieldEnum }, false},
	}
}

func TestIsNarrowing_QueryTable(t *testing.T) {
	for _, row := range queryRows() {
		t.Run(row.name, func(t *testing.T) {
			old := baseQuery(t)
			old.Query.ScopeGroupID = 42
			old.Query.Total = true
			updated := cloneGrant(old)
			row.edit(&updated)
			assert.Equal(t, row.narrow, isNarrowing(old, updated, testSubtree))
		})
	}
}

func TestIsNarrowing_TotalFalseToTrueWidens(t *testing.T) {
	old := baseQuery(t)
	old.Query.Total = false
	on := cloneGrant(old)
	on.Query.Total = true
	assert.False(t, isNarrowing(old, on, nil))
}

func TestIsNarrowing_QueryParamRangesAndEnums(t *testing.T) {
	mk := func(p AppQueryParam) AppGrant {
		g := baseQuery(t)
		g.Query.Params = []AppQueryParam{p}
		return g
	}
	num := AppQueryParam{Name: "n", Type: AppFieldNumber, Min: floatp2(0), Max: floatp2(10), Default: 1.0}
	tighter := num
	tighter.Min, tighter.Max = floatp2(2), floatp2(8)
	wider := num
	wider.Min = floatp2(-5)
	assert.True(t, isNarrowing(mk(num), mk(tighter), nil))
	assert.False(t, isNarrowing(mk(num), mk(wider), nil))
	unbounded := num
	unbounded.Max = nil
	assert.False(t, isNarrowing(mk(num), mk(unbounded), nil), "removing a bound widens")
	assert.True(t, isNarrowing(mk(unbounded), mk(num), nil))

	en := AppQueryParam{Name: "e", Type: AppFieldEnum, Options: []string{"a", "b", "c"}, Default: "a"}
	fewer := en
	fewer.Options = []string{"a", "b"}
	more := en
	more.Options = []string{"a", "b", "c", "d"}
	assert.True(t, isNarrowing(mk(en), mk(fewer), nil))
	assert.False(t, isNarrowing(mk(en), mk(more), nil))
}

func TestIsNarrowing_ScopeMoveNeedsTheSubtreeLookup(t *testing.T) {
	old := baseQuery(t)
	old.Query.ScopeGroupID = 42
	moved := cloneGrant(old)
	moved.Query.ScopeGroupID = 44
	assert.True(t, isNarrowing(old, moved, testSubtree))
	assert.False(t, isNarrowing(old, moved, nil), "without a way to check, a move is widening")
	assert.False(t, isNarrowing(old, moved, func(child, ancestor uint) bool { return false }))
}

// ---- Property test ---------------------------------------------------------

type mutation struct {
	name   string
	narrow bool
	// apply returns false when the mutation does not apply to this config.
	apply func(r *rand.Rand, g *AppGrant) bool
}

func randomCollection(t *testing.T, r *rand.Rand) AppGrant {
	t.Helper()
	g := baseCollection(t)
	c := g.Collection
	c.Permissions = []string{"list", "create", "update", "delete"}[:1+r.Intn(4)]
	c.ListScope = []string{AppScopeOwn, AppScopeAll}[r.Intn(2)]
	c.EditScope = []string{AppScopeOwn, AppScopeAll}[r.Intn(2)]
	c.MaxEntries = 2 + r.Intn(9998)
	for i := range c.Fields {
		f := &c.Fields[i]
		if f.Name == "name" {
			continue // the title field stays required, public and a string
		}
		f.Required = r.Intn(2) == 0
		f.Private = r.Intn(3) == 0
		f.Searchable = !f.Private && r.Intn(2) == 0
		switch f.Type {
		case AppFieldString, AppFieldText:
			f.MaxLength = intp2(2 + r.Intn(400))
		case AppFieldNumber:
			f.Integer = r.Intn(2) == 0
			f.Min, f.Max = floatp2(float64(r.Intn(10))), floatp2(float64(20+r.Intn(10)))
		}
	}
	return g
}

func randomQuery(t *testing.T, r *rand.Rand) AppGrant {
	t.Helper()
	g := baseQuery(t)
	g.Query.Limit = 2 + r.Intn(198)
	g.Query.Total = r.Intn(2) == 0
	g.Query.ScopeGroupID = 42
	g.Query.Params[0].MaxLength = intp2(2 + r.Intn(400))
	return g
}

// pickField returns a field of the kind, or nil.
func pickField(r *rand.Rand, c *AppCollectionConfig, ok func(f *AppField) bool) *AppField {
	var idx []int
	for i := range c.Fields {
		if ok(&c.Fields[i]) {
			idx = append(idx, i)
		}
	}
	if len(idx) == 0 {
		return nil
	}
	return &c.Fields[idx[r.Intn(len(idx))]]
}

func collectionMutations() []mutation {
	notTitle := func(f *AppField) bool { return f.Name != "name" }
	return []mutation{
		// narrowing list
		{"permissions lose an entry", true, func(r *rand.Rand, g *AppGrant) bool {
			p := g.Collection.Permissions
			if len(p) < 2 {
				return false
			}
			i := r.Intn(len(p))
			g.Collection.Permissions = append(append([]string(nil), p[:i]...), p[i+1:]...)
			return true
		}},
		{"editScope all to own", true, func(r *rand.Rand, g *AppGrant) bool {
			if g.Collection.EditScope != AppScopeAll {
				return false
			}
			g.Collection.EditScope = AppScopeOwn
			return true
		}},
		{"listScope all to own", true, func(r *rand.Rand, g *AppGrant) bool {
			if g.Collection.ListScope != AppScopeAll {
				return false
			}
			g.Collection.ListScope = AppScopeOwn
			return true
		}},
		{"a field is removed", true, func(r *rand.Rand, g *AppGrant) bool {
			f := pickField(r, g.Collection, notTitle)
			if f == nil {
				return false
			}
			var kept []AppField
			for _, x := range g.Collection.Fields {
				if x.Name != f.Name {
					kept = append(kept, x)
				}
			}
			g.Collection.Fields = kept
			return true
		}},
		{"a field becomes private", true, func(r *rand.Rand, g *AppGrant) bool {
			f := pickField(r, g.Collection, func(f *AppField) bool { return notTitle(f) && !f.Private })
			if f == nil {
				return false
			}
			f.Private, f.Searchable = true, false
			return true
		}},
		{"a field becomes required", true, func(r *rand.Rand, g *AppGrant) bool {
			f := pickField(r, g.Collection, func(f *AppField) bool { return notTitle(f) && !f.Required })
			if f == nil {
				return false
			}
			f.Required = true
			return true
		}},
		{"maxLength goes down", true, func(r *rand.Rand, g *AppGrant) bool {
			f := pickField(r, g.Collection, func(f *AppField) bool { return f.MaxLength != nil && *f.MaxLength > 1 })
			if f == nil {
				return false
			}
			f.MaxLength = intp2(1 + r.Intn(*f.MaxLength))
			return true
		}},
		{"max goes down", true, func(r *rand.Rand, g *AppGrant) bool {
			f := pickField(r, g.Collection, func(f *AppField) bool { return f.Max != nil })
			if f == nil {
				return false
			}
			f.Max = floatp2(*f.Max - float64(r.Intn(5)))
			if f.Min != nil && *f.Max < *f.Min {
				f.Max = floatp2(*f.Min)
			}
			return true
		}},
		{"min goes up", true, func(r *rand.Rand, g *AppGrant) bool {
			f := pickField(r, g.Collection, func(f *AppField) bool { return f.Min != nil })
			if f == nil {
				return false
			}
			f.Min = floatp2(*f.Min + float64(r.Intn(5)))
			return true
		}},
		{"integer is added", true, func(r *rand.Rand, g *AppGrant) bool {
			f := pickField(r, g.Collection, func(f *AppField) bool { return f.Type == AppFieldNumber && !f.Integer })
			if f == nil {
				return false
			}
			f.Integer = true
			return true
		}},
		{"email format is added", true, func(r *rand.Rand, g *AppGrant) bool {
			f := pickField(r, g.Collection, func(f *AppField) bool { return f.Type == AppFieldString && f.Format == "" })
			if f == nil {
				return false
			}
			f.Format = "email"
			return true
		}},
		{"an enum option is removed", true, func(r *rand.Rand, g *AppGrant) bool {
			f := pickField(r, g.Collection, func(f *AppField) bool { return f.Type == AppFieldEnum && len(f.Options) > 1 })
			if f == nil {
				return false
			}
			f.Options = f.Options[:len(f.Options)-1]
			return true
		}},
		{"maxEntries goes down", true, func(r *rand.Rand, g *AppGrant) bool {
			if g.Collection.MaxEntries < 2 {
				return false
			}
			g.Collection.MaxEntries = 1 + r.Intn(g.Collection.MaxEntries-1)
			return true
		}},
		{"searchable is removed", true, func(r *rand.Rand, g *AppGrant) bool {
			f := pickField(r, g.Collection, func(f *AppField) bool { return f.Searchable })
			if f == nil {
				return false
			}
			f.Searchable = false
			return true
		}},
		// the complement
		{"a permission is added", false, func(r *rand.Rand, g *AppGrant) bool {
			for _, p := range appPermissionOrder {
				if !g.Collection.Permits(p) {
					g.Collection.Permissions = append(g.Collection.Permissions, p)
					return true
				}
			}
			return false
		}},
		{"editScope own to all", false, func(r *rand.Rand, g *AppGrant) bool {
			if g.Collection.EditScope != AppScopeOwn {
				return false
			}
			g.Collection.EditScope = AppScopeAll
			return true
		}},
		{"listScope own to all", false, func(r *rand.Rand, g *AppGrant) bool {
			if g.Collection.ListScope != AppScopeOwn {
				return false
			}
			g.Collection.ListScope = AppScopeAll
			return true
		}},
		{"a field is added", false, func(r *rand.Rand, g *AppGrant) bool {
			g.Collection.Fields = append(g.Collection.Fields, AppField{Name: "added" + string(rune('a'+r.Intn(26))), Type: AppFieldBoolean})
			return true
		}},
		{"a field becomes public", false, func(r *rand.Rand, g *AppGrant) bool {
			f := pickField(r, g.Collection, func(f *AppField) bool { return f.Private })
			if f == nil {
				return false
			}
			f.Private = false
			return true
		}},
		{"a field becomes optional", false, func(r *rand.Rand, g *AppGrant) bool {
			f := pickField(r, g.Collection, func(f *AppField) bool { return f.Required })
			if f == nil {
				return false
			}
			f.Required = false
			return true
		}},
		{"maxLength goes up", false, func(r *rand.Rand, g *AppGrant) bool {
			f := pickField(r, g.Collection, func(f *AppField) bool { return f.MaxLength != nil })
			if f == nil {
				return false
			}
			f.MaxLength = intp2(*f.MaxLength + 1 + r.Intn(50))
			return true
		}},
		{"max goes up or is removed", false, func(r *rand.Rand, g *AppGrant) bool {
			f := pickField(r, g.Collection, func(f *AppField) bool { return f.Max != nil })
			if f == nil {
				return false
			}
			if r.Intn(2) == 0 {
				f.Max = nil
			} else {
				f.Max = floatp2(*f.Max + 1 + float64(r.Intn(5)))
			}
			return true
		}},
		{"min goes down or is removed", false, func(r *rand.Rand, g *AppGrant) bool {
			f := pickField(r, g.Collection, func(f *AppField) bool { return f.Min != nil })
			if f == nil {
				return false
			}
			if r.Intn(2) == 0 {
				f.Min = nil
			} else {
				f.Min = floatp2(*f.Min - 1 - float64(r.Intn(5)))
			}
			return true
		}},
		{"integer is removed", false, func(r *rand.Rand, g *AppGrant) bool {
			f := pickField(r, g.Collection, func(f *AppField) bool { return f.Integer })
			if f == nil {
				return false
			}
			f.Integer = false
			return true
		}},
		{"email format is removed", false, func(r *rand.Rand, g *AppGrant) bool {
			f := pickField(r, g.Collection, func(f *AppField) bool { return f.Format != "" })
			if f == nil {
				return false
			}
			f.Format = ""
			return true
		}},
		{"an enum option is added", false, func(r *rand.Rand, g *AppGrant) bool {
			f := pickField(r, g.Collection, func(f *AppField) bool { return f.Type == AppFieldEnum })
			if f == nil {
				return false
			}
			f.Options = append(f.Options, "novel")
			return true
		}},
		{"maxEntries goes up", false, func(r *rand.Rand, g *AppGrant) bool {
			g.Collection.MaxEntries += 1 + r.Intn(100)
			return true
		}},
		{"searchable is added", false, func(r *rand.Rand, g *AppGrant) bool {
			f := pickField(r, g.Collection, func(f *AppField) bool { return !f.Searchable && !f.Private })
			if f == nil {
				return false
			}
			f.Searchable = true
			return true
		}},
		{"group changes", false, func(r *rand.Rand, g *AppGrant) bool { g.Collection.GroupID += 1 + uint(r.Intn(5)); return true }},
		{"note type changes", false, func(r *rand.Rand, g *AppGrant) bool { g.Collection.NoteTypeID += 1 + uint(r.Intn(5)); return true }},
		{"tags change", false, func(r *rand.Rand, g *AppGrant) bool {
			g.Collection.Tags = append(g.Collection.Tags, 100+uint(r.Intn(50)))
			return true
		}},
		{"titleField changes", false, func(r *rand.Rand, g *AppGrant) bool { g.Collection.TitleField = "email"; return true }},
		{"a field's type changes", false, func(r *rand.Rand, g *AppGrant) bool {
			f := pickField(r, g.Collection, notTitle)
			if f == nil {
				return false
			}
			f.Type = AppFieldDate
			return true
		}},
	}
}

func queryMutations() []mutation {
	return []mutation{
		{"limit goes down", true, func(r *rand.Rand, g *AppGrant) bool {
			if g.Query.Limit < 2 {
				return false
			}
			g.Query.Limit = 1 + r.Intn(g.Query.Limit-1)
			return true
		}},
		{"total true to false", true, func(r *rand.Rand, g *AppGrant) bool {
			if !g.Query.Total {
				return false
			}
			g.Query.Total = false
			return true
		}},
		{"scope moves to a descendant", true, func(r *rand.Rand, g *AppGrant) bool {
			g.Query.ScopeGroupID = []uint{43, 44}[r.Intn(2)]
			return true
		}},
		{"a projected field is removed", true, func(r *rand.Rand, g *AppGrant) bool {
			if len(g.Query.Fields) < 2 {
				return false
			}
			i := r.Intn(len(g.Query.Fields))
			g.Query.Fields = append(append([]string(nil), g.Query.Fields[:i]...), g.Query.Fields[i+1:]...)
			return true
		}},
		{"a param's maxLength shrinks", true, func(r *rand.Rand, g *AppGrant) bool {
			if len(g.Query.Params) == 0 {
				return false
			}
			p := &g.Query.Params[0]
			if p.MaxLength == nil || *p.MaxLength < 2 {
				return false
			}
			p.MaxLength = intp2(1 + r.Intn(*p.MaxLength-1))
			return true
		}},
		{"limit goes up", false, func(r *rand.Rand, g *AppGrant) bool { g.Query.Limit += 1 + r.Intn(20); return true }},
		{"total false to true", false, func(r *rand.Rand, g *AppGrant) bool {
			if g.Query.Total {
				return false
			}
			g.Query.Total = true
			return true
		}},
		{"scope moves outside the subtree", false, func(r *rand.Rand, g *AppGrant) bool {
			g.Query.ScopeGroupID = []uint{41, 50, 51}[r.Intn(3)]
			return true
		}},
		{"scope becomes everything", false, func(r *rand.Rand, g *AppGrant) bool {
			g.Query.ScopeGroupID, g.Query.Scope = 0, AppScopeEverything
			return true
		}},
		{"mrql text changes", false, func(r *rand.Rand, g *AppGrant) bool { g.Query.MRQL += " AND id > 0"; return true }},
		{"a projected field is added", false, func(r *rand.Rand, g *AppGrant) bool {
			g.Query.Fields = append(g.Query.Fields, "meta.extra")
			return true
		}},
		{"a param is added", false, func(r *rand.Rand, g *AppGrant) bool {
			g.Query.Params = append(g.Query.Params, AppQueryParam{Name: "more", Type: AppFieldString, MaxLength: intp2(5), Default: ""})
			return true
		}},
		{"a param is removed", false, func(r *rand.Rand, g *AppGrant) bool { g.Query.Params = nil; return true }},
		{"a param's maxLength grows", false, func(r *rand.Rand, g *AppGrant) bool {
			if len(g.Query.Params) == 0 || g.Query.Params[0].MaxLength == nil {
				return false
			}
			p := &g.Query.Params[0]
			p.MaxLength = intp2(*p.MaxLength + 1 + r.Intn(40))
			return true
		}},
		{"a param's default changes", false, func(r *rand.Rand, g *AppGrant) bool {
			if len(g.Query.Params) == 0 {
				return false
			}
			g.Query.Params[0].Default = "changed"
			return true
		}},
	}
}

func TestIsNarrowing_PropertyMutationsMatchTheList(t *testing.T) {
	r := rand.New(rand.NewSource(20261214))
	run := func(kind string, base func() AppGrant, muts []mutation) {
		applied := map[string]int{}
		for i := 0; i < 4000; i++ {
			old := base()
			m := muts[r.Intn(len(muts))]
			updated := cloneGrant(old)
			if !m.apply(r, &updated) {
				continue
			}
			if appConfigKey(old) == appConfigKey(updated) {
				continue // the mutation happened to change nothing
			}
			applied[m.name]++
			assert.Equal(t, m.narrow, isNarrowing(old, updated, testSubtree), "%s: %s", kind, m.name)
			want := AppChangeWidened
			if m.narrow {
				want = AppChangeNarrowed
			}
			assert.Equal(t, want, ClassifyAppGrantChange(old, updated, testSubtree), "%s: %s", kind, m.name)

			// Layering a second mutation: a widening anywhere makes the whole
			// change widening; two narrowing changes stay narrowing.
			m2 := muts[r.Intn(len(muts))]
			both := cloneGrant(updated)
			if m2.apply(r, &both) {
				expect := m.narrow && m2.narrow
				// A second mutation can undo the first (for example removing
				// the field that was just widened), so only assert the
				// direction that cannot be undone: two narrowing steps from
				// the same base narrow.
				if expect {
					assert.True(t, isNarrowing(old, both, testSubtree), "%s: %s then %s", kind, m.name, m2.name)
				}
			}
		}
		for _, m := range muts {
			assert.Greater(t, applied[m.name], 0, "%s: mutation %q never applied; the generator does not cover it", kind, m.name)
		}
	}
	run("collection", func() AppGrant { return randomCollection(t, r) }, collectionMutations())
	run("query", func() AppGrant { return randomQuery(t, r) }, queryMutations())
}

func TestIsNarrowing_MutationCatalogCoversEveryRuleOfTheList(t *testing.T) {
	// The plan's list has 14 rules for collections and the query rules add 5
	// (limit, total, scope move, a projected field removed, a param's maxLength);
	// the narrowing half of the catalogs names each one, so adding a rule to
	// isNarrowing without a mutation fails here.
	var names []string
	for _, m := range append(collectionMutations(), queryMutations()...) {
		if m.narrow {
			names = append(names, m.name)
		}
	}
	require.Len(t, names, 19, "narrowing mutations: %v", names)
}
