package shortcodes

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestLintValueFormats(t *testing.T) {
	known := KnownFromBuiltins()
	cases := []struct {
		name, input, want, sev string
	}{
		{"unknown format", `[property path="Name" format="bogus"]`, `[property] format="bogus" is not a known format, so it is ignored`, SeverityWarning},
		{"attr without effect", `[property path="Size" format="grouped" code="EUR"]`, `[property] code= has no effect with format="grouped"`, SeverityWarning},
		{"attr with no format", `[item path="n" unit="ms"]`, `[item] unit= has no effect with no format`, SeverityWarning},
		{"bad enum", `[meta path="n" inline="true" format="duration" style="digital"]`, `style must be one of short, long, clock`, SeverityWarning},
		{"bad duration unit", `[meta path="n" inline="true" format="duration" unit="weeks"]`, `unit must be ms, s, min, h or d for a duration`, SeverityWarning},
		{"bad epoch unit", `[meta path="n" inline="true" format="unix" unit="min"]`, `unit must be s or ms for a timestamp`, SeverityWarning},
		{"bad tz", `[property path="CreatedAt" format="date" tz="Mars/Base"]`, `tz="Mars/Base" is not a known time zone`, SeverityWarning},
		{"local tz", `[property path="CreatedAt" format="date" tz="Local"]`, `tz="Local" is not a known time zone`, SeverityWarning},
		{"bad code", `[meta path="p" inline="true" format="currency" code="EURO"]`, `code must be a three-letter currency code`, SeverityWarning},
		{"bad length", `[property path="Name" format="truncate" length="0"]`, `length must be a whole number from 1 to 1000`, SeverityWarning},
		{"initials max", `[property path="Name" format="initials" max="5"]`, `max must be a whole number from 1 to 4`, SeverityWarning},
		{"relative precision", `[property path="UpdatedAt" format="relative" precision="3"]`, `precision must be a whole number from 1 to 2`, SeverityWarning},
		{"long separator", `[property path="Size" format="grouped" thousands="abcde"]`, `thousands is longer than 4 characters`, SeverityWarning},
		{"plural needs one", `[meta path="n" inline="true" format="plural"]`, `format="plural" needs one=`, SeverityError},
		{"mrql value unknown", `[mrql query="type = note" value="count" format="bogus"]`, `[mrql] format="bogus" is not a known format`, SeverityWarning},
		{"calc text attr", `[calc expr="1" format="grouped" one="x"]`, `[calc] one= has no effect with format="grouped"`, SeverityWarning},
		{"calc attr no effect", `[calc expr="1" format="percent" symbol="$"]`, `[calc] symbol= has no effect with format="percent"`, SeverityWarning},
		{"meta not inline", `[meta path="n" format="truncate" ellipsis=""]`, `[meta] has ellipsis= without inline="true"`, SeverityWarning},
	}
	for _, c := range cases {
		issues := Lint(c.input, LintOptions{Known: known})
		is := findIssue(issues, c.want)
		if is == nil {
			t.Errorf("%s: no issue containing %q in %v", c.name, c.want, issues)
			continue
		}
		if is.Severity != c.sev {
			t.Errorf("%s: severity %s, want %s", c.name, is.Severity, c.sev)
		}
	}
}

func TestLintValueFormatsQuiet(t *testing.T) {
	known := KnownFromBuiltins()
	for _, src := range []string{
		`[property path="Size" format="currency" code="EUR" position="after" decimals="0"]`,
		`[meta path="ts" inline="true" format="unix" unit="ms" tz="Europe/Berlin" layout="Jan 2"]`,
		`[meta path="n" inline="true" format="duration" unit="min" style="long" precision="3"]`,
		`[each path="xs"][item path="n" format="plural" one="photo" zero="none"][/each]`,
		`[mrql query="type = note" format="list"]`,
		`[mrql query="type = note" format="compact" limit="5"]`,
		`[mrql query="type = note" value="count" format="compact" decimals="0"]`,
		`[calc expr="1" format="currency" code="EUR" decimals="0"]`,
		`[calc expr="1" format="grouped" thousands="." point=","]`,
		`[property path="CreatedAt" format="datetime" tz="UTC"]`,
		`[property path="Tags" format="list" sep=" / " last=" & " max="3" more="others"]`,
		`[property path="Name" format="truncate" length="20" ellipsis=""]`,
		`[meta path="n" format="date"]`, // existing warning only, below
		`[each path="xs"][item index="true" format="ordinal"][/each]`,
	} {
		for _, is := range Lint(src, LintOptions{Known: known}) {
			if strings.Contains(is.Message, "inline") && strings.HasPrefix(src, `[meta path="n" format`) {
				continue
			}
			t.Errorf("%s: unexpected %s %q", src, is.Severity, is.Message)
		}
	}
}

func TestBuiltinDocsAdvertiseFormatAttrs(t *testing.T) {
	attrsOf := func(name string) (names []string, format DocAttr) {
		for _, d := range BuiltinDocs() {
			if d.Name != name {
				continue
			}
			for _, a := range d.Attrs {
				names = append(names, a.Name)
				if a.Name == "format" {
					format = a
				}
				assert.False(t, a.Required && valueFormatAttrs[a.Name].Name != "", "%s.%s must not be required", name, a.Name)
			}
		}
		sort.Strings(names)
		return names, format
	}
	all := make([]string, 0, len(valueFormatAttrs))
	for n := range valueFormatAttrs {
		all = append(all, n)
	}
	for _, sc := range []string{"property", "meta", "item", "mrql"} {
		names, format := attrsOf(sc)
		for _, a := range all {
			assert.Contains(t, names, a, "%s lacks %s", sc, a)
		}
		if sc == "mrql" {
			assert.Equal(t, []string{"table", "list", "compact", "custom"}, format.Enum)
		} else {
			assert.Equal(t, valueFormatNames(false), format.Enum, sc)
		}
	}
	names, format := attrsOf("calc")
	for _, text := range []string{"yes", "no", "length", "ellipsis", "max", "www", "sep", "last", "more"} {
		assert.NotContains(t, names, text, "calc advertises text attribute %s", text)
	}
	assert.Contains(t, names, "code")
	assert.Contains(t, format.Enum, "currency")
	assert.NotContains(t, format.Enum, "upper")
}

func TestCalcFormatsEscapeAndDistrustText(t *testing.T) {
	ctx := MetaShortcodeContext{EntityType: "note", EntityID: 1, Meta: json.RawMessage(`{"n":3}`)}
	got := Process(context.Background(), `[calc expr="meta.n" format="currency" symbol="<b>"]`, ctx, nil, nil)
	assert.Equal(t, "&lt;b&gt;3.00", got)
	got = Process(context.Background(), `[calc expr="meta.n" format="plural" one="<i>"]`, ctx, nil, nil)
	assert.Equal(t, "3 &lt;i&gt;s", got)

	ctx.UntrustedSource = true
	got = Process(context.Background(), `<a href="[calc expr='1' format='currency' symbol='javascript:alert(1)//']">x</a>`, ctx, nil, nil)
	assert.Equal(t, `<a href="$1.00">x</a>`, got)
	got = Process(context.Background(), `[calc expr="meta.n" format="plural" one="photo"]`, ctx, nil, nil)
	assert.Equal(t, "3", got, "untrusted plural ignores one=")
}

func TestCalcNewFormats(t *testing.T) {
	ctx := MetaShortcodeContext{EntityType: "note", EntityID: 1, Meta: json.RawMessage(`{"secs":5400,"n":0.5}`)}
	cases := map[string]string{
		`[calc expr="meta.secs" format="duration"]`:                "1h 30m",
		`[calc expr="meta.secs * 1000" format="compact"]`:          "5.4M",
		`[calc expr="meta.secs / 2" format="currency" code="EUR"]`: "€2,700.00",
		`[calc expr="meta.n" format="ordinal" default="n/a"]`:      "n/a",
		`[calc expr="meta.secs" format="grouped"]`:                 "5,400",
		`[calc expr="meta.secs" format="grouped" thousands="."]`:   "5.400",
		`[calc expr="meta.n" format="percent"]`:                    "50%",
		`[calc expr="meta.secs" format="bogus"]`:                   "calc",
	}
	for src, want := range cases {
		assert.Contains(t, Process(context.Background(), src, ctx, nil, nil), want, src)
	}
}

type descEntity struct {
	Name        string
	Description string
}

func TestPropertyFormatStripsDescriptionCommentsFirst(t *testing.T) {
	ctx := MetaShortcodeContext{EntityType: "note", EntityID: 1, Entity: descEntity{Description: "visible [comment]secret[/comment] text"}}
	got := Process(context.Background(), `[property path="Description" format="upper"]`, ctx, nil, nil)
	assert.NotContains(t, strings.ToLower(got), "secret")
	assert.Contains(t, got, "VISIBLE")

	ctx.Entity = descEntity{Description: "visible [comment]secret never closed"}
	got = Process(context.Background(), `[property path="Description" format="truncate" length="30"]`, ctx, nil, nil)
	assert.NotContains(t, got, "secret")

	ctx.Entity = descEntity{Description: "[comment]only hidden[/comment]"}
	got = Process(context.Background(), `[property path="Description" format="upper" default="none"]`, ctx, nil, nil)
	assert.Equal(t, "none", got)
}

func TestTextFormatsBounded(t *testing.T) {
	big := strings.Repeat("a", maxTextFormatBytes+1)
	assert.Equal(t, big, metaInline(t, big, `format="upper"`))
	many := make([]any, 150)
	for i := range many {
		many[i] = i
	}
	got := metaInline(t, many, `format="list"`)
	assert.True(t, strings.HasSuffix(got, ", 50 more"), got)
}

func TestZoneNamePolicy(t *testing.T) {
	for _, bad := range []string{"Local", "Europe//Berlin", "../etc/passwd", "Europe/../Berlin", "/Europe/Berlin", "", strings.Repeat("A", 65)} {
		_, ok, _ := loadZone(bad, nil)
		assert.False(t, ok, bad)
	}
	for _, good := range []string{"UTC", "Europe/Berlin", "America/Argentina/Buenos_Aires", "Etc/GMT+5"} {
		_, ok, _ := loadZone(good, nil)
		assert.True(t, ok, good)
	}
}

// The Alpine image has no zoneinfo, so tz= works there only if the binary
// embeds it.
func TestServerEmbedsTZData(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go list")
	}
	out, err := exec.Command("go", "list", "-deps", "mahresources").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	assert.Contains(t, strings.Fields(string(out)), "time/tzdata")
}

func TestRelativeUsesOneClockPerRender(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{"a": "2026-02-27T11:59:20Z", "b": "2026-02-27T11:59:20Z"})
	ctx := MetaShortcodeContext{EntityType: "note", EntityID: 1, Meta: raw}
	got := Process(WithRenderTime(context.Background(), testNow), `[meta path="a" inline="true" format="relative"]|[meta path="b" inline="true" format="relative"]`, ctx, nil, nil)
	assert.Equal(t, "just now|just now", got)
}

func TestZoneLookupsBoundedPerPass(t *testing.T) {
	calls := 0
	old := zoneLoader
	zoneLoader = func(name string) (*time.Location, error) {
		calls++
		return nil, errors.New("no such zone")
	}
	t.Cleanup(func() { zoneLoader = old })
	pass := &zoneLookups{}
	for i := 0; i < 40; i++ {
		name := "Nowhere/Zone" + strings.Repeat("x", i%20+1)
		loadZone(name, pass)
		loadZone(name, pass)
	}
	assert.Equal(t, zoneLookupsPerPass, calls)

	var src strings.Builder
	for i := 0; i < 20; i++ {
		src.WriteString(`[property path="CreatedAt" format="date" tz="Nowhere/Z` + strings.Repeat("y", i+1) + `"]`)
	}
	calls = 0
	issues := Lint(src.String(), LintOptions{Known: KnownFromBuiltins()})
	assert.Equal(t, zoneLookupsPerPass, calls)
	assert.NotNil(t, findIssue(issues, "was not checked"))
}

func TestProtectedTextIsLeftAlone(t *testing.T) {
	alias := "https://placeholder.invalid/r1-url-1"
	reqCtx := WithProtectedText(context.Background(), func(s string) bool { return strings.Contains(s, alias) })
	raw, _ := json.Marshal(map[string]any{"u": alias, "v": "https://www.example.com/x", "l": []any{alias, "b"}})
	ctx := MetaShortcodeContext{EntityType: "note", EntityID: 1, Meta: raw}
	got := Process(reqCtx, `[meta path="u" inline="true" format="host"]|[meta path="u" inline="true" format="upper"]|[meta path="v" inline="true" format="host"]|[meta path="l" inline="true" format="list"]`, ctx, nil, nil)
	assert.Equal(t, alias+"|"+alias+"|example.com|"+alias+", b", got)
}

func TestAggregateTimeSpellingOnlyForMRQLAndNewFormats(t *testing.T) {
	const agg = "2024-01-02 03:04:05.0000006-07:00"
	assert.Equal(t, agg, metaInline(t, agg, `format="date"`), "legacy [meta] output unchanged")
	assert.Equal(t, "2024-01-02", formatScalarValue(agg, formatSpec{Format: "date", Aggregate: true}))
	exec := func(context.Context, string, QueryOptions) (*QueryResult, error) {
		return &QueryResult{Mode: "aggregated", Rows: []map[string]any{{"first": agg}}}, nil
	}
	ctx := MetaShortcodeContext{EntityType: "note", EntityID: 1}
	assert.Equal(t, "2024-01-02", Process(context.Background(), `[mrql query="x" value="first" format="date"]`, ctx, nil, exec))
}

func TestCalcFreeTextIsPlacementLinted(t *testing.T) {
	issues := Lint(`<a href="[calc expr='1' format='currency' symbol='$']">x</a>`, LintOptions{Known: KnownFromBuiltins()})
	assert.NotEmpty(t, issues)
	assert.Empty(t, Lint(`<div style="width: [calc expr='1' format='number']%">x</div>`, LintOptions{Known: KnownFromBuiltins()}))
}

func TestTZOnlyWhereActive(t *testing.T) {
	e := formatEntity{CreatedAt: time.Date(2026, 2, 26, 12, 0, 0, 0, time.UTC)}
	ctx := MetaShortcodeContext{EntityType: "group", EntityID: 1, Entity: e}
	assert.Equal(t, "2026-02-26T12:00:00Z", Process(context.Background(), `[property path="CreatedAt" tz="Asia/Tokyo"]`, ctx, nil, nil))
	assert.Equal(t, "21:00", Process(context.Background(), `[property path="CreatedAt" layout="15:04" tz="Asia/Tokyo"]`, ctx, nil, nil))
}

func TestRelationsGroupDescriptionCommentsStrippedBeforeFormat(t *testing.T) {
	f := &fakeRelations{entries: []GroupRelationEntry{{Direction: "out", Type: "T", GroupID: 12, GroupName: "G",
		GroupDescription: "shown [comment]hidden[/comment] text"}}}
	got := renderRelations(t, f, `[relations]<i>[item path="GroupDescription" format="upper"]</i>[/relations]`, relationsGroup(7))
	assert.NotContains(t, got, "HIDDEN")
	assert.Contains(t, got, "<i>SHOWN  TEXT</i>")

	// An [each] element's own GroupDescription key is data, not a relation
	// Description: nothing is stripped.
	elem := map[string]any{"GroupDescription": "shown [comment]sample[/comment] text"}
	sc := Shortcode{Name: "item", Attrs: map[string]string{"path": "GroupDescription", "format": "upper", "raw": "true"}}
	assert.Equal(t, "SHOWN [COMMENT]SAMPLE[/COMMENT] TEXT", renderItemValue(sc, elem, 1))
}

func TestCalcPlacementLintFollowsTheFormat(t *testing.T) {
	known := KnownFromBuiltins()
	assert.Empty(t, Lint(`<div style="width: [calc expr='1' format='percent']">x</div>`, LintOptions{Known: known}))
	assert.NotEmpty(t, Lint(`<div style="width: [calc expr='1' format='duration']">x</div>`, LintOptions{Known: known}))
}
