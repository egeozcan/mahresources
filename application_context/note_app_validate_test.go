package application_context

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeAppEnv is an AppGrantEnv over in-memory maps.
type fakeAppEnv struct {
	groups      map[uint]bool // exists
	unwritable  map[uint]bool
	invisible   map[uint]bool
	noteTypes   map[uint]bool
	tags        map[uint]bool
	confined    bool
	parent      map[uint]uint // group -> owner, for the subtree check
	privateElse []AppPrivateField
	lastElse    struct {
		noteID, blockID, scope uint
		everything             bool
	}
}

func newFakeAppEnv() *fakeAppEnv {
	return &fakeAppEnv{
		groups:     map[uint]bool{1: true, 2: true, 3: true, 42: true},
		unwritable: map[uint]bool{},
		invisible:  map[uint]bool{},
		noteTypes:  map[uint]bool{7: true},
		tags:       map[uint]bool{3: true, 9: true},
		parent:     map[uint]uint{},
	}
}

func (f *fakeAppEnv) GroupExists(id uint) (bool, error)    { return f.groups[id], nil }
func (f *fakeAppEnv) CanWriteGroup(id uint) (bool, error)  { return !f.unwritable[id], nil }
func (f *fakeAppEnv) CanSeeGroup(id uint) (bool, error)    { return !f.invisible[id], nil }
func (f *fakeAppEnv) NoteTypeExists(id uint) (bool, error) { return f.noteTypes[id], nil }
func (f *fakeAppEnv) Unconfined() bool                     { return !f.confined }
func (f *fakeAppEnv) MissingTags(ids []uint) ([]uint, error) {
	var missing []uint
	for _, id := range ids {
		if !f.tags[id] {
			missing = append(missing, id)
		}
	}
	return missing, nil
}
func (f *fakeAppEnv) GroupInSubtree(group, root uint) (bool, error) {
	for g, hops := group, 0; hops < 50; hops++ {
		if g == root {
			return true, nil
		}
		p, ok := f.parent[g]
		if !ok {
			return false, nil
		}
		g = p
	}
	return false, nil
}
func (f *fakeAppEnv) PrivateFieldsElsewhere(noteID, blockID, scopeGroupID uint, everything bool) ([]AppPrivateField, error) {
	f.lastElse.noteID, f.lastElse.blockID, f.lastElse.scope, f.lastElse.everything = noteID, blockID, scopeGroupID, everything
	return f.privateElse, nil
}

const rsvpCollection = `{
  "name": "rsvps", "kind": "collection", "label": "Party RSVPs",
  "config": {
    "groupId": 42, "noteTypeId": 7, "tags": [9, 3],
    "titleField": "name",
    "permissions": ["list", "create"],
    "fields": [
      {"name": "name",  "type": "string", "required": true, "maxLength": 80},
      {"name": "email", "type": "string", "format": "email", "maxLength": 200, "private": true},
      {"name": "going", "type": "enum", "options": ["yes", "no", "maybe"], "searchable": true},
      {"name": "guests","type": "number", "min": 0, "max": 10, "integer": true},
      {"name": "notes", "type": "text", "maxLength": 2000},
      {"name": "done",  "type": "boolean"}
    ],
    "maxEntries": 500
  }
}`

const openTasksQuery = `{
  "name": "open_tasks", "kind": "query", "label": "Open tasks",
  "config": {
    "mrql": "type = note AND tags = \"todo\" AND name ~ $q ORDER BY created DESC",
    "params": [{"name": "q", "type": "string", "maxLength": 50, "default": ""}],
    "fields": ["id", "name", "created", "tags", "meta.priority"],
    "scopeGroupId": 42,
    "limit": 50
  }
}`

func grantsJSON(grants ...string) json.RawMessage {
	return json.RawMessage("[" + strings.Join(grants, ",") + "]")
}

func validateGrants(t *testing.T, env *fakeAppEnv, raw json.RawMessage) ([]AppGrant, AppGrantErrors) {
	t.Helper()
	return ValidateAppGrants(env, AppGrantValidation{NoteID: 5, BlockID: 11}, raw)
}

func requireValid(t *testing.T, env *fakeAppEnv, raw json.RawMessage) []AppGrant {
	t.Helper()
	grants, errs := validateGrants(t, env, raw)
	require.Empty(t, errs, "%v", errs)
	return grants
}

func requireError(t *testing.T, errs AppGrantErrors, path, contains string) AppGrantError {
	t.Helper()
	for _, e := range errs {
		if e.Path == path && strings.Contains(e.Message, contains) {
			return e
		}
	}
	t.Fatalf("no error at %q containing %q; got %v", path, contains, errs)
	return AppGrantError{}
}

// mutate returns the RSVP grant with edit applied to its decoded form.
func mutateGrant(t *testing.T, base string, edit func(g map[string]any)) string {
	t.Helper()
	var g map[string]any
	require.NoError(t, json.Unmarshal([]byte(base), &g))
	edit(g)
	out, err := json.Marshal(g)
	require.NoError(t, err)
	return string(out)
}

func cfg(g map[string]any) map[string]any { return g["config"].(map[string]any) }

func fieldAt(g map[string]any, i int) map[string]any {
	return cfg(g)["fields"].([]any)[i].(map[string]any)
}

func TestValidateAppGrants_CollectionExampleNormalizes(t *testing.T) {
	grants := requireValid(t, newFakeAppEnv(), grantsJSON(rsvpCollection))
	require.Len(t, grants, 1)
	g := grants[0]
	assert.Equal(t, "rsvps", g.Name)
	assert.Equal(t, AppKindCollection, g.Kind)
	assert.Equal(t, "Party RSVPs", g.Label)
	c := g.Collection
	require.NotNil(t, c)
	assert.EqualValues(t, 42, c.GroupID)
	assert.EqualValues(t, 7, c.NoteTypeID)
	assert.Equal(t, []uint{3, 9}, c.Tags, "tags are a sorted set")
	assert.Equal(t, []string{"list", "create"}, c.Permissions)
	assert.Equal(t, AppScopeOwn, c.ListScope, "listScope defaults to own")
	assert.Equal(t, AppScopeOwn, c.EditScope, "editScope defaults to own")
	assert.Equal(t, 500, c.MaxEntries)
	require.Len(t, c.Fields, 6)
	assert.Equal(t, 80, *c.Fields[0].MaxLength)
	assert.True(t, c.Fields[1].Private)
	assert.Equal(t, "email", c.Fields[1].Format)
	assert.True(t, c.Fields[2].Searchable)
	assert.Equal(t, []string{"yes", "no", "maybe"}, c.Fields[2].Options)
	assert.True(t, c.Fields[3].Integer)
	assert.Equal(t, 0.0, *c.Fields[3].Min)
	assert.Equal(t, 10.0, *c.Fields[3].Max)
	assert.Equal(t, 2000, *c.Fields[4].MaxLength)
	assert.Nil(t, c.Fields[5].MaxLength)

	// The stored form is the effective form and round-trips.
	stored, err := g.ConfigJSON()
	require.NoError(t, err)
	back, err := AppGrantFromStored(g.Name, g.Kind, g.Label, stored)
	require.NoError(t, err)
	assert.Equal(t, g.Collection, back.Collection)
}

func TestValidateAppGrants_DefaultsMakeEqualConfigsEqual(t *testing.T) {
	explicit := mutateGrant(t, rsvpCollection, func(g map[string]any) {
		cfg(g)["listScope"] = "own"
		cfg(g)["editScope"] = "own"
		fieldAt(g, 4)["maxLength"] = 2000
	})
	a := requireValid(t, newFakeAppEnv(), grantsJSON(rsvpCollection))[0]
	b := requireValid(t, newFakeAppEnv(), grantsJSON(explicit))[0]
	aj, _ := a.ConfigJSON()
	bj, _ := b.ConfigJSON()
	assert.JSONEq(t, string(aj), string(bj))
}

func TestValidateAppGrants_StringMaxLengthDefaults(t *testing.T) {
	g := mutateGrant(t, rsvpCollection, func(g map[string]any) { delete(fieldAt(g, 0), "maxLength") })
	c := requireValid(t, newFakeAppEnv(), grantsJSON(g))[0].Collection
	assert.Equal(t, 200, *c.Fields[0].MaxLength, "an absent string maxLength is 200")
}

func TestValidateAppGrants_GrantObjectRules(t *testing.T) {
	cases := []struct {
		name string
		edit func(g map[string]any)
		path string
		msg  string
	}{
		{"name uppercase", func(g map[string]any) { g["name"] = "Rsvps" }, "grants[0].name", "must match"},
		{"name starts with digit", func(g map[string]any) { g["name"] = "1rsvps" }, "grants[0].name", "must match"},
		{"name too long", func(g map[string]any) { g["name"] = "a" + strings.Repeat("b", 40) }, "grants[0].name", "must match"},
		{"name missing", func(g map[string]any) { delete(g, "name") }, "grants[0].name", "required"},
		{"kind unknown", func(g map[string]any) { g["kind"] = "table" }, "grants[0].kind", "collection or query"},
		{"label blank", func(g map[string]any) { g["label"] = "  " }, "grants[0].label", "blank"},
		{"label too long", func(g map[string]any) { g["label"] = strings.Repeat("x", 201) }, "grants[0].label", "200"},
		{"label newline", func(g map[string]any) { g["label"] = "a\nb" }, "grants[0].label", "control"},
		{"state key", func(g map[string]any) { g["state"] = "enabled" }, "grants[0].state", "unknown key"},
		{"enabled key", func(g map[string]any) { g["enabled"] = true }, "grants[0].enabled", "unknown key"},
		{"version key", func(g map[string]any) { g["version"] = 4 }, "grants[0].version", "unknown key"},
		{"approvedBy key", func(g map[string]any) { g["approvedByUserId"] = 1 }, "grants[0].approvedByUserId", "unknown key"},
		{"folded top key", func(g map[string]any) { g["Config"] = g["config"]; delete(g, "config") }, "grants[0].Config", "unknown key"},
		{"config missing", func(g map[string]any) { delete(g, "config") }, "grants[0].config", "required"},
		{"config not an object", func(g map[string]any) { g["config"] = []any{} }, "grants[0].config", "object"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, errs := validateGrants(t, newFakeAppEnv(), grantsJSON(mutateGrant(t, rsvpCollection, tc.edit)))
			requireError(t, errs, tc.path, tc.msg)
		})
	}
}

func TestValidateAppGrants_SetRules(t *testing.T) {
	env := newFakeAppEnv()
	_, errs := validateGrants(t, env, grantsJSON(rsvpCollection, rsvpCollection))
	requireError(t, errs, "grants[1].name", "used twice")

	many := make([]string, 0, 21)
	for i := 0; i < 21; i++ {
		many = append(many, mutateGrant(t, rsvpCollection, func(g map[string]any) { g["name"] = fmt.Sprintf("g%d", i) }))
	}
	_, errs = validateGrants(t, env, grantsJSON(many...))
	requireError(t, errs, "grants", "at most 20")
	_, errs = validateGrants(t, env, grantsJSON(many[:20]...))
	assert.Empty(t, errs)

	_, errs = validateGrants(t, env, json.RawMessage(`{"not":"an array"}`))
	requireError(t, errs, "grants", "array")
	grants, errs := validateGrants(t, env, json.RawMessage(`[]`))
	assert.Empty(t, errs, "an empty set removes every grant")
	assert.Empty(t, grants)

	_, errs = validateGrants(t, env, json.RawMessage(`[`+rsvpCollection[:len(rsvpCollection)-1]+`, "name": "again"}]`))
	requireError(t, errs, "grants[0].name", "duplicate key")
}

func TestValidateAppGrants_CollectionConfigRules(t *testing.T) {
	cases := []struct {
		name string
		edit func(g map[string]any)
		path string
		msg  string
	}{
		{"unknown config key", func(g map[string]any) { cfg(g)["extra"] = 1 }, "grants[0].config.extra", "unknown key"},
		{"folded PERMISSIONS", func(g map[string]any) { cfg(g)["PERMISSIONS"] = cfg(g)["permissions"]; delete(cfg(g), "permissions") }, "grants[0].config.PERMISSIONS", "unknown key"},
		{"folded Fields", func(g map[string]any) { cfg(g)["Fields"] = cfg(g)["fields"]; delete(cfg(g), "fields") }, "grants[0].config.Fields", "unknown key"},
		{"long s scope", func(g map[string]any) { cfg(g)["\u017fcope"] = "own" }, "grants[0].config.\u017fcope", "unknown key"},
		{"groupId missing", func(g map[string]any) { delete(cfg(g), "groupId") }, "grants[0].config.groupId", "required"},
		{"groupId zero", func(g map[string]any) { cfg(g)["groupId"] = 0 }, "grants[0].config.groupId", "group"},
		{"groupId unknown group", func(g map[string]any) { cfg(g)["groupId"] = 999 }, "grants[0].config.groupId", "does not exist"},
		{"groupId new not allowed", func(g map[string]any) { cfg(g)["groupId"] = "new" }, "grants[0].config.groupId", "new"},
		{"groupId a string", func(g map[string]any) { cfg(g)["groupId"] = "42" }, "grants[0].config.groupId", "group"},
		{"noteTypeId unknown", func(g map[string]any) { cfg(g)["noteTypeId"] = 99 }, "grants[0].config.noteTypeId", "does not exist"},
		{"tag unknown", func(g map[string]any) { cfg(g)["tags"] = []any{3, 77} }, "grants[0].config.tags", "77"},
		{"titleField missing", func(g map[string]any) { delete(cfg(g), "titleField") }, "grants[0].config.titleField", "required"},
		{"titleField undeclared", func(g map[string]any) { cfg(g)["titleField"] = "nope" }, "grants[0].config.titleField", "declared"},
		{"titleField private", func(g map[string]any) { cfg(g)["titleField"] = "email" }, "grants[0].config.titleField", "private"},
		{"titleField not required", func(g map[string]any) { cfg(g)["titleField"] = "notes" }, "grants[0].config.titleField", "required"},
		{"titleField wrong type", func(g map[string]any) { cfg(g)["titleField"] = "guests" }, "grants[0].config.titleField", "string"},
		{"permissions empty", func(g map[string]any) { cfg(g)["permissions"] = []any{} }, "grants[0].config.permissions", "at least one"},
		{"permissions missing", func(g map[string]any) { delete(cfg(g), "permissions") }, "grants[0].config.permissions", "required"},
		{"permissions unknown", func(g map[string]any) { cfg(g)["permissions"] = []any{"list", "admin"} }, "grants[0].config.permissions[1]", "list, create, update or delete"},
		{"listScope invalid", func(g map[string]any) { cfg(g)["listScope"] = "everyone" }, "grants[0].config.listScope", "own or all"},
		{"editScope invalid", func(g map[string]any) { cfg(g)["editScope"] = "none" }, "grants[0].config.editScope", "own or all"},
		{"maxEntries missing", func(g map[string]any) { delete(cfg(g), "maxEntries") }, "grants[0].config.maxEntries", "required"},
		{"maxEntries zero", func(g map[string]any) { cfg(g)["maxEntries"] = 0 }, "grants[0].config.maxEntries", "1 to 10000"},
		{"maxEntries too big", func(g map[string]any) { cfg(g)["maxEntries"] = 10001 }, "grants[0].config.maxEntries", "1 to 10000"},
		{"maxEntries fractional", func(g map[string]any) { cfg(g)["maxEntries"] = 5.5 }, "grants[0].config.maxEntries", "integer"},
		{"no fields", func(g map[string]any) { cfg(g)["fields"] = []any{} }, "grants[0].config.fields", "at least one"},
		{"too many fields", func(g map[string]any) {
			var fs []any
			for i := 0; i < 31; i++ {
				fs = append(fs, map[string]any{"name": fmt.Sprintf("f%d", i), "type": "boolean"})
			}
			cfg(g)["fields"] = fs
		}, "grants[0].config.fields", "at most 30"},
		{"field name invalid", func(g map[string]any) { fieldAt(g, 5)["name"] = "9done" }, "grants[0].config.fields[5].name", "must match"},
		{"field name duplicate", func(g map[string]any) { fieldAt(g, 5)["name"] = "going" }, "grants[0].config.fields[5].name", "twice"},
		{"field type unknown", func(g map[string]any) { fieldAt(g, 5)["type"] = "blob" }, "grants[0].config.fields[5].type", "string, text"},
		{"field unknown key", func(g map[string]any) { fieldAt(g, 5)["Private"] = true }, "grants[0].config.fields[5].Private", "unknown key"},
		{"string maxLength too big", func(g map[string]any) { fieldAt(g, 0)["maxLength"] = 501 }, "grants[0].config.fields[0].maxLength", "500"},
		{"text maxLength too big", func(g map[string]any) { fieldAt(g, 4)["maxLength"] = 5001 }, "grants[0].config.fields[4].maxLength", "5000"},
		{"maxLength zero", func(g map[string]any) { fieldAt(g, 0)["maxLength"] = 0 }, "grants[0].config.fields[0].maxLength", "at least 1"},
		{"maxLength on number", func(g map[string]any) { fieldAt(g, 3)["maxLength"] = 5 }, "grants[0].config.fields[3].maxLength", "string and text"},
		{"min on string", func(g map[string]any) { fieldAt(g, 0)["min"] = 1 }, "grants[0].config.fields[0].min", "number"},
		{"integer on string", func(g map[string]any) { fieldAt(g, 0)["integer"] = true }, "grants[0].config.fields[0].integer", "number"},
		{"min above max", func(g map[string]any) { fieldAt(g, 3)["min"] = 11 }, "grants[0].config.fields[3].min", "above max"},
		{"enum no options", func(g map[string]any) { fieldAt(g, 2)["options"] = []any{} }, "grants[0].config.fields[2].options", "1 to 50"},
		{"enum missing options", func(g map[string]any) { delete(fieldAt(g, 2), "options") }, "grants[0].config.fields[2].options", "1 to 50"},
		{"enum too many options", func(g map[string]any) {
			var o []any
			for i := 0; i < 51; i++ {
				o = append(o, fmt.Sprintf("o%d", i))
			}
			fieldAt(g, 2)["options"] = o
		}, "grants[0].config.fields[2].options", "1 to 50"},
		{"enum option too long", func(g map[string]any) { fieldAt(g, 2)["options"] = []any{strings.Repeat("x", 101)} }, "grants[0].config.fields[2].options[0]", "100"},
		{"enum option duplicate", func(g map[string]any) { fieldAt(g, 2)["options"] = []any{"a", "a"} }, "grants[0].config.fields[2].options[1]", "twice"},
		{"enum option empty", func(g map[string]any) { fieldAt(g, 2)["options"] = []any{""} }, "grants[0].config.fields[2].options[0]", "empty"},
		{"options on string", func(g map[string]any) { fieldAt(g, 0)["options"] = []any{"a"} }, "grants[0].config.fields[0].options", "enum"},
		{"format other than email", func(g map[string]any) { fieldAt(g, 1)["format"] = "url" }, "grants[0].config.fields[1].format", "email"},
		{"format on text", func(g map[string]any) { fieldAt(g, 4)["format"] = "email" }, "grants[0].config.fields[4].format", "string"},
		{"searchable on private", func(g map[string]any) { fieldAt(g, 1)["searchable"] = true }, "grants[0].config.fields[1].searchable", "private"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, errs := validateGrants(t, newFakeAppEnv(), grantsJSON(mutateGrant(t, rsvpCollection, tc.edit)))
			requireError(t, errs, tc.path, tc.msg)
		})
	}
}

func TestValidateAppGrants_NewGroupOnlyWhenAllowed(t *testing.T) {
	g := mutateGrant(t, rsvpCollection, func(g map[string]any) { cfg(g)["groupId"] = "new" })
	grants, errs := ValidateAppGrants(newFakeAppEnv(), AppGrantValidation{NoteID: 5, BlockID: 11, AllowNewGroup: true}, grantsJSON(g))
	require.Empty(t, errs)
	assert.True(t, grants[0].NewGroup)
	assert.EqualValues(t, 0, grants[0].Collection.GroupID, "the caller creates the group and fills the id in")
}

func TestValidateAppGrants_SaverMustBeAbleToWriteTheGroup(t *testing.T) {
	env := newFakeAppEnv()
	env.unwritable[42] = true
	_, errs := validateGrants(t, env, grantsJSON(rsvpCollection))
	e := requireError(t, errs, "grants[0].config.groupId", "42")
	assert.Equal(t, "forbidden", e.Code)
}

func TestValidateAppGrants_TitleFieldMayBeAStringOnlyWhenRequiredAndPublic(t *testing.T) {
	g := mutateGrant(t, rsvpCollection, func(g map[string]any) {
		fieldAt(g, 5)["type"] = "string"
		fieldAt(g, 5)["required"] = true
		cfg(g)["titleField"] = "done"
	})
	requireValid(t, newFakeAppEnv(), grantsJSON(g))
}

func TestValidateAppGrants_PermissionsAreASet(t *testing.T) {
	g := mutateGrant(t, rsvpCollection, func(g map[string]any) {
		cfg(g)["permissions"] = []any{"delete", "list", "list", "create"}
	})
	c := requireValid(t, newFakeAppEnv(), grantsJSON(g))[0].Collection
	assert.Equal(t, []string{"list", "create", "delete"}, c.Permissions, "deduplicated, canonical order")
}

func TestValidateAppGrants_QueryExampleNormalizes(t *testing.T) {
	grants := requireValid(t, newFakeAppEnv(), grantsJSON(openTasksQuery))
	q := grants[0].Query
	require.NotNil(t, q)
	assert.Equal(t, "type = note AND tags = \"todo\" AND name ~ $q ORDER BY created DESC", q.MRQL)
	assert.EqualValues(t, 42, q.ScopeGroupID)
	assert.Equal(t, 50, q.Limit)
	assert.False(t, q.Total)
	require.Len(t, q.Params, 1)
	assert.Equal(t, 50, *q.Params[0].MaxLength)
	assert.Equal(t, "", q.Params[0].Default)
	assert.Equal(t, []string{"id", "name", "created", "tags", "meta.priority"}, q.Fields)

	stored, err := grants[0].ConfigJSON()
	require.NoError(t, err)
	back, err := AppGrantFromStored("open_tasks", AppKindQuery, "Open tasks", stored)
	require.NoError(t, err)
	assert.Equal(t, grants[0].Query, back.Query)
}

func queryWith(t *testing.T, edit func(c map[string]any)) string {
	t.Helper()
	return mutateGrant(t, openTasksQuery, func(g map[string]any) { edit(cfg(g)) })
}

func TestValidateAppGrants_QueryRules(t *testing.T) {
	cases := []struct {
		name string
		edit func(c map[string]any)
		path string
		msg  string
	}{
		{"mrql missing", func(c map[string]any) { delete(c, "mrql") }, "grants[0].config.mrql", "required"},
		{"mrql over 4 KiB", func(c map[string]any) {
			c["mrql"] = "type = note AND name ~ \"" + strings.Repeat("x", AppMaxQueryMRQLBytes) + "\""
			c["params"] = []any{}
		}, "grants[0].config.mrql", "at most"},
		{"mrql blank", func(c map[string]any) { c["mrql"] = "  " }, "grants[0].config.mrql", "required"},
		{"mrql does not parse", func(c map[string]any) { c["mrql"] = "type = note AND (" }, "grants[0].config.mrql", "parse"},
		{"mrql fails validation", func(c map[string]any) { c["mrql"] = "type = note AND nosuchfield = 1"; c["params"] = []any{} }, "grants[0].config.mrql", "nosuchfield"},
		{"SCOPE id", func(c map[string]any) { c["mrql"] = "type = note SCOPE 1" }, "grants[0].config.mrql", "use scopeGroupId instead"},
		{"SCOPE name", func(c map[string]any) { c["mrql"] = "type = note SCOPE \"Root\"" }, "grants[0].config.mrql", "use scopeGroupId instead"},
		{"scope condition", func(c map[string]any) {
			c["mrql"] = "type = note AND (name ~ $q OR NOT scope != \"Root\")"
		}, "grants[0].config.mrql", "a scope condition is not allowed"},
		{"cross entity", func(c map[string]any) { c["mrql"] = "name ~ \"x\""; c["params"] = []any{} }, "grants[0].config.mrql", "type"},
		{"type under OR", func(c map[string]any) {
			c["mrql"] = "type = note OR type = group"
			c["params"] = []any{}
		}, "grants[0].config.mrql", "type"},
		{"GROUP BY", func(c map[string]any) { c["mrql"] = "type = note GROUP BY created"; c["params"] = []any{} }, "grants[0].config.mrql", "GROUP BY"},
		// A summary (aggregates with no GROUP BY key) is refused like any aggregated query.
		{"summary", func(c map[string]any) { c["mrql"] = "type = note COUNT()"; c["params"] = []any{} }, "grants[0].config.mrql", "aggregates"},
		{"SIMILAR TO", func(c map[string]any) {
			c["mrql"] = "type = resource AND SIMILAR TO resource(5)"
			c["params"] = []any{}
		}, "grants[0].config.mrql", "SIMILAR TO"},
		{"own contents", func(c map[string]any) {
			c["mrql"] = "type = group AND NOT (tags = \"x\" OR ownResources ~ \"a*\")"
			c["params"] = []any{}
		}, "grants[0].config.mrql", "ownResources is not allowed"},
		{"own contents in a list", func(c map[string]any) { c["mrql"] = "type = group AND ownNotes IN (\"a\")"; c["params"] = []any{} }, "grants[0].config.mrql", "ownNotes is not allowed"},
		{"own contents presence", func(c map[string]any) { c["mrql"] = "type = group AND ownNotes IS EMPTY"; c["params"] = []any{} }, "grants[0].config.mrql", "ownNotes is not allowed"},
		{"own contents count with param", func(c map[string]any) {
			c["mrql"] = "type = group AND ownResources.count > $n"
			c["params"] = []any{map[string]any{"name": "n", "type": "number"}}
		}, "grants[0].config.mrql", "ownResources.count is not allowed"},
		{"own contents order", func(c map[string]any) {
			c["mrql"] = "type = group ORDER BY ownResources.count DESC"
			c["params"] = []any{}
		}, "grants[0].config.mrql", "ownResources.count is not allowed"},
		{"linked field", func(c map[string]any) {
			c["mrql"] = "type = resource AND (name = \"x\" OR NOT notes.name ~ \"a*\")"
			c["params"] = []any{}
		}, "grants[0].config.mrql", "notes.name is not allowed"},
		{"linked metadata with param", func(c map[string]any) {
			c["mrql"] = "type = note AND resources.meta.secret = $q"
		}, "grants[0].config.mrql", "resources.meta.secret is not allowed"},
		{"linked field in a list", func(c map[string]any) {
			c["mrql"] = "type = note AND groups.category IN (\"a\")"
			c["params"] = []any{}
		}, "grants[0].config.mrql", "groups.category is not allowed"},
		{"linked field IS NULL", func(c map[string]any) {
			c["mrql"] = "type = group AND ownNotes.noteType IS NOT NULL"
			c["params"] = []any{}
		}, "grants[0].config.mrql", "ownNotes.noteType is not allowed"},
		{"linked field through group", func(c map[string]any) { c["mrql"] = "type = note AND group.tags = \"a\""; c["params"] = []any{} }, "grants[0].config.mrql", "group.tags is not allowed"},
		{"TEXT with param", func(c map[string]any) { c["mrql"] = "type = note AND TEXT ~ $q" }, "grants[0].config.mrql", "TEXT ~"},
		{"regex with param", func(c map[string]any) { c["mrql"] = "type = note AND name ~* $q" }, "grants[0].config.mrql", "regular expression"},
		{"negated regex with param", func(c map[string]any) { c["mrql"] = "type = note AND name !~* $q" }, "grants[0].config.mrql", "regular expression"},
		{"RANDOM order", func(c map[string]any) { c["mrql"] = "type = note ORDER BY RANDOM()"; c["params"] = []any{} }, "grants[0].config.mrql", "RANDOM()"},
		{"LIMIT in query", func(c map[string]any) { c["mrql"] = "type = note LIMIT 10"; c["params"] = []any{} }, "grants[0].config.mrql", "LIMIT"},
		{"OFFSET in query", func(c map[string]any) { c["mrql"] = "type = note LIMIT 10 OFFSET 5"; c["params"] = []any{} }, "grants[0].config.mrql", "LIMIT"},
		{"undeclared param", func(c map[string]any) { c["mrql"] = "type = note AND name ~ $other"; c["params"] = []any{} }, "grants[0].config.mrql", "$other"},
		{"unused param", func(c map[string]any) {
			c["mrql"] = "type = note"
			c["params"] = []any{map[string]any{"name": "q", "type": "string", "maxLength": 5}}
		}, "grants[0].config.params[0].name", "never used"},
		{"param compared to unlisted field", func(c map[string]any) { c["fields"] = []any{"id", "created", "tags"} }, "grants[0].config.mrql", "name"},
		{"param below projected meta", func(c map[string]any) {
			c["mrql"] = "type = note AND meta.a.b = $q"
			c["fields"] = []any{"id", "meta.a"}
		}, "grants[0].config.mrql", "meta.a.b"},
		{"param on relation path", func(c map[string]any) {
			c["mrql"] = "type = note AND owner.name = $q"
			c["fields"] = []any{"id", "name"}
		}, "grants[0].config.mrql", "owner.name"},
		{"impossible date", func(c map[string]any) {
			c["mrql"] = "type = note AND created >= $since"
			c["fields"] = []any{"id", "created"}
			c["params"] = []any{map[string]any{"name": "since", "type": "string", "default": "2026-13"}}
		}, "grants[0].config.mrql", "is not a date"},
		{"field outside allow-list", func(c map[string]any) { c["fields"] = []any{"id", "name", "owner.name"} }, "grants[0].config.fields[2]", "allowed"},
		{"field guid", func(c map[string]any) { c["fields"] = []any{"id", "name", "guid"} }, "grants[0].config.fields[2]", "allowed"},
		{"meta key invalid", func(c map[string]any) { c["fields"] = []any{"id", "name", "meta.a-b"} }, "grants[0].config.fields[2]", "allowed"},
		{"meta key empty", func(c map[string]any) { c["fields"] = []any{"id", "name", "meta."} }, "grants[0].config.fields[2]", "allowed"},
		{"resource field on notes", func(c map[string]any) { c["fields"] = []any{"id", "name", "width"} }, "grants[0].config.fields[2]", "resource"},
		{"fields duplicate", func(c map[string]any) { c["fields"] = []any{"id", "name", "id"} }, "grants[0].config.fields[2]", "twice"},
		{"fields empty", func(c map[string]any) { c["fields"] = []any{} }, "grants[0].config.fields", "at least one"},
		{"limit missing", func(c map[string]any) { delete(c, "limit") }, "grants[0].config.limit", "required"},
		{"limit zero", func(c map[string]any) { c["limit"] = 0 }, "grants[0].config.limit", "1 to 200"},
		{"limit too big", func(c map[string]any) { c["limit"] = 201 }, "grants[0].config.limit", "1 to 200"},
		{"scope neither", func(c map[string]any) { delete(c, "scopeGroupId") }, "grants[0].config.scopeGroupId", "required"},
		{"scope both", func(c map[string]any) { c["scope"] = "everything" }, "grants[0].config.scope", "not both"},
		{"scope unknown value", func(c map[string]any) { delete(c, "scopeGroupId"); c["scope"] = "some" }, "grants[0].config.scope", "everything"},
		{"scope group unknown", func(c map[string]any) { c["scopeGroupId"] = 999 }, "grants[0].config.scopeGroupId", "does not exist"},
		{"unknown query key", func(c map[string]any) { c["Limit"] = 5 }, "grants[0].config.Limit", "unknown key"},
		{"param name invalid", func(c map[string]any) { c["params"].([]any)[0].(map[string]any)["name"] = "9q" }, "grants[0].config.params[0].name", "must match"},
		{"param type invalid", func(c map[string]any) { c["params"].([]any)[0].(map[string]any)["type"] = "date" }, "grants[0].config.params[0].type", "string, number or enum"},
		{"param maxLength too big", func(c map[string]any) { c["params"].([]any)[0].(map[string]any)["maxLength"] = 501 }, "grants[0].config.params[0].maxLength", "500"},
		{"param default too long", func(c map[string]any) { c["params"].([]any)[0].(map[string]any)["default"] = strings.Repeat("x", 51) }, "grants[0].config.params[0].default", "50"},
		{"param default wrong type", func(c map[string]any) { c["params"].([]any)[0].(map[string]any)["default"] = 4 }, "grants[0].config.params[0].default", "string"},
		{"param twice", func(c map[string]any) {
			p := c["params"].([]any)[0]
			c["params"] = []any{p, p}
		}, "grants[0].config.params[1].name", "twice"},
		{"param unknown key", func(c map[string]any) { c["params"].([]any)[0].(map[string]any)["Default"] = "" }, "grants[0].config.params[0].Default", "unknown key"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, errs := validateGrants(t, newFakeAppEnv(), grantsJSON(queryWith(t, tc.edit)))
			requireError(t, errs, tc.path, tc.msg)
		})
	}
}

func TestValidateAppGrants_QueryAllowedShapes(t *testing.T) {
	ok := map[string]func(c map[string]any){
		"fixed TEXT with ORDER BY RANK": func(c map[string]any) {
			c["mrql"] = "type = note AND TEXT ~ \"fixed words\" ORDER BY RANK"
			c["params"] = []any{}
		},
		"fixed condition on an unprojected field": func(c map[string]any) {
			c["mrql"] = "type = note AND description ~ \"secret\" AND name ~ $q"
		},
		"number param on projected meta": func(c map[string]any) {
			c["mrql"] = "type = note AND meta.priority >= $n"
			c["params"] = []any{map[string]any{"name": "n", "type": "number", "min": 0, "max": 5, "default": 1}}
		},
		"enum param": func(c map[string]any) {
			c["mrql"] = "type = note AND meta.priority = $p"
			c["params"] = []any{map[string]any{"name": "p", "type": "enum", "options": []any{"low", "5", "high"}, "default": "5"}}
		},
		"resource fields": func(c map[string]any) {
			c["mrql"] = "type = resource AND contentType ~ $q"
			c["fields"] = []any{"id", "contentType", "fileSize", "width", "height"}
		},
		"BETWEEN on a projected field": func(c map[string]any) {
			c["mrql"] = "type = note AND created BETWEEN $a AND $b"
			c["fields"] = []any{"id", "created"}
			c["params"] = []any{
				map[string]any{"name": "a", "type": "string", "default": "2020-01-01"},
				map[string]any{"name": "b", "type": "string", "default": "2030-01-01"},
			}
		},
		"dates and periods": func(c map[string]any) {
			c["mrql"] = "type = note AND created >= $since AND updated IN (TODAY(), YESTERDAY()) AND meta.due <= +7d"
			c["fields"] = []any{"id", "created", "meta.due"}
			c["params"] = []any{map[string]any{"name": "since", "type": "string", "default": "2026-07"}}
		},
		"date param with an empty default": func(c map[string]any) {
			c["mrql"] = "type = note AND created >= $since"
			c["fields"] = []any{"id", "created"}
			c["params"] = []any{map[string]any{"name": "since", "type": "string"}}
		},
		"total": func(c map[string]any) { c["total"] = true },
		"category by name": func(c map[string]any) {
			c["mrql"] = "type = note AND noteType IN (\"Meeting\", 7) AND owner.category != \"Archive\""
			c["params"] = []any{}
		},
		"no params": func(c map[string]any) {
			c["mrql"] = "type = group AND tags = \"x\""
			c["params"] = []any{}
		},
	}
	for name, edit := range ok {
		t.Run(name, func(t *testing.T) {
			_, errs := validateGrants(t, newFakeAppEnv(), grantsJSON(queryWith(t, edit)))
			assert.Empty(t, errs, "%v", errs)
		})
	}
}

func TestValidateAppGrants_ParamDefaultsApplyAndBindAsStrings(t *testing.T) {
	g := mutateGrant(t, openTasksQuery, func(g map[string]any) {
		c := cfg(g)
		c["mrql"] = "type = note AND name ~ $q AND meta.n >= $n"
		c["fields"] = []any{"id", "name", "meta.n"}
		c["params"] = []any{
			map[string]any{"name": "q", "type": "string"},
			map[string]any{"name": "n", "type": "number", "min": 2, "max": 9},
		}
	})
	q := requireValid(t, newFakeAppEnv(), grantsJSON(g))[0].Query
	assert.Equal(t, "", q.Params[0].Default, "an absent string default is empty")
	assert.Equal(t, 200, *q.Params[0].MaxLength)
	assert.Equal(t, 2.0, q.Params[1].Default, "an absent number default is the lowest allowed value")

	// A numeric-looking string default must not turn into a number when bound.
	g2 := mutateGrant(t, openTasksQuery, func(g map[string]any) {
		cfg(g)["params"].([]any)[0].(map[string]any)["default"] = "5"
	})
	requireValid(t, newFakeAppEnv(), grantsJSON(g2))
}

func TestAppForceStringParam(t *testing.T) {
	assert.Equal(t, `"5"`, AppForceStringParam("5"))
	assert.Equal(t, `"a\"b\\c"`, AppForceStringParam(`a"b\c`))
	assert.Equal(t, `""`, AppForceStringParam(""))
}

func TestValidateAppGrants_QueryScopeRules(t *testing.T) {
	everything := queryWith(t, func(c map[string]any) { delete(c, "scopeGroupId"); c["scope"] = "everything" })

	env := newFakeAppEnv()
	grants := requireValid(t, env, grantsJSON(everything))
	assert.Equal(t, AppScopeEverything, grants[0].Query.Scope)
	assert.EqualValues(t, 0, grants[0].Query.ScopeGroupID)

	env.confined = true
	_, errs := validateGrants(t, env, grantsJSON(everything))
	e := requireError(t, errs, "grants[0].config.scope", "unconfined")
	assert.Equal(t, "forbidden", e.Code, "a scoped sharer cannot save everything")

	env = newFakeAppEnv()
	env.invisible[42] = true
	_, errs = validateGrants(t, env, grantsJSON(openTasksQuery))
	e = requireError(t, errs, "grants[0].config.scopeGroupId", "42")
	assert.Equal(t, "forbidden", e.Code, "a saver must see the scope group")
}

func TestValidateAppGrants_QueryCannotProjectAPrivateFieldOfACollection(t *testing.T) {
	leaky := func(field string) string {
		return mutateGrant(t, openTasksQuery, func(g map[string]any) {
			cfg(g)["fields"] = []any{"id", "name", field}
		})
	}
	t.Run("same save", func(t *testing.T) {
		_, errs := validateGrants(t, newFakeAppEnv(), grantsJSON(rsvpCollection, leaky("meta.email")))
		requireError(t, errs, "grants[1].config.fields[2]", "meta.email is private in 'Party RSVPs'")
	})
	t.Run("a non-private meta key is fine", func(t *testing.T) {
		_, errs := validateGrants(t, newFakeAppEnv(), grantsJSON(rsvpCollection, leaky("meta.going")))
		assert.Empty(t, errs)
	})
	t.Run("stored grant of the same note or inside the scope", func(t *testing.T) {
		env := newFakeAppEnv()
		env.privateElse = []AppPrivateField{{Grant: "Other RSVPs", Field: "phone"}}
		_, errs := validateGrants(t, env, grantsJSON(leaky("meta.phone")))
		requireError(t, errs, "grants[0].config.fields[2]", "meta.phone is private in 'Other RSVPs'")
		assert.EqualValues(t, 5, env.lastElse.noteID)
		assert.EqualValues(t, 11, env.lastElse.blockID, "the block's own stored grants are being replaced")
		assert.EqualValues(t, 42, env.lastElse.scope)
		assert.False(t, env.lastElse.everything)
	})
	t.Run("a static ORDER BY on a private key leaks the ranking", func(t *testing.T) {
		sorted := mutateGrant(t, openTasksQuery, func(g map[string]any) {
			cfg(g)["mrql"] = `type = note AND name ~ $q ORDER BY meta.email DESC`
		})
		_, errs := validateGrants(t, newFakeAppEnv(), grantsJSON(rsvpCollection, sorted))
		requireError(t, errs, "grants[1].config.mrql", "meta.email is private in 'Party RSVPs'")
		fine := mutateGrant(t, openTasksQuery, func(g map[string]any) {
			cfg(g)["mrql"] = `type = note AND name ~ $q ORDER BY meta.going DESC`
		})
		_, errs = validateGrants(t, newFakeAppEnv(), grantsJSON(rsvpCollection, fine))
		assert.Empty(t, errs)
		env := newFakeAppEnv()
		env.privateElse = []AppPrivateField{{Grant: "Other RSVPs", Field: "phone"}}
		elsewhere := mutateGrant(t, openTasksQuery, func(g map[string]any) {
			cfg(g)["mrql"] = `type = note AND name ~ $q ORDER BY meta.phone`
		})
		_, errs = validateGrants(t, env, grantsJSON(elsewhere))
		requireError(t, errs, "grants[0].config.mrql", "meta.phone is private in 'Other RSVPs'")
	})
	t.Run("everything checks every collection", func(t *testing.T) {
		env := newFakeAppEnv()
		env.privateElse = []AppPrivateField{{Grant: "Elsewhere", Field: "ssn"}}
		g := mutateGrant(t, openTasksQuery, func(g map[string]any) {
			delete(cfg(g), "scopeGroupId")
			cfg(g)["scope"] = "everything"
			cfg(g)["fields"] = []any{"id", "name", "meta.ssn"}
		})
		_, errs := validateGrants(t, env, grantsJSON(g))
		requireError(t, errs, "grants[0].config.fields[2]", "meta.ssn is private in 'Elsewhere'")
		assert.True(t, env.lastElse.everything)
	})
}

func TestAppQueryPrivateConflictsIncludeOrderBy(t *testing.T) {
	q := &AppQueryConfig{MRQL: `type = note ORDER BY meta.email DESC`, Fields: []string{"name"}}
	assert.Equal(t, []string{"email"}, appQueryPrivateConflicts(q, map[string]bool{"email": true}))
}

func TestAppQueryProjectsMeta(t *testing.T) {
	q := &AppQueryConfig{Fields: []string{"id", "meta.email", "meta.other", "name"}}
	assert.Equal(t, []string{"email"}, q.QueryProjectsMeta(map[string]bool{"email": true, "name": true}))
	assert.Empty(t, q.QueryProjectsMeta(map[string]bool{}))
}

func TestAppGrantKeyTable_ValidatorAcceptsExactlyTheseKeys(t *testing.T) {
	// A config that uses every documented key of every object is accepted, so
	// the table (which the guide and the tool description are generated from)
	// lists nothing the validator refuses.
	full := mutateGrant(t, rsvpCollection, func(g map[string]any) {
		cfg(g)["listScope"] = "all"
		cfg(g)["editScope"] = "all"
	})
	requireValid(t, newFakeAppEnv(), grantsJSON(full))
	var g map[string]any
	require.NoError(t, json.Unmarshal([]byte(full), &g))
	assert.ElementsMatch(t, AppGrantKeyTable["collection"], keysOf(cfg(g)))
	assert.ElementsMatch(t, AppGrantKeyTable["grant"], keysOf(g))

	seenFieldKeys := map[string]bool{}
	for _, f := range cfg(g)["fields"].([]any) {
		for k := range f.(map[string]any) {
			seenFieldKeys[k] = true
		}
	}
	assert.ElementsMatch(t, AppGrantKeyTable["field"], keysOf(anyMap(seenFieldKeys)), "the example fields use every field key")

	allKeys := mutateGrant(t, openTasksQuery, func(g map[string]any) {
		cfg(g)["total"] = true
		cfg(g)["params"].([]any)[0].(map[string]any)["min"] = nil
		delete(cfg(g)["params"].([]any)[0].(map[string]any), "min")
	})
	requireValid(t, newFakeAppEnv(), grantsJSON(allKeys))
	var q map[string]any
	require.NoError(t, json.Unmarshal([]byte(allKeys), &q))
	queryKeys := keysOf(cfg(q))
	assert.Subset(t, AppGrantKeyTable["query"], queryKeys)
	assert.Contains(t, AppGrantKeyTable["query"], "scope", "scope is the other half of scopeGroupId")
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func anyMap(m map[string]bool) map[string]any {
	out := map[string]any{}
	for k := range m {
		out[k] = true
	}
	return out
}

func TestDecodeExactObject_RejectsTrailingAndUnterminated(t *testing.T) {
	for name, raw := range map[string]string{
		"trailing token":    `{"a":1} x`,
		"second object":     `{"a":1}{"b":2}`,
		"trailing value":    `{"a":1} 5`,
		"unterminated":      `{"a":1`,
		"unterminated tail": `{"a":1,`,
	} {
		var errs AppGrantErrors
		_, ok := decodeExactObject(json.RawMessage(raw), nil, "args", &errs)
		if ok || len(errs) == 0 {
			t.Errorf("%s: %q was accepted", name, raw)
		}
	}
	var errs AppGrantErrors
	obj, ok := decodeExactObject(json.RawMessage("  {\"a\": 1}\n "), nil, "args", &errs)
	if !ok || len(errs) != 0 || len(obj) != 1 {
		t.Fatalf("a plain object with whitespace around it was refused: %v", errs)
	}
}

// Text an approver reads in a confirmation must not carry characters that hide
// or reorder it: control and Unicode format characters are refused in the MRQL
// (which may keep newlines and tabs), in enum options and in string defaults.
func TestValidateAppGrants_RefusesControlAndFormatCharactersInShownText(t *testing.T) {
	env := newFakeAppEnv()
	bad := []string{"\u202e", "\u200b", "\u2066", "\x1b", "\r", "\x7f", " "}
	for _, ch := range bad {
		name := fmt.Sprintf("%U", []rune(ch)[0])
		q := mutateGrant(t, openTasksQuery, func(g map[string]any) {
			cfg := g["config"].(map[string]any)
			cfg["mrql"] = "type = note AND name ~ $q " + ch + "ORDER BY created DESC"
		})
		_, errs := validateGrants(t, env, grantsJSON(q))
		requireError(t, errs, "grants[0].config.mrql", "control or formatting characters")

		def := mutateGrant(t, openTasksQuery, func(g map[string]any) {
			g["config"].(map[string]any)["params"].([]any)[0].(map[string]any)["default"] = "a" + ch + "b"
		})
		_, errs = validateGrants(t, env, grantsJSON(def))
		requireError(t, errs, "grants[0].config.params[0].default", "control or formatting characters")

		opt := mutateGrant(t, openTasksQuery, func(g map[string]any) {
			p := g["config"].(map[string]any)["params"].([]any)[0].(map[string]any)
			p["type"], p["options"], p["default"] = "enum", []any{"ok", "x" + ch + "y"}, "ok"
			delete(p, "maxLength")
		})
		_, errs = validateGrants(t, env, grantsJSON(opt))
		requireError(t, errs, "grants[0].config.params[0].options[1]", "control or formatting characters")

		fopt := mutateGrant(t, rsvpCollection, func(g map[string]any) {
			f := g["config"].(map[string]any)["fields"].([]any)[2].(map[string]any)
			f["options"] = []any{"yes", "n" + ch + "o"}
		})
		_, errs = validateGrants(t, env, grantsJSON(fopt))
		requireError(t, errs, "grants[0].config.fields[2].options[1]", "control or formatting characters")
		_ = name
	}
	// Newlines and tabs stay legal in an MRQL text.
	ok := mutateGrant(t, openTasksQuery, func(g map[string]any) {
		g["config"].(map[string]any)["mrql"] = "type = note\n\tAND name ~ $q ORDER BY created DESC"
	})
	_, errs := validateGrants(t, env, grantsJSON(ok))
	assert.Empty(t, errs)
}
