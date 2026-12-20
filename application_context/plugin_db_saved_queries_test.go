//go:build json1 && fts5

package application_context

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mahresources/auth"
	"mahresources/models"
	"mahresources/plugin_system"
)

func TestPluginDBAdapter_SavedMRQLQueryCRUD(t *testing.T) {
	ctx := createTestContext(t)
	adapter := &pluginDBAdapter{ctx: ctx}

	created, err := adapter.CreateSavedMRQLQuery(map[string]any{
		"name": "All notes", "query": "type = note", "description": "every note",
	})
	require.NoError(t, err)
	id := uint(created["id"].(float64))
	assert.Equal(t, "All notes", created["name"])
	assert.Equal(t, "type = note", created["query"])
	assert.Equal(t, "every note", created["description"])
	assert.NotEmpty(t, created["created_at"])
	assert.NotEmpty(t, created["updated_at"])

	got, err := adapter.GetSavedMRQLQueryData(id)
	require.NoError(t, err)
	assert.Equal(t, created, got)

	missing, err := adapter.GetSavedMRQLQueryData(id + 100)
	require.NoError(t, err, "not found is (nil, nil), not an error")
	assert.Nil(t, missing)

	_, err = adapter.CreateSavedMRQLQuery(map[string]any{"name": "Groups", "query": "type = group"})
	require.NoError(t, err)

	list, err := adapter.ListSavedMRQLQueries(map[string]any{})
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, "All notes", list[0]["name"], "ordered by name")

	byName, err := adapter.ListSavedMRQLQueries(map[string]any{"name": "Groups"})
	require.NoError(t, err)
	require.Len(t, byName, 1)
	assert.Equal(t, "type = group", byName[0]["query"])

	none, err := adapter.ListSavedMRQLQueries(map[string]any{"name": "nope"})
	require.NoError(t, err)
	assert.Empty(t, none)

	page, err := adapter.ListSavedMRQLQueries(map[string]any{"limit": float64(1), "offset": float64(1)})
	require.NoError(t, err)
	require.Len(t, page, 1)
	assert.Equal(t, "Groups", page[0]["name"])

	// Update keeps what it is not given.
	updated, err := adapter.UpdateSavedMRQLQuery(id, map[string]any{"description": "changed"})
	require.NoError(t, err)
	assert.Equal(t, "All notes", updated["name"])
	assert.Equal(t, "type = note", updated["query"])
	assert.Equal(t, "changed", updated["description"])

	updated, err = adapter.UpdateSavedMRQLQuery(id, map[string]any{"name": "Notes", "query": "type = note AND name ~ \"a\""})
	require.NoError(t, err)
	assert.Equal(t, "Notes", updated["name"])
	assert.Equal(t, "changed", updated["description"])

	_, err = adapter.UpdateSavedMRQLQuery(id, map[string]any{"query": "this is not ((( mrql"})
	require.Error(t, err, "an invalid query is refused, as over REST")

	_, err = adapter.UpdateSavedMRQLQuery(id+100, map[string]any{"name": "x"})
	require.Error(t, err)

	require.NoError(t, adapter.DeleteSavedMRQLQuery(id))
	gone, err := adapter.GetSavedMRQLQueryData(id)
	require.NoError(t, err)
	assert.Nil(t, gone)
	require.Error(t, adapter.DeleteSavedMRQLQuery(id), "deleting a missing query fails")
}

func TestPluginDBAdapter_RelationTypeReaders(t *testing.T) {
	ctx := createTestContext(t)
	adapter := &pluginDBAdapter{ctx: ctx}

	from, err := adapter.CreateCategory(map[string]any{"name": "Person"})
	require.NoError(t, err)
	to, err := adapter.CreateCategory(map[string]any{"name": "Company"})
	require.NoError(t, err)

	created, err := adapter.CreateRelationType(map[string]any{
		"name": "works-at", "description": "employment",
		"from_category": from["id"], "to_category": to["id"], "reverse_name": "employs",
	})
	require.NoError(t, err)
	id := uint(created["id"].(float64))

	got, err := adapter.GetRelationTypeData(id)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, "works-at", got["name"])
	assert.Equal(t, "employment", got["description"])
	assert.Equal(t, from["id"], got["from_category_id"])
	assert.Equal(t, to["id"], got["to_category_id"])
	assert.Contains(t, got, "back_relation_id", "a type created with reverse_name has a back relation")

	missing, err := adapter.GetRelationTypeData(id + 100)
	require.NoError(t, err)
	assert.Nil(t, missing)

	all, err := adapter.ListRelationTypes(map[string]any{})
	require.NoError(t, err)
	assert.Len(t, all, 2, "the type and its reverse")

	filtered, err := adapter.ListRelationTypes(map[string]any{"name": "works"})
	require.NoError(t, err)
	require.Len(t, filtered, 1)
	assert.Equal(t, id, uint(filtered[0]["id"].(float64)))
	assert.Equal(t, got, filtered[0], "the list row has the getter's shape")
}

// The guard is the same one the REST routes apply: saved queries are
// capEditor, so a plain user and a guest are refused and an editor is not.
func TestPluginDBAdapter_SavedMRQLQueryWritesFollowTheRole(t *testing.T) {
	ctx := createTestContext(t)
	seed, err := (&pluginDBAdapter{ctx: ctx}).CreateSavedMRQLQuery(map[string]any{"name": "seed", "query": "type = note"})
	require.NoError(t, err)
	seedID := uint(seed["id"].(float64))

	for _, tc := range []struct {
		role    models.Role
		allowed bool
	}{
		{models.RoleGuest, false},
		{models.RoleUser, false},
		{models.RoleEditor, true},
		{models.RoleAdmin, true},
	} {
		t.Run(string(tc.role), func(t *testing.T) {
			adapter := &pluginDBAdapter{ctx: ctx.WithPrincipal(&auth.Principal{UserID: 1, Role: tc.role})}
			calls := map[string]func() error{
				"create": func() error {
					_, e := adapter.CreateSavedMRQLQuery(map[string]any{"name": "n-" + string(tc.role), "query": "type = note"})
					return e
				},
				"update": func() error {
					_, e := adapter.UpdateSavedMRQLQuery(seedID, map[string]any{"description": "d-" + string(tc.role)})
					return e
				},
			}
			for name, call := range calls {
				err := call()
				if tc.allowed {
					assert.False(t, errors.Is(err, ErrRoleCapability), "%s must be allowed: %v", name, err)
				} else {
					assert.ErrorIs(t, err, ErrRoleCapability, name)
				}
			}
			// Reads are open to every role.
			list, err := adapter.ListSavedMRQLQueries(map[string]any{})
			require.NoError(t, err)
			assert.NotEmpty(t, list)
			if tc.allowed {
				assert.False(t, errors.Is(adapter.DeleteSavedMRQLQuery(seedID+1000), ErrRoleCapability))
			} else {
				assert.ErrorIs(t, adapter.DeleteSavedMRQLQuery(seedID), ErrRoleCapability)
			}
		})
	}

	still, err := (&pluginDBAdapter{ctx: ctx}).GetSavedMRQLQueryData(seedID)
	require.NoError(t, err)
	require.NotNil(t, still, "a refused delete left the row")
}

func TestPluginMRQLAdapterItemsCarryTaxonomyIds(t *testing.T) {
	ctx := createTestContext(t)
	adapter := &pluginMRQLAdapter{ctx: ctx}
	dbAdapter := &pluginDBAdapter{ctx: ctx}

	cat, err := dbAdapter.CreateCategory(map[string]any{"name": "Household"})
	require.NoError(t, err)
	nt, err := dbAdapter.CreateNoteType(map[string]any{"name": "Chore"})
	require.NoError(t, err)
	rc, err := dbAdapter.CreateResourceCategory(map[string]any{"name": "Receipt"})
	require.NoError(t, err)
	catID, ntID, rcID := uint(cat["id"].(float64)), uint(nt["id"].(float64)), uint(rc["id"].(float64))

	categorized := &models.Group{Name: "with-cat", CategoryId: &catID}
	bare := &models.Group{Name: "no-cat"}
	typed := &models.Note{Name: "with-type", NoteTypeId: &ntID}
	untyped := &models.Note{Name: "no-type"}
	res := &models.Resource{Name: "r", Hash: "h1", ResourceCategoryId: rcID, Category: "legacy"}
	for _, row := range []any{categorized, bare, typed, untyped, res} {
		require.NoError(t, ctx.db.Create(row).Error)
	}

	run := func(q string) map[string]map[string]any {
		t.Helper()
		result, err := adapter.ExecuteMRQL(context.Background(), q, plugin_system.MRQLExecOptions{Limit: 50})
		require.NoError(t, err)
		byName := map[string]map[string]any{}
		for _, item := range result.Items {
			byName[item["name"].(string)] = item
		}
		return byName
	}

	groups := run("type = group")
	assert.Equal(t, float64(catID), groups["with-cat"]["categoryId"])
	assert.NotContains(t, groups["no-cat"], "categoryId", "absent like ownerId, not 0")

	notes := run("type = note")
	assert.Equal(t, float64(ntID), notes["with-type"]["noteTypeId"])
	assert.NotContains(t, notes["no-type"], "noteTypeId")

	resources := run("type = resource")
	assert.Equal(t, float64(rcID), resources["r"]["resourceCategoryId"])
	assert.Equal(t, "legacy", resources["r"]["category"], "the legacy string key is unchanged")
}

// Paging over the relation types needs a stable order. The rows are inserted
// out of name order, so a listing in insertion order would fail this.
func TestPluginDBAdapter_ListRelationTypesIsOrderedByNameThenId(t *testing.T) {
	ctx := createTestContext(t)
	adapter := &pluginDBAdapter{ctx: ctx}

	from, err := adapter.CreateCategory(map[string]any{"name": "Person"})
	require.NoError(t, err)
	to, err := adapter.CreateCategory(map[string]any{"name": "Company"})
	require.NoError(t, err)

	for _, name := range []string{"zeta", "alpha", "mid"} {
		_, err := adapter.CreateRelationType(map[string]any{
			"name": name, "from_category": from["id"], "to_category": to["id"],
		})
		require.NoError(t, err)
	}

	all, err := adapter.ListRelationTypes(map[string]any{})
	require.NoError(t, err)
	require.Len(t, all, 3)
	assert.Equal(t, []any{"alpha", "mid", "zeta"}, []any{all[0]["name"], all[1]["name"], all[2]["name"]})

	page, err := adapter.ListRelationTypes(map[string]any{"limit": float64(1), "offset": float64(1)})
	require.NoError(t, err)
	require.Len(t, page, 1)
	assert.Equal(t, "mid", page[0]["name"])
}

func TestPluginDBAdapter_ListSavedMRQLQueriesNameFilter(t *testing.T) {
	ctx := createTestContext(t)
	adapter := &pluginDBAdapter{ctx: ctx}

	_, err := adapter.CreateSavedMRQLQuery(map[string]any{"name": "Groups", "query": "type = group"})
	require.NoError(t, err)
	_, err = adapter.CreateSavedMRQLQuery(map[string]any{"name": "Notes", "query": "type = note"})
	require.NoError(t, err)

	trimmed, err := adapter.ListSavedMRQLQueries(map[string]any{"name": "  Groups \t"})
	require.NoError(t, err)
	require.Len(t, trimmed, 1, "the name is trimmed as create and update trim it")
	assert.Equal(t, "Groups", trimmed[0]["name"])

	for _, bad := range []any{float64(5), true, map[string]any{}, []any{"Groups"}} {
		got, err := adapter.ListSavedMRQLQueries(map[string]any{"name": bad})
		require.Error(t, err, "a non-string name must not silently mean all (%T)", bad)
		assert.Nil(t, got)
	}
}

// The patch semantics are deliberate and shared with the sibling patch
// functions (patchString): a value of the wrong type is ignored and the stored
// value kept.
func TestPluginDBAdapter_UpdateSavedMRQLQueryIgnoresWrongTypedFields(t *testing.T) {
	ctx := createTestContext(t)
	adapter := &pluginDBAdapter{ctx: ctx}

	created, err := adapter.CreateSavedMRQLQuery(map[string]any{
		"name": "Notes", "query": "type = note", "description": "d",
	})
	require.NoError(t, err)
	id := uint(created["id"].(float64))

	updated, err := adapter.UpdateSavedMRQLQuery(id, map[string]any{
		"name": float64(1), "query": true, "description": map[string]any{},
	})
	require.NoError(t, err)
	assert.Equal(t, "Notes", updated["name"])
	assert.Equal(t, "type = note", updated["query"])
	assert.Equal(t, "d", updated["description"])
}

func savedQueryTxPlugin(fail bool) string {
	failLine := ""
	if fail {
		failLine = `error("changed my mind")`
	}
	return `plugin = { name = "sqtx", version = "1.0", description = "saves a query in a transaction" }
function init()
    mah.inject("page_bottom", function(ctx)
        local ok, err = mah.db.transaction(function()
            local q, qerr = mah.db.create_saved_mrql_query({ name = "tx-query", query = "type = note" })
            if not q then error(qerr) end
            ` + failLine + `
        end)
        if ok then return "committed" end
        return "rolled back: " .. tostring(err)
    end)
end
`
}

func TestPluginTransaction_SavedMRQLQueryCreateRollsBackOrCommits(t *testing.T) {
	t.Run("rolls back when the transaction errors", func(t *testing.T) {
		ctx := newTwoPluginContext(t, map[string]string{"sqtx": savedQueryTxPlugin(true)})
		got := runSlot(ctx, "page_bottom")
		require.Contains(t, got, "rolled back")
		require.Contains(t, got, "changed my mind")
		assert.EqualValues(t, 0, countRows(t, ctx, &models.SavedMRQLQuery{}, "name = ?", "tx-query"))
	})
	t.Run("commits otherwise", func(t *testing.T) {
		ctx := newTwoPluginContext(t, map[string]string{"sqtx": savedQueryTxPlugin(false)})
		require.Contains(t, runSlot(ctx, "page_bottom"), "committed")
		assert.EqualValues(t, 1, countRows(t, ctx, &models.SavedMRQLQuery{}, "name = ?", "tx-query"))
	})
}
