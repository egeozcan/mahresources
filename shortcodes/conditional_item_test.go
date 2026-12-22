package shortcodes

import (
	"context"
	"encoding/json"
	"html"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func tasksCtx() MetaShortcodeContext {
	ctx := noteCtx()
	ctx.Meta = json.RawMessage(`{
		"status":"active","done":"page",
		"tasks":[{"title":"Paint","done":true,"qty":2,"due":"2026-12-01"},{"title":"Sand","done":false,"qty":5,"due":"2026-12-22"},{"title":"Buy"}],
		"phones":[{"number":"1","label":"home"},{"number":"2","label":""},{"number":"3"}],
		"colors":["red","blue"],
		"nums":[1500000,2.5],
		"mixed":[{"v":["a","b"]},{"v":[]},{"v":{"k":1}},{"v":null},{}],
		"rows":[{"w":1},{"w":2}],
		"refs":[{"id":7,"t":"group"},{"id":42,"t":"resource"}]
	}`)
	return ctx
}

func TestConditionalItemInEach(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	cases := []struct{ name, src, want string }{
		{"eq", `[each path="tasks"]<li>[conditional item="done" eq="true"]&#10003; [/conditional][item path="title"]</li>[/each]`,
			"<li>&#10003; Paint</li><li>Sand</li><li>Buy</li>"},
		{"item in the branch", `[each path="phones"][item path="number"][conditional item="label" not-empty="true"] ([item path="label"])[/conditional];[/each]`,
			"1 (home);2;3;"},
		{"the element itself", `[each path="colors"][conditional item="." eq="red"]<b>[item]</b>[else][item][/conditional] [/each]`, "<b>red</b> blue "},
		{"elseif", `[each path="tasks"][conditional item="done" eq="true"]a[elseif item="done" eq="false"]b[elseif item="title" eq="Buy"]c[/conditional][/each]`, "abc"},
		{"only the elseif reads the element", `[each path="tasks"][conditional path="status" eq="off"]x[elseif item="done" eq="true"]y[else]z[/conditional][/each]`, "yzz"},
		{"numbered", `[each path="tasks"][conditional item="done" not-empty="true" item2="qty" gt2="3"][item path="title"][/conditional][/each]`, "Sand"},
		{"any", `[each path="tasks"][conditional item="done" eq="true" item2="title" eq2="Buy" combine="any"][item path="title"],[/conditional][/each]`, "Paint,Buy,"},
		{"mixed sources", `[each path="tasks"][conditional path="status" eq="active" item2="done" eq2="true" field3="Name" eq3="Meeting"][item path="title"][/conditional][/each]`, "Paint"},
		{"path still reads the page", `[each path="colors"][conditional path="done" eq="page"][item] [/conditional][/each]`, "red blue "},
		{"operators", `[each path="tasks"][conditional item="title" in="Sand,Buy"]i[/conditional][conditional item="title" contains="ai"]c[/conditional][conditional item="title" matches="^S"]m[/conditional][conditional item="done" empty="true"]e[/conditional];[/each]`,
			"c;im;ie;"},
		{"dates", `[each path="tasks"][conditional item="due" before="today"]late[elseif item="due" on="today"]today[else]-[/conditional] [/each]`, "late today - "},
		{"numbers as printed", `[each path="nums"][conditional item="." eq="1500000"][item][/conditional][conditional item="." lt="3"]<[/conditional][/each]`, "1500000<"},
		{"calc", `[each path="tasks"][conditional item="qty" gt="0"][calc expr="item.qty * 2"];[/conditional][/each]`, "4;10;"},
		{"index", `[each path="colors"][conditional item="." neq=""][item index="true"].[/conditional][/each]`, "1.2."},
		{"nested", `[each path="tasks"][conditional item="done" not-empty="true"][conditional path="status" eq="active"][conditional item="qty" eq="5"][item path="title"][/conditional][/conditional][/conditional][/each]`, "Sand"},
		{"nested loop binds its own", `[each path="rows"][conditional item="w" gt="0"][item path="w"]([each path="rows"][conditional item="w" eq="2"][item path="w"][/conditional][/each])[/conditional][/each]`, "1(2)2(2)"},
		{"using", `[each path="refs"][conditional item="t" eq="group"][using type="group" id-item="id"][property path="Name"][else]none[/using][/conditional][/each]`, "Project"},
		{"lists and objects", `[each path="mixed"][conditional item="v" contains="b"]b[/conditional][conditional item="v" empty="true"]e[/conditional];[/each]`, "b;;;e;e;"},
		{"[item] after the condition", `[each path="colors" limit="1"][conditional item="." eq="red"]x[/conditional][item][/each]`, "xred"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Process(WithRenderTime(context.Background(), now), tc.src, tasksCtx(), nil, newUsingFixture().exec)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestConditionalItemInRelations(t *testing.T) {
	f := &fakeRelations{entries: []RelationEntry{
		{Type: "Depends on", EntityID: 1500000, EntityName: "Auth", EntityMeta: json.RawMessage(`{"status":"live"}`)},
		{Type: "Owned by", EntityID: 13, EntityName: "Queue", EntityDescription: "slow"},
	}}
	got := renderRelations(t, f, `[relations][conditional item="EntityID" eq="1500000"]<b>[item path="GroupName"]</b>[else][item path="GroupName"][/conditional][/relations]`, relationsGroup(7))
	assert.Contains(t, got, "<b>Auth</b>")
	assert.Contains(t, got, `<li class="relations-shortcode__entry">Queue</li>`)
	require.Len(t, f.calls, 1)
	assert.False(t, f.calls[0].Details, "nothing read the far entity's Meta or Description")

	// The far entity's Meta and Description are fetched when only a condition,
	// or a token inside one, reads them.
	for _, src := range []string{
		`[relations][conditional item="EntityMeta.status" eq="live"]live[/conditional][/relations]`,
		`[relations][conditional path="a" empty="true"]x[elseif item="EntityMeta.status" eq="live"]live[/conditional][/relations]`,
		`[relations][conditional item="EntityID" gt="0"][conditional path="a" empty="true"][item path="EntityMeta.status"][/conditional][/conditional][/relations]`,
		`[relations][conditional path="a" empty="true"][item path="GroupDescription" format="upper"][/conditional][/relations]`,
	} {
		f.calls = nil
		renderRelations(t, f, src, relationsGroup(7))
		require.Len(t, f.calls, 1)
		assert.True(t, f.calls[0].Details, src)
	}
	assert.Contains(t, renderRelations(t, f, `[relations][conditional path="a" empty="true"][item path="GroupDescription" format="upper"][/conditional][/relations]`, relationsGroup(7)), "SLOW")
}

func TestConditionalItemMistakes(t *testing.T) {
	const unbound = "item= only works inside [each] or [relations]"
	const empty = `is empty; use item="." for the element itself`
	cases := []struct{ src, want string }{
		{`[conditional item="done" eq="true"]x[else]y[/conditional]`, unbound},
		{`[conditional path="status" eq="active"]x[elseif item="done" eq="true"]y[/conditional]`, unbound},
		{`[conditional path="status" eq="active" item2="done" eq2="true"]x[/conditional]`, unbound},
		{`[each path="missing"]x[else][conditional item="done" eq="true"]y[/conditional][/each]`, unbound},
		{`[each path="colors" limit="1"][details][conditional item="." eq="red"]y[/conditional][/details][/each]`, unbound},
		{`[each path="colors" limit="1"][conditional item="." eq="red"][tabs][tab label="A"][conditional item="." eq="red"]y[/conditional][/tab][/tabs][/conditional][/each]`, unbound},
		{`[each path="colors" limit="1"][conditional item="" eq="red"]x[else]y[/conditional][/each]`, empty},
		{`[each path="colors" limit="1"][conditional path="status" eq="active" item2=" " eq2="red"]x[/conditional][/each]`, empty},
	}
	for _, tc := range cases {
		got := html.UnescapeString(Process(context.Background(), tc.src, tasksCtx(), nil, nil))
		assert.Contains(t, got, tc.want, tc.src)
		assert.Contains(t, got, `class="shortcode-error`, tc.src)
		issues := Lint(tc.src, LintOptions{Known: KnownFromBuiltins()})
		issue := findIssue(issues, tc.want)
		if assert.NotNil(t, issue, "%s: %+v", tc.src, issues) {
			assert.Equal(t, SeverityError, issue.Severity)
			assert.Regexp(t, `^item2?=`, tc.src[issue.Start:])
		}
		assert.Len(t, issues, 1, tc.src)
	}
}

// A partial renders against the page's entity, so neither [item] nor item= has an
// element there, and the error says so.
func TestConditionalItemInAPartial(t *testing.T) {
	ctx := WithPartialResolver(context.Background(), func(string) (string, bool) {
		return `[item path="title"][conditional item="done" eq="true"]x[/conditional]`, true
	})
	got := html.UnescapeString(Process(ctx, `[each path="tasks" limit="1"][partial name="row"][/each]`, tasksCtx(), nil, nil))
	assert.Contains(t, got, "item= only works inside [each] or [relations], and not in a [partial] there")
}

func TestConditionalItemLint(t *testing.T) {
	const schema = `{"type":"object","properties":{"status":{"type":"string"},"tasks":{"type":"array"}}}`
	lint := func(src, schema string) []LintIssue {
		return Lint(src, LintOptions{Known: KnownFromBuiltins(), MetaSchema: schema})
	}
	const want = `use item="done" to test the current element`
	for _, src := range []string{
		`[each path="tasks"][conditional path="done" eq="true"]x[/conditional][/each]`,
		`[relations][conditional path="status" eq="a" path2="done" eq2="true"]x[/conditional][/relations]`,
		`[each path="tasks"][conditional path="status" eq="a"][conditional path="status" eq="b"]x[elseif path="done" eq="true"]y[/conditional][/conditional][/each]`,
	} {
		issues := lint(src, schema)
		if assert.Len(t, issues, 1, src) {
			assert.Contains(t, issues[0].Message, want)
			assert.Equal(t, SeverityWarning, issues[0].Severity)
			assert.True(t, strings.HasPrefix(src[issues[0].Start:], "path"), src[issues[0].Start:])
		}
		assert.Empty(t, lint(src, ""), "no schema, no hint: %s", src)
	}
	for _, src := range []string{
		`[each path="tasks"][conditional path="status" eq="true"]x[/conditional][/each]`,
		`[each path="tasks"][conditional item="done" eq="true" item2="." neq2=""][item][else][item path="x"][/conditional][/each]`,
		// No element here, so item= is no answer.
		`[conditional path="done" eq="true"]x[/conditional]`,
		`[each path="tasks"][else][conditional path="done" eq="true"]x[/conditional][/each]`,
		// Another entity's Meta, whose schema is not this one.
		`[using rel="owner"][each path="tasks"][conditional path="done" eq="true"]x[/conditional][/each][/using]`,
	} {
		assert.Empty(t, lint(src, schema), src)
	}
}

// Element values reach the branch's output and are never template source.
func TestConditionalItemValuesAreNeverTemplateSource(t *testing.T) {
	ctx := tasksCtx()
	ctx.Meta = json.RawMessage(`{"secret":"S3CRET","xs":[
		{"v":"[meta path='secret' inline='true']<i>"},
		{"v":"[/conditional][else][meta path='secret' inline='true']"},
		{"v":"\u0000mahitem\u0000"}]}`)
	got := Process(context.Background(), `[each path="xs"][conditional item="v" not-empty="true"][conditional item="v" contains="["][item path="v"][else][item path="v"][/conditional]|[item path="v" raw="true"];[/conditional][/each]`, ctx, nil, nil)
	assert.NotContains(t, got, "S3CRET")
	assert.NotContains(t, got, "\x00")
	assert.Contains(t, got, "[meta path=&#39;secret&#39; inline=&#39;true&#39;]&lt;i&gt;|[meta path='secret' inline='true']<i>;")
	assert.Contains(t, got, "[/conditional][else][meta path=&#39;secret&#39;")

	ctx.UntrustedSource = true
	assert.NotContains(t, Process(context.Background(), `[each path="xs"][conditional item="v" not-empty="true"][item path="v" raw="true"][/conditional][/each]`, ctx, nil, nil), "<i>")
}

// A conditional that reads no element is rendered with the loop body, before
// any element token; one that does is rendered at its place in the splice.
func TestConditionalWithoutElementKeepsItsTiming(t *testing.T) {
	var order []string
	renderer := func(_ string, sc Shortcode, _ MetaShortcodeContext) (string, error) {
		order = append(order, sc.Attrs["n"])
		return sc.Attrs["n"], nil
	}
	src := `[each path="colors" limit="1"]` +
		`[conditional item="." eq="red"][plugin:t:x n="element"][/conditional]` +
		`[conditional path="status" eq="active"][plugin:t:x n="plain"] items[/conditional][/each]`
	assert.Equal(t, "elementplain items", Process(context.Background(), src, tasksCtx(), renderer, nil))
	assert.Equal(t, []string{"plain", "element"}, order)
}

func TestConditionalItemRunsAQueryPerElement(t *testing.T) {
	var queries []string
	exec := func(_ context.Context, query string, _ QueryOptions) (*QueryResult, error) {
		queries = append(queries, query)
		return &QueryResult{Mode: "flat", Items: []QueryResultItem{{}}}, nil
	}
	src := `[each path="colors"][conditional mrql="type = note" gt="0" item2="." eq2="red"][item][/conditional][/each]`
	assert.Equal(t, "red", Process(context.Background(), src, tasksCtx(), nil, exec))
	assert.Len(t, queries, 2)

	unavailable := func(context.Context, string, QueryOptions) (*QueryResult, error) { return nil, ErrQueryUnavailable }
	got := Process(context.Background(), `[each path="colors" limit="1"][conditional mrql="type = note" gt="0" item2="." eq2="red"]x[else]y[/conditional][/each]`, tasksCtx(), nil, unavailable)
	assert.Contains(t, got, "<!--")
	assert.NotContains(t, got, "y[")
	assert.False(t, strings.HasSuffix(got, "y"), got)
}

func TestConditionalItemHonoursDepthAndBudget(t *testing.T) {
	// Nested past the limit it stops with a comment and leaves no sentinel.
	src := "[item]"
	for i := 0; i < maxRecursionDepth+2; i++ {
		src = `[conditional item="." not-empty="true"]` + src + `[/conditional]`
	}
	got := Process(context.Background(), `[each path="colors" limit="1"]`+src+`[/each]`, tasksCtx(), nil, nil)
	assert.Equal(t, shortcodeComment("conditional: maximum nesting depth reached"), got)

	// The deepest one that fits renders.
	src = "[item]"
	for i := 0; i < maxRecursionDepth-1; i++ {
		src = `[conditional item="." not-empty="true"]` + src + `[/conditional]`
	}
	assert.Equal(t, "red", Process(context.Background(), `[each path="colors" limit="1"]`+src+`[/each]`, tasksCtx(), nil, nil))

	ctx := tasksCtx()
	ctx.Meta = json.RawMessage(`{"xs":["` + strings.Repeat("a", 500) + `","` + strings.Repeat("b", 500) + `","` + strings.Repeat("c", 500) + `"]}`)
	reqCtx := WithRenderBudget(context.Background(), RenderBudget{OutputBytes: 1500, ParsedSourceBytes: 1 << 20})
	_, err := ProcessChecked(reqCtx, `[each path="xs"][conditional item="." not-empty="true"][item][/conditional][/each]`, ctx, nil, nil)
	assert.ErrorIs(t, err, ErrRenderBudgetExceeded)

	reqCtx, cancel := context.WithCancel(context.Background())
	calls := 0
	renderer := func(string, Shortcode, MetaShortcodeContext) (string, error) { calls++; cancel(); return "", nil }
	Process(reqCtx, `[each path="colors"][conditional item="." not-empty="true"][plugin:t:x][/conditional][/each]`, tasksCtx(), renderer, nil)
	assert.Equal(t, 1, calls, "a cancelled render stops at the next element")
}

// In a stylesheet the branch is read as CSS: [title] there is a selector.
func TestConditionalItemInsideAStyleElement(t *testing.T) {
	src := `[each path="colors" limit="1"]<style>[conditional item="." eq="red"]a[details]{color:[item]}[/conditional]</style>[/each]`
	assert.Equal(t, `<style>a[details]{color:red}</style>`, Process(context.Background(), src, tasksCtx(), nil, nil))
}
