package shortcodes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeRelations records every request and answers from a fixed list.
type fakeRelations struct {
	entries []RelationEntry
	err     error
	calls   []RelationsRequest
}

func (f *fakeRelations) list(_ context.Context, req RelationsRequest) ([]RelationEntry, error) {
	f.calls = append(f.calls, req)
	return f.entries, f.err
}

func relationsGroup(id uint) MetaShortcodeContext {
	return MetaShortcodeContext{EntityType: "group", EntityID: id, Entity: struct{ Name string }{"Carrier"}}
}

func renderRelations(t *testing.T, f *fakeRelations, input string, ctx MetaShortcodeContext) string {
	t.Helper()
	reqCtx := context.Background()
	if f != nil {
		reqCtx = WithRelationLister(reqCtx, f.list)
	}
	return Process(reqCtx, input, ctx, nil, nil)
}

var twoTypes = []RelationEntry{
	{Direction: "out", Type: "Depends on", Name: "db", EntityID: 12, EntityName: "Auth Service", EntityCategory: "Service"},
	{Direction: "out", Type: "Depends on", EntityID: 13, EntityName: "Queue"},
	{Direction: "out", Type: "Owned by", EntityID: 14, EntityName: "Platform Team", EntityCategory: "Team"},
}

func TestRelations_InlineMarkup(t *testing.T) {
	f := &fakeRelations{entries: twoTypes}
	got := renderRelations(t, f, `[relations]`, relationsGroup(7))
	want := `<div class="relations-shortcode" data-direction="out"><ul class="relations-shortcode__types" role="list">` +
		`<li class="relations-shortcode__type"><span class="relations-shortcode__label">Depends on</span><ul class="relations-shortcode__list" role="list">` +
		`<li class="relations-shortcode__entry"><a href="/group?id=12">Auth Service</a> <span class="relations-shortcode__category">(Service)</span></li>` +
		`<li class="relations-shortcode__entry"><a href="/group?id=13">Queue</a></li>` +
		`</ul></li>` +
		`<li class="relations-shortcode__type"><span class="relations-shortcode__label">Owned by</span><ul class="relations-shortcode__list" role="list">` +
		`<li class="relations-shortcode__entry"><a href="/group?id=14">Platform Team</a> <span class="relations-shortcode__category">(Team)</span></li>` +
		`</ul></li></ul></div>`
	assert.Equal(t, want, got)
	require.Len(t, f.calls, 1)
	assert.Equal(t, RelationsRequest{EntityType: "group", Kind: "typed", EntityID: 7, Direction: "out", Limit: 20}, f.calls[0])
}

func TestRelations_IncomingLabelAndFallbackNames(t *testing.T) {
	f := &fakeRelations{entries: []RelationEntry{
		{Direction: "in", Type: "Blocks", EntityID: 3, EntityName: "  "},
		{Direction: "in", Type: "", EntityID: 4, EntityName: "Four"},
	}}
	got := renderRelations(t, f, `[relations direction="in"]`, relationsGroup(7))
	assert.Contains(t, got, `data-direction="in"`)
	assert.Contains(t, got, `<span class="relations-shortcode__label">Incoming: Blocks</span>`)
	assert.Contains(t, got, `<a href="/group?id=3">Group 3</a>`, "a blank name falls back so the link keeps an accessible name")
	assert.Contains(t, got, `<span class="relations-shortcode__label">Incoming: Relation</span>`)
	assert.Equal(t, "in", f.calls[0].Direction)

	out := renderRelations(t, &fakeRelations{entries: twoTypes}, `[relations direction="out"]`, relationsGroup(7))
	assert.NotContains(t, out, "Incoming:")
}

func TestRelations_EscapesEveryField(t *testing.T) {
	evil := `<script>x</script>"`
	f := &fakeRelations{entries: []RelationEntry{
		{Direction: "out", Type: evil, Name: evil, Description: evil, EntityID: 5, EntityName: evil, EntityCategory: evil},
	}}
	inline := renderRelations(t, f, `[relations]`, relationsGroup(7))
	assert.NotContains(t, inline, "<script>")
	assert.Equal(t, 3, strings.Count(inline, "&lt;script&gt;x&lt;/script&gt;&#34;"), inline)

	block := renderRelations(t, f, `[relations]<i>[item path="Name"]|[item path="Description"]|[item path="Type"]|[item path="GroupName"]|[item path="GroupCategory"]</i>[/relations]`, relationsGroup(7))
	assert.NotContains(t, block, "<script>")
	assert.Equal(t, 6, strings.Count(block, "&lt;script&gt;x&lt;/script&gt;&#34;"), block)
}

func TestRelations_AttributePassThrough(t *testing.T) {
	cases := []struct {
		input string
		want  RelationsRequest
	}{
		{`[relations type="  Depends on "]`, RelationsRequest{EntityType: "group", Kind: "typed", EntityID: 7, Type: "Depends on", Direction: "out", Limit: 20}},
		{`[relations direction=" in "]`, RelationsRequest{EntityType: "group", Kind: "typed", EntityID: 7, Direction: "in", Limit: 20}},
		{`[relations limit=""]`, RelationsRequest{EntityType: "group", Kind: "typed", EntityID: 7, Direction: "out", Limit: 20}},
		{`[relations limit="abc"]`, RelationsRequest{EntityType: "group", Kind: "typed", EntityID: 7, Direction: "out", Limit: 20}},
		{`[relations limit="0"]`, RelationsRequest{EntityType: "group", Kind: "typed", EntityID: 7, Direction: "out", Limit: 20}},
		{`[relations limit="-3"]`, RelationsRequest{EntityType: "group", Kind: "typed", EntityID: 7, Direction: "out", Limit: 20}},
		{`[relations limit="250"]`, RelationsRequest{EntityType: "group", Kind: "typed", EntityID: 7, Direction: "out", Limit: 100}},
		{`[relations limit="7"]`, RelationsRequest{EntityType: "group", Kind: "typed", EntityID: 7, Direction: "out", Limit: 7}},
	}
	for _, c := range cases {
		f := &fakeRelations{}
		renderRelations(t, f, c.input, relationsGroup(7))
		require.Len(t, f.calls, 1, c.input)
		assert.Equal(t, c.want, f.calls[0], c.input)
	}
}

func TestRelations_InvalidDirectionRunsNoLookup(t *testing.T) {
	for _, dir := range []string{"both", "sideways", ""} {
		f := &fakeRelations{entries: twoTypes}
		got := renderRelations(t, f, fmt.Sprintf(`[relations direction=%q]`, dir), relationsGroup(7))
		assert.Contains(t, got, "shortcode-error", dir)
		assert.Contains(t, got, `direction must be &#34;out&#34; or &#34;in&#34;`, dir)
		assert.Empty(t, f.calls, dir)
	}
}

func TestRelations_OnlyEntitiesHaveRelations(t *testing.T) {
	for _, ctx := range []MetaShortcodeContext{
		{EntityType: "category", EntityID: 3},
		{EntityType: "group", EntityID: 0},
		{EntityType: "resource", EntityID: 0},
	} {
		f := &fakeRelations{entries: twoTypes}
		got := renderRelations(t, f, `[relations]`, ctx)
		assert.Equal(t, "<!-- mr:relations: only groups, resources and notes have relations -->", got, ctx.EntityType)
		assert.Empty(t, f.calls)
	}
}

// kindFake answers each kind from its own list, as the application does.
type kindFake struct {
	byKind map[string][]RelationEntry
	calls  []RelationsRequest
}

func (f *kindFake) list(_ context.Context, req RelationsRequest) ([]RelationEntry, error) {
	f.calls = append(f.calls, req)
	got := f.byKind[req.Kind]
	return got[:min(len(got), req.Limit)], nil
}

func renderKinds(f *kindFake, input string, ctx MetaShortcodeContext) string {
	return Process(WithRelationLister(context.Background(), f.list), input, ctx, nil, nil)
}

var resourceLinks = map[string][]RelationEntry{
	RelationsKindGroups: {{EntityID: 4, EntityName: "Trip", EntityCategory: "Project"}},
	RelationsKindNotes:  {{EntityID: 8, EntityName: "Packing list", EntityCategory: "Checklist"}, {EntityID: 9, EntityName: " "}},
}

func TestRelations_ResourceListsItsLinksByDefault(t *testing.T) {
	f := &kindFake{byKind: resourceLinks}
	got := renderKinds(f, `[relations]`, MetaShortcodeContext{EntityType: "resource", EntityID: 3})
	want := `<div class="relations-shortcode" data-direction="out"><ul class="relations-shortcode__types" role="list">` +
		`<li class="relations-shortcode__type"><span class="relations-shortcode__label">Groups</span><ul class="relations-shortcode__list" role="list">` +
		`<li class="relations-shortcode__entry"><a href="/group?id=4">Trip</a> <span class="relations-shortcode__category">(Project)</span></li>` +
		`</ul></li>` +
		`<li class="relations-shortcode__type"><span class="relations-shortcode__label">Notes</span><ul class="relations-shortcode__list" role="list">` +
		`<li class="relations-shortcode__entry"><a href="/note?id=8">Packing list</a> <span class="relations-shortcode__category">(Checklist)</span></li>` +
		`<li class="relations-shortcode__entry"><a href="/note?id=9">Note 9</a></li>` +
		`</ul></li></ul></div>`
	assert.Equal(t, want, got)
	assert.Equal(t, []RelationsRequest{
		{EntityType: "resource", EntityID: 3, Kind: "groups", Direction: "out", Limit: 20},
		{EntityType: "resource", EntityID: 3, Kind: "notes", Direction: "out", Limit: 19},
	}, f.calls, "the second kind asks only for what the first left of limit")
}

func TestRelations_NoteListsGroupsAndResources(t *testing.T) {
	f := &kindFake{byKind: map[string][]RelationEntry{
		RelationsKindResources: {{EntityID: 5, EntityName: "map.png"}},
	}}
	got := renderKinds(f, `[relations]`, MetaShortcodeContext{EntityType: "note", EntityID: 3})
	assert.Contains(t, got, `<span class="relations-shortcode__label">Resources</span>`)
	assert.Contains(t, got, `<a href="/resource?id=5">map.png</a>`)
	assert.NotContains(t, got, "Groups", "a kind with no visible links has no run")
	require.Len(t, f.calls, 2)
	assert.Equal(t, []string{"groups", "resources"}, []string{f.calls[0].Kind, f.calls[1].Kind})
}

func TestRelations_KindSelectsOneRun(t *testing.T) {
	f := &kindFake{byKind: resourceLinks}
	got := renderKinds(f, `[relations kind=" notes "]`, MetaShortcodeContext{EntityType: "resource", EntityID: 3})
	assert.NotContains(t, got, "Trip")
	assert.Contains(t, got, "Packing list")
	require.Len(t, f.calls, 1)
	assert.Equal(t, "notes", f.calls[0].Kind)
}

func TestRelations_GroupDefaultsToTypedAndTakesLinks(t *testing.T) {
	f := &kindFake{byKind: map[string][]RelationEntry{
		RelationsKindTyped:     {{Type: "Depends on", EntityID: 2, EntityName: "Auth"}},
		RelationsKindGroups:    {{EntityID: 3, EntityName: "Sibling"}},
		RelationsKindResources: {{EntityID: 4, EntityName: "spec.pdf"}},
		RelationsKindNotes:     {{EntityID: 5, EntityName: "Minutes"}},
	}}
	typed := renderKinds(f, `[relations]`, relationsGroup(7))
	assert.Contains(t, typed, "Depends on")
	assert.NotContains(t, typed, "Sibling")

	f.calls = nil
	links := renderKinds(f, `[relations kind="links" direction="in"]`, relationsGroup(7))
	assert.Contains(t, links, `<span class="relations-shortcode__label">Incoming: Groups</span>`, "group-to-group links have a direction")
	assert.Contains(t, links, `<span class="relations-shortcode__label">Resources</span>`, "other links have none")
	assert.Contains(t, links, `<a href="/resource?id=4">spec.pdf</a>`)
	assert.Contains(t, links, `<a href="/note?id=5">Minutes</a>`)
	assert.Equal(t, []string{"groups", "resources", "notes"}, []string{f.calls[0].Kind, f.calls[1].Kind, f.calls[2].Kind})
}

func TestRelations_LimitSpansRuns(t *testing.T) {
	f := &kindFake{byKind: resourceLinks}
	got := renderKinds(f, `[relations limit="2"]`, MetaShortcodeContext{EntityType: "resource", EntityID: 3})
	assert.Contains(t, got, "Trip")
	assert.Contains(t, got, "Packing list")
	assert.NotContains(t, got, "Note 9")

	f = &kindFake{byKind: resourceLinks}
	renderKinds(f, `[relations limit="1"]`, MetaShortcodeContext{EntityType: "resource", EntityID: 3})
	require.Len(t, f.calls, 1, "a full limit asks the next kind for nothing")
}

func TestRelations_KindTheCarrierLacks(t *testing.T) {
	cases := []struct {
		input, entityType, want string
	}{
		{`[relations kind="typed"]`, "resource", "<!-- mr:relations: only groups have typed relations -->"},
		{`[relations kind="resources"]`, "resource", "<!-- mr:relations: a resource has no linked resources -->"},
		{`[relations kind="notes"]`, "note", "<!-- mr:relations: a note has no linked notes -->"},
	}
	for _, c := range cases {
		f := &kindFake{}
		assert.Equal(t, c.want, renderKinds(f, c.input, MetaShortcodeContext{EntityType: c.entityType, EntityID: 3}), c.input)
		assert.Empty(t, f.calls, c.input)
	}
}

func TestRelations_AttributeMistakes(t *testing.T) {
	cases := map[string]string{
		`[relations kind="related"]`:             `kind must be &#34;typed&#34;, &#34;links&#34;, &#34;groups&#34;, &#34;resources&#34; or &#34;notes&#34;`,
		`[relations kind="notes" type="Blocks"]`: `type applies only to kind=&#34;typed&#34;`,
	}
	for input, want := range cases {
		f := &kindFake{}
		got := renderKinds(f, input, relationsGroup(7))
		assert.Contains(t, got, "shortcode-error", input)
		assert.Contains(t, got, want, input)
		assert.Empty(t, f.calls, input)
	}
	// On a resource, whose default is links, a type= names nothing it lists.
	got := renderKinds(&kindFake{}, `[relations type="Blocks"]`, MetaShortcodeContext{EntityType: "resource", EntityID: 3})
	assert.Contains(t, got, `type applies only to kind=&#34;typed&#34;`)
}

func TestRelations_LinkItemFields(t *testing.T) {
	f := &kindFake{byKind: map[string][]RelationEntry{
		RelationsKindGroups: {{EntityID: 4, EntityName: "Trip", EntityCategory: "Project",
			EntityDescription: "Summer", EntityMeta: json.RawMessage(`{"status":"open"}`)}},
		RelationsKindNotes: {{EntityID: 8, EntityName: "List", EntityDescription: "Pack",
			EntityMeta: json.RawMessage(`{"done":3}`)}},
	}}
	body := `[relations]<b>[item path="Kind"]|[item path="Type"]|[item path="Direction" default="-"]|[item path="EntityType"]|[item path="EntityID"]|[item path="EntityName"]|[item path="EntityURL"]|[item path="EntityCategory" default="-"]|[item path="EntityDescription"]|[item path="EntityMeta.status" default="-"]|[item path="GroupName" default="no group"]</b>[/relations]`
	got := renderKinds(f, body, MetaShortcodeContext{EntityType: "resource", EntityID: 3})
	assert.Contains(t, got, `<b>groups|Groups|-|group|4|Trip|/group?id=4|Project|Summer|open|Trip</b>`)
	assert.Contains(t, got, `<b>notes|Notes|-|note|8|List|/note?id=8|-|Pack|-|no group</b>`, "Group* names exist only where the far end is a group")
	require.Len(t, f.calls, 2)
	assert.True(t, f.calls[0].Details)

	f.calls = nil
	renderKinds(f, `[relations]<b>[item path="EntityName"]</b>[/relations]`, MetaShortcodeContext{EntityType: "resource", EntityID: 3})
	assert.False(t, f.calls[0].Details)
	f.calls = nil
	renderKinds(f, `[relations]<b>[calc expr="item.EntityMeta.done + 1"]</b>[/relations]`, MetaShortcodeContext{EntityType: "resource", EntityID: 3})
	assert.True(t, f.calls[0].Details)
}

func TestRelations_SharedEntriesAreNotWrittenThrough(t *testing.T) {
	shared := []RelationEntry{{EntityID: 4, EntityName: "Trip"}}
	f := &kindFake{byKind: map[string][]RelationEntry{RelationsKindGroups: shared}}
	renderKinds(f, `[relations kind="groups"]`, MetaShortcodeContext{EntityType: "resource", EntityID: 3})
	assert.Equal(t, RelationEntry{EntityID: 4, EntityName: "Trip"}, shared[0], "the lister's page cache hands the same slice to every render")
}

func TestRelations_EmptyItemBranchRendersTheList(t *testing.T) {
	inline := renderRelations(t, &fakeRelations{entries: twoTypes}, `[relations]`, relationsGroup(7))
	assert.Equal(t, inline, renderRelations(t, &fakeRelations{entries: twoTypes}, "[relations] \n[/relations]", relationsGroup(7)))
	assert.Equal(t, inline, renderRelations(t, &fakeRelations{entries: twoTypes}, "[relations][else]None[/relations]", relationsGroup(7)))
	assert.Equal(t, "None", renderRelations(t, &fakeRelations{}, "[relations][else]None[/relations]", relationsGroup(7)))
}

func TestRelations_UnavailableWithoutLister(t *testing.T) {
	assert.Equal(t, "<!-- mr:relations unavailable in this context -->", renderRelations(t, nil, `[relations]`, relationsGroup(7)))
	explicitNil := Process(WithRelationLister(context.Background(), nil), `[relations]`, relationsGroup(7), nil, nil)
	assert.Equal(t, "<!-- mr:relations unavailable in this context -->", explicitNil)

	// The surface's handle cannot confine the viewer: the lister says so
	// rather than answering from an unscoped read.
	f := &fakeRelations{err: fmt.Errorf("wrapped: %w", ErrRelationsUnavailable)}
	assert.Equal(t, "<!-- mr:relations unavailable in this context -->", renderRelations(t, f, `[relations]`, relationsGroup(7)))
}

func TestRelations_EmptyResult(t *testing.T) {
	assert.Equal(t, "ab", renderRelations(t, &fakeRelations{}, `a[relations]b`, relationsGroup(7)))
	assert.Equal(t, "ab", renderRelations(t, &fakeRelations{}, `a[relations]<i>[item path="Name"]</i>[/relations]b`, relationsGroup(7)))
	got := renderRelations(t, &fakeRelations{}, `[relations]x[else]<p>None for [property path="Name"].</p>[/relations]`, relationsGroup(7))
	assert.Equal(t, "<p>None for Carrier.</p>", got)
}

func TestRelations_BlockBody(t *testing.T) {
	f := &fakeRelations{entries: twoTypes}
	got := renderRelations(t, f,
		`[relations]<b>[item index="true"]. [item path="Name" default="(unnamed)"] [item path="GroupName"] [item path="GroupURL"] [item path="Direction"] [item path="GroupID"] [property path="Name"]</b>[/relations]`,
		relationsGroup(7))
	assert.Contains(t, got, `<li class="relations-shortcode__entry"><b>1. db Auth Service /group?id=12 out 12 Carrier</b></li>`)
	assert.Contains(t, got, `<li class="relations-shortcode__entry"><b>2. (unnamed) Queue /group?id=13 out 13 Carrier</b></li>`)
	assert.Contains(t, got, `<span class="relations-shortcode__label">Owned by</span><ul class="relations-shortcode__list" role="list"><li class="relations-shortcode__entry"><b>3. (unnamed) Platform Team /group?id=14 out 14 Carrier</b></li>`)
	assert.False(t, f.calls[0].Details, "a body that never names the far group's details does not load them")
}

func TestRelations_ValuesAreNeverTemplateSource(t *testing.T) {
	f := &fakeRelations{entries: []RelationEntry{{Direction: "out", Type: "T", Name: `[property path="Name"]`, EntityID: 1, EntityName: "G"}}}
	got := renderRelations(t, f, `[relations]<i>[item path="Name"]</i>[/relations]`, relationsGroup(7))
	assert.Contains(t, got, `<i>[property path=&#34;Name&#34;]</i>`)
	assert.NotContains(t, got, "Carrier")
}

func TestRelations_FarGroupDetailsLoadOnlyWhenNamed(t *testing.T) {
	entries := []RelationEntry{{
		Direction: "out", Type: "Depends on", EntityID: 12, EntityName: "Auth",
		EntityDescription: "Signs tokens", EntityMeta: json.RawMessage(`{"status":"green","cost":3}`),
	}}
	for _, body := range []string{
		`[item path="GroupMeta.status"]`,
		`[item path="GroupDescription"]`,
		`[calc expr="item.GroupMeta.cost * 2"]`,
	} {
		f := &fakeRelations{entries: entries}
		got := renderRelations(t, f, `[relations]<i>`+body+`</i>[/relations]`, relationsGroup(7))
		require.Len(t, f.calls, 1, body)
		assert.True(t, f.calls[0].Details, body)
		switch {
		case strings.Contains(body, "status"):
			assert.Contains(t, got, "<i>green</i>")
		case strings.Contains(body, "Description"):
			assert.Contains(t, got, "<i>Signs tokens</i>")
		default:
			assert.Contains(t, got, "<i>6</i>")
		}
	}
	// The inline form and the [else] branch never read them.
	f := &fakeRelations{}
	renderRelations(t, f, `[relations]x[else][meta path="GroupMeta"][/relations]`, relationsGroup(7))
	renderRelations(t, f, `[relations type="GroupMeta"]`, relationsGroup(7))
	require.Len(t, f.calls, 2)
	assert.False(t, f.calls[0].Details)
	assert.False(t, f.calls[1].Details)
}

func TestRelations_Errors(t *testing.T) {
	f := &fakeRelations{err: errors.New("pq: relation \"secret_table\" does not exist")}
	got := renderRelations(t, f, `[relations]`, relationsGroup(7))
	assert.Contains(t, got, "could not load relations")
	assert.NotContains(t, got, "secret_table")

	f = &fakeRelations{err: fmt.Errorf("%w: inline query budget exceeded (3 per page); refine templates or raise -mrql-page-query-budget", ErrRelationsBudget)}
	got = renderRelations(t, f, `[relations]`, relationsGroup(7))
	assert.Contains(t, got, "inline query budget exceeded (3 per page)")
	assert.NotContains(t, got, "relations: budget")

	f = &fakeRelations{err: fmt.Errorf("query: %w", context.DeadlineExceeded)}
	assert.Contains(t, renderRelations(t, f, `[relations]`, relationsGroup(7)), "lookup timed out")
}

func TestRelations_StoppedRenderAndReloadFace(t *testing.T) {
	// The render is cancelled while the lookup runs: nothing is written.
	render, cancel := context.WithCancel(context.Background())
	defer cancel()
	lister := func(context.Context, RelationsRequest) ([]RelationEntry, error) {
		cancel()
		return twoTypes, nil
	}
	assert.Empty(t, Process(WithRelationLister(render, lister), `[relations]`, relationsGroup(7), nil, nil))

	f := &fakeRelations{entries: twoTypes}
	got := Process(WithRelationLister(context.Background(), f.list), `[reload][relations][/reload]`, relationsGroup(7), nil, nil)
	assert.Contains(t, got, "[relations] cannot be used inside a [reload] button face")
	assert.Empty(t, f.calls)
}

func TestRelations_TooltipRendersNamesWithoutLinks(t *testing.T) {
	f := &fakeRelations{entries: twoTypes}
	reqCtx := WithRelationLister(WithinTooltip(context.Background()), f.list)
	got := Process(reqCtx, `[relations]`, relationsGroup(7), nil, nil)
	assert.NotContains(t, got, "<a ")
	assert.Contains(t, got, `<li class="relations-shortcode__entry">Auth Service <span class="relations-shortcode__category">(Service)</span></li>`)
}
