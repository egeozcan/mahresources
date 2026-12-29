package application_context

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mahresources/auth"
	"mahresources/models"
)

// relationListFixture is a family of four people with three kinds of ties:
// parent-of and its reverse child-of, and works-with without a reverse.
type relationListFixture struct {
	admin                    *pluginDBAdapter
	people                   map[string]uint
	parentOf, childOf, works uint
}

func newRelationListFixture(t *testing.T, ctx *MahresourcesContext) relationListFixture {
	t.Helper()
	f := relationListFixture{admin: &pluginDBAdapter{ctx: ctx}, people: map[string]uint{}}

	person, err := f.admin.CreateCategory(map[string]any{"name": "Person"})
	require.NoError(t, err)
	for _, name := range []string{"Helga", "Mira", "Lena", "Theo"} {
		g, err := f.admin.CreateGroup(map[string]any{"name": name, "category_id": person["id"]})
		require.NoError(t, err)
		f.people[name] = uint(g["id"].(float64))
	}

	parent, err := f.admin.CreateRelationType(map[string]any{
		"name": "parent of", "reverse_name": "child of",
		"from_category": person["id"], "to_category": person["id"],
	})
	require.NoError(t, err)
	works, err := f.admin.CreateRelationType(map[string]any{
		"name": "works with", "from_category": person["id"], "to_category": person["id"],
	})
	require.NoError(t, err)
	f.parentOf = uint(parent["id"].(float64))
	f.childOf = uint(parent["back_relation_id"].(float64))
	f.works = uint(works["id"].(float64))

	f.relate(t, "Helga", "Mira", f.parentOf)
	f.relate(t, "Mira", "Lena", f.parentOf)
	f.relate(t, "Mira", "Theo", f.parentOf)
	f.relate(t, "Helga", "Theo", f.works)
	return f
}

func (f relationListFixture) relate(t *testing.T, from, to string, relationType uint) {
	t.Helper()
	_, err := f.admin.CreateGroupRelation(map[string]any{
		"from_group_id":    float64(f.people[from]),
		"to_group_id":      float64(f.people[to]),
		"relation_type_id": float64(relationType),
		"name":             fmt.Sprintf("%s-%s", from, to),
	})
	require.NoError(t, err)
}

// edges reads rows as "from>to:type", in the order they came.
func (f relationListFixture) edges(t *testing.T, a *pluginDBAdapter, filter map[string]any) []string {
	t.Helper()
	rows, err := a.ListGroupRelations(filter)
	require.NoError(t, err)
	names := map[uint]string{}
	for name, id := range f.people {
		names[id] = name
	}
	types := map[uint]string{f.parentOf: "parent", f.childOf: "child", f.works: "works"}
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = names[uint(r["from_group_id"].(float64))] + ">" + names[uint(r["to_group_id"].(float64))] +
			":" + types[uint(r["relation_type_id"].(float64))]
	}
	return out
}

func assertRelationListFilters(t *testing.T, ctx *MahresourcesContext) {
	f := newRelationListFixture(t, ctx)
	id := func(name string) float64 { return float64(f.people[name]) }
	types := func(ids ...uint) []any {
		out := make([]any, len(ids))
		for i, one := range ids {
			out[i] = float64(one)
		}
		return out
	}

	all := []string{
		"Helga>Mira:parent", "Mira>Helga:child", "Mira>Lena:parent", "Lena>Mira:child",
		"Mira>Theo:parent", "Theo>Mira:child", "Helga>Theo:works",
	}
	for _, tc := range []struct {
		name   string
		filter map[string]any
		want   []string
	}{
		{"nothing given: every relation, in the order they were made", map[string]any{}, all},
		{"group_id is either end", map[string]any{"group_id": id("Helga")},
			[]string{"Helga>Mira:parent", "Mira>Helga:child", "Helga>Theo:works"}},
		{"from_group_id", map[string]any{"from_group_id": id("Mira")},
			[]string{"Mira>Helga:child", "Mira>Lena:parent", "Mira>Theo:parent"}},
		{"to_group_id", map[string]any{"to_group_id": id("Theo")}, []string{"Mira>Theo:parent", "Helga>Theo:works"}},
		{"relation_type_id, the key a row has", map[string]any{"relation_type_id": float64(f.works)}, []string{"Helga>Theo:works"}},
		{"one type", map[string]any{"relation_types": types(f.works)}, []string{"Helga>Theo:works"}},
		{"several types", map[string]any{"relation_types": types(f.works, f.childOf)},
			[]string{"Mira>Helga:child", "Lena>Mira:child", "Theo>Mira:child", "Helga>Theo:works"}},
		{"filters add up, and group_id keeps its two ends together",
			map[string]any{"group_id": id("Theo"), "from_group_id": id("Mira"), "relation_types": types(f.parentOf)},
			[]string{"Mira>Theo:parent"}},
		{"a type nobody has", map[string]any{"relation_types": types(f.works + 1000)}, []string{}},
		{"0 and an empty list are not given, as in the other lists",
			map[string]any{"group_id": float64(0), "relation_types": []any{}}, all},
		{"a page", map[string]any{"limit": float64(2), "offset": float64(3)}, all[3:5]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, f.edges(t, f.admin, tc.filter))
		})
	}

	t.Run("a row has the shape create_group_relation returns", func(t *testing.T) {
		rows, err := f.admin.ListGroupRelations(map[string]any{"limit": float64(1)})
		require.NoError(t, err)
		require.Len(t, rows, 1)
		assert.Equal(t, "Helga-Mira", rows[0]["name"])
		assert.ElementsMatch(t, []string{"id", "name", "description", "from_group_id", "to_group_id", "relation_type_id"}, keysOf(rows[0]))
	})

	t.Run("more types than one statement may bind", func(t *testing.T) {
		many := make([]any, 70000)
		for i := range many {
			many[i] = float64(f.works + uint(i))
		}
		assert.Equal(t, []string{"Helga>Theo:works"}, f.edges(t, f.admin, map[string]any{"relation_types": many}))
	})
}

func TestPluginDBAdapter_ListGroupRelationsFilters(t *testing.T) {
	assertRelationListFilters(t, createTestContext(t))
}

func TestPluginDBAdapter_ListGroupRelationsPageSize(t *testing.T) {
	ctx := createTestContext(t)
	f := newRelationListFixture(t, ctx)
	for i := 0; i < 60; i++ {
		name := fmt.Sprintf("Cousin %d", i)
		g, err := f.admin.CreateGroup(map[string]any{"name": name, "category_id": f.categoryOf(t, "Mira")})
		require.NoError(t, err)
		f.people[name] = uint(g["id"].(float64))
		f.relate(t, "Mira", name, f.parentOf)
	}
	for limit, want := range map[float64]int{0: 20, 50: 50, 500: 100} {
		rows, err := f.admin.ListGroupRelations(map[string]any{"limit": limit})
		require.NoError(t, err)
		assert.Len(t, rows, want, "limit %v", limit)
	}
}

func (f relationListFixture) categoryOf(t *testing.T, name string) any {
	t.Helper()
	g, err := f.admin.GetGroupData(f.people[name])
	require.NoError(t, err)
	return g["category_id"]
}

// A caller confined to one subtree must not learn from an edge that somebody
// outside of it exists: not from a page, not from a filter on that id, and not
// from either end of group_id.
func assertRelationListStaysInTheSubtree(t *testing.T, ctx *MahresourcesContext) {
	f := newRelationListFixture(t, ctx)
	for _, name := range []string{"Lena", "Theo"} {
		_, err := f.admin.PatchGroup(f.people[name], map[string]any{"owner_id": float64(f.people["Mira"])})
		require.NoError(t, err)
	}
	mira := f.people["Mira"]
	confined := func(t *testing.T, role models.Role) *pluginDBAdapter {
		user, err := ctx.CreateUser(&UserInput{
			Username: "confined-" + string(role), Password: "password1", Role: role, ScopeGroupId: &mira,
		})
		require.NoError(t, err)
		return &pluginDBAdapter{ctx: ctx.WithPrincipal(auth.FromUser(user))}
	}

	inside := []string{"Mira>Lena:parent", "Lena>Mira:child", "Mira>Theo:parent", "Theo>Mira:child"}
	for _, role := range []models.Role{models.RoleUser, models.RoleGuest} {
		t.Run(string(role), func(t *testing.T) {
			a := confined(t, role)
			assert.Equal(t, inside, f.edges(t, a, map[string]any{}))
			assert.Equal(t, inside, f.edges(t, a, map[string]any{"group_id": float64(mira)}))
			for _, key := range []string{"group_id", "from_group_id", "to_group_id"} {
				assert.Empty(t, f.edges(t, a, map[string]any{key: float64(f.people["Helga"])}), key)
			}
			assert.Empty(t, f.edges(t, a, map[string]any{"relation_types": []any{float64(f.works)}}))
		})
	}
}

// The subtree is bound twice, once for each end, beside the types: each of them
// fits into a statement, all together do not.
func assertRelationListCountsTypesWithTheSubtree(t *testing.T, ctx *MahresourcesContext) {
	f := newRelationListFixture(t, ctx)
	mira := f.people["Mira"]
	category := uint(f.categoryOf(t, "Mira").(float64))
	for _, name := range []string{"Lena", "Theo"} {
		_, err := f.admin.PatchGroup(f.people[name], map[string]any{"owner_id": float64(mira)})
		require.NoError(t, err)
	}
	many := make([]models.Group, 14000)
	for i := range many {
		many[i] = models.Group{Name: fmt.Sprintf("Relative %d", i), CategoryId: &category, OwnerId: &mira}
	}
	require.NoError(t, ctx.db.CreateInBatches(many, 500).Error)
	user, err := ctx.CreateUser(&UserInput{Username: "wide", Password: "password1", Role: models.RoleUser, ScopeGroupId: &mira})
	require.NoError(t, err)
	types := make([]any, 8000)
	for i := range types {
		types[i] = float64(f.works + uint(i) + 1)
	}
	types[len(types)-1] = float64(f.childOf)
	a := &pluginDBAdapter{ctx: ctx.WithPrincipal(auth.FromUser(user))}
	assert.Equal(t, []string{"Lena>Mira:child", "Theo>Mira:child"}, f.edges(t, a, map[string]any{"relation_types": types}))
}

func TestPluginDBAdapter_ListGroupRelationsCountsTypesWithTheSubtree(t *testing.T) {
	assertRelationListCountsTypesWithTheSubtree(t, createTestContextWithPlugins(t, t.TempDir()))
}

func TestPluginDBAdapter_ListGroupRelationsStaysInTheSubtree(t *testing.T) {
	assertRelationListStaysInTheSubtree(t, createTestContextWithPlugins(t, t.TempDir()))
}

// A guest without a scope group sees nothing at all.
func TestPluginDBAdapter_ListGroupRelationsWithoutScopeGroup(t *testing.T) {
	ctx := createTestContext(t)
	f := newRelationListFixture(t, ctx)
	guest := &pluginDBAdapter{ctx: ctx.WithPrincipal(&auth.Principal{UserID: 9, Role: models.RoleGuest})}
	assert.Empty(t, f.edges(t, guest, map[string]any{}))
}

// Through real Lua: a plugin that relates two groups in a transaction reads the
// relation there, by the keys a row has, and nobody finds it after a rollback.
func TestPluginTransaction_ListGroupRelationsSeesItsWrites(t *testing.T) {
	const src = `plugin = { name = "kin", version = "1.0", description = "relates and reads" }
local function run()
    local _, err = mah.db.transaction(function()
        local list = mah.db.list_group_relations({})
        local one = list[1]
        local made, e = mah.db.create_group_relation({ from_group_id = one.to_group_id, to_group_id = one.from_group_id,
            relation_type_id = one.relation_type_id, name = "back" })
        if not made then error(e) end
        local found = mah.db.list_group_relations({ from_group_id = made.from_group_id, to_group_id = made.to_group_id,
            relation_type_id = made.relation_type_id })
        error(#list .. " then " .. #found .. " " .. found[1].name)
    end)
    return tostring(err) .. ", after it " .. #mah.db.list_group_relations({})
end
function init()
    mah.inject("page_bottom", function(ctx) return run() end)
end
`
	ctx := newProductionSQLitePluginContext(t, map[string]string{"kin": src})
	admin := &pluginDBAdapter{ctx: ctx}
	category, err := admin.CreateCategory(map[string]any{"name": "Person"})
	require.NoError(t, err)
	ids := make([]any, 2)
	for i, name := range []string{"Mira", "Jonas"} {
		g, err := admin.CreateGroup(map[string]any{"name": name, "category_id": category["id"]})
		require.NoError(t, err)
		ids[i] = g["id"]
	}
	kind, err := admin.CreateRelationType(map[string]any{"name": "partner of", "from_category": category["id"], "to_category": category["id"]})
	require.NoError(t, err)
	_, err = admin.CreateGroupRelation(map[string]any{"from_group_id": ids[0], "to_group_id": ids[1], "relation_type_id": kind["id"]})
	require.NoError(t, err)

	got := runSlot(ctx, "page_bottom")
	assert.Contains(t, got, "1 then 1 back")
	assert.Contains(t, got, ", after it 1")
}
