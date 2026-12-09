package shortcodes

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// itemsCtx is a note whose Meta lists entities by bare ID and by object.
func itemsCtx() MetaShortcodeContext {
	ctx := noteCtx()
	ctx.Meta = []byte(`{"ids":[7,1],"refs":[{"id":7,"t":"group"},{"id":42,"t":"resource"},{"id":"[property path='Name']","t":"group"},{"id":7,"t":"category"}]}`)
	return ctx
}

func TestUsingIdItemInEach(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"bare ids", `[each path="ids"]<i>[using type="group" id-item="."][property path="Name"][/using]</i>[/each]`, "<i>Project</i><i>Root</i>"},
		{"objects with a type each",
			`[each path="refs"]<i>[using type-item="t" id-item="id"][property path="Name"][else]none for [property path="Name"][/using]</i>[/each]`,
			// Not an ID, and not a type [using] can switch to: [else], against the carrier.
			"<i>Project</i><i>photo.jpg</i><i>none for Meeting</i><i>none for Meeting</i>"},
		{"the element alongside", `[each path="refs" limit="1"][item path="t"]: [using type="group" id-item="id"][meta path="status" inline="true"][/using][/each]`, "group: active"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, renderUsing(t, newUsingFixture(), itemsCtx(), tc.src))
		})
	}
}

func TestUsingIdItemUnboundRendersElse(t *testing.T) {
	cases := map[string]string{
		"outside any loop":      `[using type="group" id-item="id"]x[else]none[/using]`,
		"inside a nested block": `[each path="refs" limit="1"][conditional field="Name" eq="Meeting"][using type="group" id-item="id"]x[else]none[/using][/conditional][/each]`,
		"in the else branch":    `[each path="absent"]y[else][using type="group" id-item="id"]x[else]none[/using][/each]`,
		"type-item unbound":     `[using type-item="t" id-item="id"]x[else]none[/using]`,
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			f := newUsingFixture()
			assert.Equal(t, "none", renderUsing(t, f, itemsCtx(), src))
			assert.Empty(t, f.calls, "an unbound id-item looks nothing up")
		})
	}
}

func TestUsingIdItemAttributeMistakes(t *testing.T) {
	cases := map[string]string{
		`[using type="group" type-item="t" id-item="id"]x[/using]`: "[using] takes type or type-item, not both",
		`[using type-item="t" id="7"]x[/using]`:                    "[using] type-item works only with id-item",
		`[using type="group" id="7" id-item="id"]x[/using]`:        "[using] takes exactly one of id, id-path, id-prop, id-item, rel or query",
		`[using id-item="id"]x[/using]`:                            `[using] type must be &#34;group&#34;, &#34;resource&#34; or &#34;note&#34;`,
	}
	for src, want := range cases {
		got := renderUsing(t, newUsingFixture(), itemsCtx(), `[each path="refs" limit="1"]`+src+`[/each]`)
		assert.Contains(t, got, want, src)
	}
}

func TestUsingIdItemInRelationsListsTheFarEntitysRelations(t *testing.T) {
	f := &kindFake{byKind: map[string][]RelationEntry{
		RelationsKindGroups: {{EntityID: 7, EntityName: "Project"}},
		RelationsKindNotes:  {{EntityID: 9, EntityName: "Minutes"}},
	}}
	exec := newUsingFixture()
	src := `[relations kind="groups"][using type-item="EntityType" id-item="EntityID"]<h4>[property path="Name"]</h4>[relations kind="notes"][/relations][/using][/relations]`
	reqCtx := WithRelationLister(context.Background(), f.list)
	got := Process(reqCtx, src, MetaShortcodeContext{EntityType: "resource", EntityID: 42, Entity: &usingEntity{ID: 42, Name: "photo.jpg"}}, nil, exec.exec)

	assert.Contains(t, got, "<h4>Project</h4>")
	assert.Contains(t, got, `<a href="/note?id=9">Minutes</a>`)
	require.Len(t, f.calls, 2)
	assert.Equal(t, RelationsRequest{EntityType: "resource", EntityID: 42, Kind: "groups", Direction: "out", Limit: 20}, f.calls[0])
	assert.Equal(t, RelationsRequest{EntityType: "group", EntityID: 7, Kind: "notes", Direction: "out", Limit: 20}, f.calls[1],
		"the inner [relations] reads the entity [using] switched to")
}

// Share pages render [each] with no executor. A [using id-item] there must
// leave the same comment the processor's dispatch leaves, not call nil.
func TestUsingIdItemWithoutExecutor(t *testing.T) {
	got := Process(context.Background(), `[each path="ids"][using type="group" id-item="."]x[/using][/each]`, itemsCtx(), nil, nil)
	assert.Equal(t, "<!-- mr:using unavailable in this context --><!-- mr:using unavailable in this context -->", got)

	f := &kindFake{byKind: map[string][]RelationEntry{RelationsKindGroups: {{EntityID: 7, EntityName: "Project"}}}}
	got = Process(WithRelationLister(context.Background(), f.list),
		`[relations kind="groups"][using type-item="EntityType" id-item="EntityID"]x[/using][/relations]`,
		MetaShortcodeContext{EntityType: "resource", EntityID: 42}, nil, nil)
	assert.Contains(t, got, "<!-- mr:using unavailable in this context -->")
}
