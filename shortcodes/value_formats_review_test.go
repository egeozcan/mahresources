package shortcodes

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"mahresources/models"

	"github.com/stretchr/testify/assert"
)

// Round-1 code review cases (pi, 2026-12-06).

func TestUnknownFormatKeepsLegacyLayout(t *testing.T) {
	e := formatEntity{CreatedAt: time.Date(2026, 2, 27, 12, 0, 0, 0, time.UTC)}
	ctx := MetaShortcodeContext{EntityType: "group", EntityID: 1, Entity: e}
	assert.Equal(t, "2026", Process(context.Background(), `[property path="CreatedAt" format="custom" layout="2006"]`, ctx, nil, nil))
}

func TestLintDoesNotTrimTheFormatName(t *testing.T) {
	got := lintMessages(`[meta path="v" inline="true" format=" grouped "]`, LintOptions{Known: KnownFromBuiltins()})
	assert.Contains(t, got, "not a known format")
	assert.Equal(t, "1200", metaInline(t, 1200, `format=" grouped "`))
}

func TestItemIndexFormatHonorsDefaultAndRaw(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{"rows": []any{"a"}})
	ctx := MetaShortcodeContext{EntityType: "note", EntityID: 1, Meta: raw}
	got := Process(context.Background(), `[each path="rows"][item index="true" format="initials" default="n/a"][/each]`, ctx, nil, nil)
	assert.Equal(t, "n/a", got)
	got = Process(context.Background(), `[each path="rows"][item index="true" format="currency" symbol="<b>" raw="true"][/each]`, ctx, nil, nil)
	assert.Equal(t, "<b>1.00", got)
}

func TestUnixKeepsFractionAndYear9999(t *testing.T) {
	assert.Equal(t, "20.000000001", metaInline(t, "1700000000.000000001", `format="unix" layout="05.000000000"`))
	assert.Equal(t, "9999-12-31T23:59:59.5Z", metaInline(t, "253402300799.5", `format="unix" layout="2006-01-02T15:04:05.9Z07:00"`))
	assert.Equal(t, "253402300800", metaInline(t, "253402300800", `format="unix"`))
}

func TestRelativeCarryDoesNotRoundBack(t *testing.T) {
	ago := testNow.Add(-(29*24 + 18) * time.Hour).Format(time.RFC3339)
	assert.Equal(t, "1 month ago", metaInline(t, ago, `format="relative" precision="2"`))
	// 65 days at precision 2: 2 months and 5 days rounds to 1 week.
	ago = testNow.Add(-65 * 24 * time.Hour).Format(time.RFC3339)
	assert.Equal(t, "2 months 1 week ago", metaInline(t, ago, `format="relative" precision="2"`))
}

func TestRoundingIsExact(t *testing.T) {
	assert.Equal(t, "501ms", metaInline(t, "0.5005", `format="duration"`))
	// One nanosecond under 1.5 elapsed years.
	ago := testNow.Add(-547*24*time.Hour - 12*time.Hour + time.Nanosecond).Format(time.RFC3339Nano)
	assert.Equal(t, "1 year ago", metaInline(t, ago, `format="relative"`))
}

func TestPercentChecksTheExactResult(t *testing.T) {
	assert.Equal(t, "999999999999999999900%", metaInline(t, "9999999999999999999", `format="percent"`))
}

func TestPluralChoosesByValue(t *testing.T) {
	assert.Equal(t, "1.00 photo", metaInline(t, "1.00", `format="plural" one="photo"`))
	assert.Equal(t, "No photos", metaInline(t, "0.00", `format="plural" one="photo" zero="No photos"`))
	assert.Equal(t, "2", metaInline(t, 2, `format="plural" one=" " other="photos"`))
}

func TestCurrencyCodeMustBeThreeLetters(t *testing.T) {
	ctx := calcMeta(t, map[string]any{})
	assert.Equal(t, "$5.00", RenderCalcShortcode(calcSC("expr", "5", "format", "currency", "code", "EURO"), ctx))
	assert.Equal(t, "$5.00", metaInline(t, 5, `format="currency" code="<b>"`))
	assert.Equal(t, "XYZ 5.00", metaInline(t, 5, `format="currency" code="xyz"`))
}

func TestCalcDecimalsReachTheNewFormats(t *testing.T) {
	ctx := calcMeta(t, map[string]any{})
	assert.Equal(t, "$5.000", RenderCalcShortcode(calcSC("expr", "5", "format", "currency", "decimals", "00003"), ctx))
}

func TestTruncateNeverEndsOnAJoiner(t *testing.T) {
	assert.Equal(t, "ab…", metaInline(t, "ab👩\u200d💻cd", `format="truncate" length="4"`))
}

func TestTitleSkipsLeadingPunctuation(t *testing.T) {
	assert.Equal(t, `"Ada Lovelace`, metaInline(t, `"ada lovelace`, `format="title"`))
	assert.Equal(t, "3rd Floor", metaInline(t, "3rd floor", `format="title"`))
}

func TestListCapMeasuresTheJoin(t *testing.T) {
	k := strings.Repeat("x", 1024)
	sixteen := make([]any, 16)
	for i := range sixteen {
		sixteen[i] = k
	}
	assert.Equal(t, "", metaInline(t, sixteen, `format="list" sep="" last=" and "`))
	fits := append(append([]any{}, sixteen[:15]...), strings.Repeat("y", 994))
	got := metaInline(t, fits, `format="list" sep="zz" last=""`)
	assert.Equal(t, 15*1024+994+14*2, len(got))
}

func TestNewParsingCapsTheRawInput(t *testing.T) {
	assert.Equal(t, strings.Repeat(" ", 65)+"1990-02-28", metaInline(t, strings.Repeat(" ", 65)+"1990-02-28", `format="age"`))
	pad := strings.Repeat(" ", 64<<10)
	assert.Equal(t, pad+"true", metaInline(t, pad+"true", `format="yesno"`))
}

// Round-2 code review cases (pi, 2026-12-06).

func TestCarryAcrossEveryShownUnit(t *testing.T) {
	assert.Equal(t, "2h", metaInline(t, 7199.6, `format="duration"`))
	ago := time.Date(2026, 2, 27, 10, 0, 29, 0, time.UTC).Format(time.RFC3339)
	assert.Equal(t, "2 hours ago", metaInline(t, ago, `format="relative" precision="2"`))
	assert.Equal(t, "1d", metaInline(t, 86399.9, `format="duration"`))
	assert.Equal(t, "1h 30m", metaInline(t, 5400, `format="duration"`))
}

func TestUnixMillisecondsRoundToMilliseconds(t *testing.T) {
	assert.Equal(t, "1970-01-01 00:01", metaInline(t, 59999.5, `format="unix" unit="ms"`))
}

func TestOversizedOptionIsRejectedBeforeScanning(t *testing.T) {
	assert.Equal(t, "$5.00", metaInline(t, 5, `format="currency" code="`+strings.Repeat("a", 8<<10)+`"`))
	s := formatSpec{Attrs: map[string]string{"code": strings.Repeat(" ", 8<<10) + "EUR"}}
	assert.Equal(t, "", s.attr("code"))
}

func TestItemIndexKeepsLegacyFormats(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{"rows": []any{"a"}})
	ctx := MetaShortcodeContext{EntityType: "note", EntityID: 1, Meta: raw}
	assert.Equal(t, "1", Process(context.Background(), `[each path="rows"][item index="true" format="filesize"][/each]`, ctx, nil, nil))
	got := lintMessages(`[each path="rows"][item index="true" unit="s" layout="05"][/each]`, LintOptions{Known: KnownFromBuiltins()})
	assert.Contains(t, got, "no effect")
}

func TestItemIndexFormatIsObserved(t *testing.T) {
	var seen []string
	reqCtx := WithScalarFormatObserver(context.Background(), func(s string) { seen = append(seen, s) })
	raw, _ := json.Marshal(map[string]any{"rows": []any{"a"}})
	ctx := MetaShortcodeContext{EntityType: "note", EntityID: 1, Meta: raw}
	Process(reqCtx, `[each path="rows"][item index="true" format="pad" width="4"][/each]`, ctx, nil, nil)
	assert.Equal(t, []string{"0001"}, seen)
}

func TestCalcFilesizeIsTextForPlacementLint(t *testing.T) {
	got := lintMessages(`<span data-size=[calc expr="2048" format="filesize"]>x</span>`, LintOptions{Known: KnownFromBuiltins()})
	assert.NotEmpty(t, got)
}

func TestTruncateHalfIsNotFloored(t *testing.T) {
	assert.Equal(t, "ab cd…", metaInline(t, "ab cdef", `format="truncate" length="5"`))
	// 👩 and its ZWJ are one grapheme cluster (UAX #29); the source ends it
	// there, so the cut keeps it whole.
	assert.Equal(t, "ab👩\u200d…", metaInline(t, "ab👩\u200d cd", `format="truncate" length="4"`))
}

func TestCompactKeepsRequestedDecimals(t *testing.T) {
	assert.Equal(t, "1.20K", metaInline(t, 1200, `format="compact" decimals="2"`))
	assert.Equal(t, "1.2K", metaInline(t, 1200, `format="compact"`))
	ctx := calcMeta(t, map[string]any{})
	assert.Equal(t, "1.20K", RenderCalcShortcode(calcSC("expr", "1200", "format", "compact", "decimals", "2"), ctx))
}

func TestCalcLintTrimsTheFormatLikeCalc(t *testing.T) {
	got := lintMessages(`[calc expr="1" format=" plural "]`, LintOptions{Known: KnownFromBuiltins()})
	assert.Contains(t, got, "needs one=")
}

func TestPluralWithoutOneIgnoresZero(t *testing.T) {
	assert.Equal(t, "0", metaInline(t, 0, `format="plural" one=" " zero="No photos"`))
}

func TestCurrencyCodeCheckedBeforeUppercasing(t *testing.T) {
	assert.Equal(t, "$5.00", metaInline(t, 5, `format="currency" code="ıNR"`))
}

func TestCalcFilesizeMinInt(t *testing.T) {
	ctx := calcMeta(t, map[string]any{"n": json.Number("-9223372036854775808")})
	assert.Equal(t, "-8.0 EB", RenderCalcShortcode(calcSC("expr", "meta.n", "format", "filesize", "default", "missing"), ctx))
}

func TestClockDurationLintsPrecision(t *testing.T) {
	got := lintMessages(`[calc expr="5400" format="duration" style="clock" precision="1"]`, LintOptions{Known: KnownFromBuiltins()})
	assert.Contains(t, got, "precision= has no effect")
}

func TestCalcFormatEnumHasNoDuplicates(t *testing.T) {
	for _, d := range BuiltinDocs() {
		if d.Name != "calc" {
			continue
		}
		for _, a := range d.Attrs {
			if a.Name == "format" {
				seen := map[string]bool{}
				for _, v := range a.Enum {
					assert.False(t, seen[v], "duplicate %s", v)
					seen[v] = true
				}
			}
		}
	}
}

// Round-3 code review cases (pi, 2026-12-06).

func TestCalcDecimalsReachTheFormatWithManyAttributes(t *testing.T) {
	attrs := map[string]string{"expr": "1.5", "format": "currency", "decimals": "00003"}
	for i := 0; i < 50; i++ {
		attrs[fmt.Sprintf("x%d", i)] = "y"
	}
	ctx := calcMeta(t, map[string]any{})
	assert.Equal(t, "$1.500", RenderCalcShortcode(Shortcode{Name: "calc", Attrs: attrs}, ctx))
}

func TestLowerDoesNotHideVisibleDescriptionText(t *testing.T) {
	type described struct{ Description string }
	ctx := MetaShortcodeContext{EntityType: "group", EntityID: 1, Entity: described{Description: "Shown [COMMENT]Visible[/COMMENT] Tail [comment]gone[/comment]"}}
	got := Process(context.Background(), `[property path="Description" format="lower" raw="true"]`, ctx, nil, nil)
	assert.Equal(t, "shown [comment]visible[/comment] tail ", got)
}

func TestInvalidEpochUnitLeavesTheNumber(t *testing.T) {
	assert.Equal(t, "2048", metaInline(t, 2048, `format="filesize" layout="2006" unit="min"`))
}

func TestTimeCapAppliesWithNewOptions(t *testing.T) {
	long := "2024-12-06T14:03:00." + strings.Repeat("0", 50) + "Z"
	assert.Equal(t, long, metaInline(t, long, `format="time" tz="America/New_York"`))
	assert.Equal(t, "14:03", metaInline(t, long, `format="time"`)) // legacy, no new option
}

func TestCaseFormatsReadATypedTime(t *testing.T) {
	e := formatEntity{CreatedAt: time.Date(2026, 2, 27, 12, 0, 0, 0, time.UTC)}
	ctx := MetaShortcodeContext{EntityType: "group", EntityID: 1, Entity: e}
	assert.Equal(t, "2026-02-27t12:00:00z", Process(context.Background(), `[property path="CreatedAt" format="lower"]`, ctx, nil, nil))
}

func TestLintReadsOptionsLikeTheRenderer(t *testing.T) {
	known := LintOptions{Known: KnownFromBuiltins()}
	got := lintMessages(`[meta path="v" inline="true" format="duration" style="`+strings.Repeat(" ", 257)+`clock" precision="1"]`, known)
	assert.NotContains(t, got, "precision= has no effect")
	assert.Equal(t, "2h", metaInline(t, 5400, `format="duration" style="`+strings.Repeat(" ", 257)+`clock" precision="1"`))
	got = lintMessages(`[calc expr="2048" format="filesize" layout="2006" unit="s" tz="UTC"]`, known)
	assert.Contains(t, got, "unit= has no effect")
	assert.Contains(t, got, "tz= has no effect")
}

// Round-4 code review cases (pi, 2026-12-06).

func TestCalcNewFormatIgnoresBadDecimals(t *testing.T) {
	ctx := calcMeta(t, map[string]any{})
	assert.Equal(t, "$5.00", RenderCalcShortcode(calcSC("expr", "5", "format", "currency", "decimals", "oops"), ctx))
	assert.True(t, isCalcMarker(RenderCalcShortcode(calcSC("expr", "5", "format", "grouped", "decimals", "oops"), ctx)))
	got := lintMessages(`[calc expr="5" format="currency" decimals="oops"]`, LintOptions{Known: KnownFromBuiltins()})
	assert.NotContains(t, got, "error:")
	assert.Contains(t, got, "decimals")
}

func TestZeroPaddedOptionIsAccepted(t *testing.T) {
	assert.Equal(t, "1.50", metaInline(t, 1.5, `format="number" decimals="00002"`))
	got := lintMessages(`[meta path="n" inline="true" format="number" decimals="00002"]`, LintOptions{Known: KnownFromBuiltins()})
	assert.Empty(t, got)
}

func TestLintFlagsOversizedOptions(t *testing.T) {
	got := lintMessages(`[meta path="v" inline="true" format="unix" unit="`+strings.Repeat(" ", 255)+`ms"]`, LintOptions{Known: KnownFromBuiltins()})
	assert.Contains(t, got, "longer than")
}

func TestCalcPadDefaultIsTextForPlacementLint(t *testing.T) {
	got := lintMessages(`<span data-value=[calc expr="1.5" format="pad" default="not available"]>x</span>`, LintOptions{Known: KnownFromBuiltins()})
	assert.NotEmpty(t, got)
	assert.Empty(t, lintMessages(`<span data-value=[calc expr="1.5" format="pad" default="0"]>x</span>`, LintOptions{Known: KnownFromBuiltins()}))
}

type namedEmbed struct{ Name string }
type rowWithNilEmbed struct{ *namedEmbed }
type listCarrier struct{ Rows []rowWithNilEmbed }

func TestListNilEmbeddedNameDoesNotPanic(t *testing.T) {
	ctx := MetaShortcodeContext{EntityType: "group", EntityID: 1, Entity: listCarrier{Rows: []rowWithNilEmbed{{}}}}
	assert.Equal(t, "none", Process(context.Background(), `[property path="Rows" format="list" default="none"]`, ctx, nil, nil))
}

func TestBuiltinDocsCopiesAreIndependent(t *testing.T) {
	a := BuiltinDocs()
	a[0].Attrs[0].Name = "changed"
	if len(a[0].Attrs[0].Enum) > 0 {
		a[0].Attrs[0].Enum[0] = "changed"
	}
	b := BuiltinDocs()
	assert.NotEqual(t, "changed", b[0].Attrs[0].Name)
	if len(b[0].Attrs[0].Enum) > 0 {
		assert.NotEqual(t, "changed", b[0].Attrs[0].Enum[0])
	}
}

// Round 5: the 256-byte option cap holds for [calc] decimals= too.
func TestCalcNewFormatOversizedDecimalsIsIgnored(t *testing.T) {
	ctx := calcMeta(t, map[string]any{})
	padded := strings.Repeat(" ", 256) + "3"
	assert.Equal(t, "$5.00", RenderCalcShortcode(calcSC("expr", "5", "format", "currency", "decimals", padded), ctx))
	got := lintMessages(`[calc expr="5" format="currency" decimals="`+padded+`"]`, LintOptions{Known: KnownFromBuiltins()})
	assert.Contains(t, got, "decimals")
}

// Round 5: the fallback is emitted untrimmed, so a trailing space is text.
func TestCalcPadDefaultWithSpaceIsText(t *testing.T) {
	got := lintMessages(`<span data-value=[calc expr="1.5" format="pad" default="0 "]>x</span>`, LintOptions{Known: KnownFromBuiltins()})
	assert.NotEmpty(t, got)
}

// Round 5: an oversized one= is dropped at render, so plural still lacks it.
func TestPluralOversizedOneNeedsOne(t *testing.T) {
	got := lintMessages(`[meta path="v" inline="true" format="plural" one="`+strings.Repeat("a", 257)+`"]`, LintOptions{Known: KnownFromBuiltins()})
	assert.Contains(t, got, "needs one=")
}

// Round 5 docs: default= covers a result the format cannot show.
func TestCalcDefaultCoversUnshowableResult(t *testing.T) {
	ctx := calcMeta(t, map[string]any{})
	assert.Equal(t, "n/a", RenderCalcShortcode(calcSC("expr", "1.5", "format", "pad", "default", "n/a"), ctx))
	assert.Equal(t, "n/a", RenderCalcShortcode(calcSC("expr", "99999999999 * 99999999999", "format", "unix", "default", "n/a"), ctx))
}

// Round 6.

func TestDurationBlankUnitLintsLikeRender(t *testing.T) {
	assert.Equal(t, "1h 30m", metaInline(t, 5400, `format="duration" unit=""`))
	assert.Empty(t, lintMessages(`[meta path="v" inline="true" format="duration" unit=""]`, LintOptions{Known: KnownFromBuiltins()}))
	assert.Empty(t, lintMessages(`[meta path="v" inline="true" format="unix" unit=" "]`, LintOptions{Known: KnownFromBuiltins()}))
}

func TestTruncateHalfCountsKeptText(t *testing.T) {
	assert.Equal(t, "ab    c…", metaInline(t, "ab    cdxyz", `format="truncate" length="7"`))
	assert.Equal(t, "The quick brown fox…", metaInline(t, "The quick brown fox jumps over", `format="truncate" length="20"`))
}

func TestGroupedWithoutSeparatorIsNumericForPlacementLint(t *testing.T) {
	assert.Empty(t, lintMessages(`<div style="width: [calc expr='2000' format='grouped' thousands='none']px">x</div>`, LintOptions{Known: KnownFromBuiltins()}))
	assert.NotEmpty(t, lintMessages(`<div style="width: [calc expr='2000' format='grouped' thousands=' ']px">x</div>`, LintOptions{Known: KnownFromBuiltins()}))
}

type typedNumbers struct {
	Ptr    uintptr
	Bytes  [2]uint8
	Big    int64
	Max    uint64
	Single float32
	Tags   []*models.Tag
}

func TestTypedInputShapes(t *testing.T) {
	e := typedNumbers{Ptr: 1200, Bytes: [2]uint8{1, 2}, Big: 1<<53 + 1, Max: math.MaxUint64, Single: 1.1,
		Tags: []*models.Tag{{Name: "red"}, nil, {Name: "blue"}}}
	ctx := MetaShortcodeContext{EntityType: "group", EntityID: 1, Entity: e}
	run := func(sc string) string { return Process(context.Background(), sc, ctx, nil, nil) }
	assert.Equal(t, "1,200", run(`[property path="Ptr" format="grouped"]`))
	assert.Equal(t, "1, 2", run(`[property path="Bytes" format="list"]`))
	assert.Equal(t, "9,007,199,254,740,993", run(`[property path="Big" format="grouped"]`))
	assert.Equal(t, "18,446,744,073,709,551,615", run(`[property path="Max" format="grouped"]`))
	assert.Equal(t, "1.1", run(`[property path="Single" format="number"]`))
	assert.Equal(t, "red, blue", run(`[property path="Tags" format="list"]`))
}

func TestDurationZeroPerStyle(t *testing.T) {
	assert.Equal(t, "0ms", metaInline(t, 0, `format="duration"`))
	assert.Equal(t, "0 milliseconds", metaInline(t, 0, `format="duration" style="long"`))
	assert.Equal(t, "0:00", metaInline(t, 0, `format="duration" style="clock"`))
}

// Round 7.

func TestMrqlLayoutModeFlagsValueOptions(t *testing.T) {
	got := lintMessages(`[mrql query="type = note" format="table" code="EUR"]`, LintOptions{Known: KnownFromBuiltins()})
	assert.Contains(t, got, "code= has no effect without value=")
}

func TestTzKeepsADateOnlyString(t *testing.T) {
	assert.Equal(t, "2024-12-06", metaInline(t, "2024-12-06", `format="date" tz="America/New_York"`))
	assert.Equal(t, "Dec 6, 2024", metaInline(t, "2024-12-06", `layout="Jan 2, 2006" tz="America/New_York"`))
	assert.Equal(t, "2024-12-05", metaInline(t, "2024-12-06T03:00:00Z", `format="date" tz="America/New_York"`))
}

func TestTruncateKeepsAChilluEndingInZWJ(t *testing.T) {
	assert.Equal(t, "അവന്\u200d…", metaInline(t, "അവന്\u200d എത്തിയിരുന്നു", `format="truncate" length="5"`))
	// An emoji sequence cut after its joiner still drops the dangling part.
	assert.Equal(t, "ab…", metaInline(t, "ab 👨\u200d👩\u200d👧 family", `format="truncate" length="4"`))
}

func TestEpochLayoutIsBounded(t *testing.T) {
	long := strings.Repeat("3", 4096)
	assert.Equal(t, "1970-01-01 12:00", metaInline(t, 43200, `format="unix" layout="`+long+`"`))
	assert.Equal(t, "1970-01-01", metaInline(t, 43200, `format="date" unit="s" layout="`+long+`"`))
	got := lintMessages(`[meta path="v" inline="true" format="unix" layout="`+long+`"]`, LintOptions{Known: KnownFromBuiltins()})
	assert.Contains(t, got, "layout= is longer than")
}

func TestGroupedEmptyPointIsNumeric(t *testing.T) {
	assert.Empty(t, lintMessages(`<div style="width: [calc expr='1.2' format='grouped' thousands='none' point='']px">x</div>`, LintOptions{Known: KnownFromBuiltins()}))
}

func TestUnknownFormatStillFlagsInactiveOptions(t *testing.T) {
	got := lintMessages(`[property path="CreatedAt" format="bogus" layout="2006" code="EUR"]`, LintOptions{Known: KnownFromBuiltins()})
	assert.Contains(t, got, "code= has no effect")
}

type uintptrCarrier struct {
	P    uintptr
	List []uintptr
}

func TestUintptrIsAScalarText(t *testing.T) {
	ctx := MetaShortcodeContext{EntityType: "group", EntityID: 1, Entity: uintptrCarrier{P: 1200, List: []uintptr{1, 2}}}
	run := func(sc string) string { return Process(context.Background(), sc, ctx, nil, nil) }
	assert.Equal(t, "1…", run(`[property path="P" format="truncate" length="1"]`))
	assert.Equal(t, "1, 2", run(`[property path="List" format="list" default="none"]`))
}

func TestOutOfRangeWidthAndLengthUseDefaults(t *testing.T) {
	assert.Equal(t, "07", metaInline(t, 7, `format="pad" width="65"`))
	assert.Equal(t, strings.Repeat("a", 50)+"…", metaInline(t, strings.Repeat("a", 60), `format="truncate" length="1001"`))
	assert.Equal(t, "10000000000000000000", metaInline(t, "10000000000000000000", `format="percent"`))
}

func TestDateOnlyStringNeverMovesWithTz(t *testing.T) {
	assert.Equal(t, "2024-12-06", metaInline(t, "2024-12-06", `format="date" tz="Pacific/Kiritimati"`))
}

// Round 7: with the shared cache full, a render still loads at most
// zoneLookupsPerPass distinct zones, and the next one is ignored.
func TestZoneBudgetWithFullCache(t *testing.T) {
	zoneMu.Lock()
	saved := zoneCache
	full := make(map[string]*time.Location, zoneCacheMax)
	for i := 0; i < zoneCacheMax; i++ {
		full[fmt.Sprintf("Filler/Zone%d", i)] = time.UTC
	}
	zoneCache = full
	zoneMu.Unlock()
	oldLoader := zoneLoader
	calls := 0
	zoneLoader = func(string) (*time.Location, error) {
		calls++
		return time.FixedZone("Plus1", 3600), nil
	}
	t.Cleanup(func() {
		zoneLoader = oldLoader
		zoneMu.Lock()
		zoneCache = saved
		zoneMu.Unlock()
	})

	e := formatEntity{CreatedAt: time.Date(2026, 2, 27, 12, 0, 0, 0, time.UTC)}
	ctx := MetaShortcodeContext{EntityType: "group", EntityID: 1, Entity: e}
	var src strings.Builder
	for i := 0; i <= zoneLookupsPerPass; i++ {
		fmt.Fprintf(&src, `[property path="CreatedAt" format="time" tz="Test/Zone%c"]|`, 'a'+i)
	}
	got := strings.Split(strings.TrimSuffix(Process(context.Background(), src.String(), ctx, nil, nil), "|"), "|")
	assert.Equal(t, zoneLookupsPerPass, calls)
	assert.Len(t, got, zoneLookupsPerPass+1)
	for i := 0; i < zoneLookupsPerPass; i++ {
		assert.Equal(t, "13:00", got[i])
	}
	assert.Equal(t, "12:00", got[zoneLookupsPerPass])
	assert.Len(t, zoneCache, zoneCacheMax, "a full cache does not grow")
}

// Round 8.

func TestTruncateViramaZWJBoundaries(t *testing.T) {
	// A ZWJ after a virama before a letter is a conjunct: never cut inside it.
	assert.Equal(t, "ab…", metaInline(t, "abक्\u200dषcd", `format="truncate" length="5"`))
	// Before an emoji it ends a complete chillu: keep it, drop the emoji.
	assert.Equal(t, "അവന്\u200d…", metaInline(t, "അവന്\u200d👋🏽", `format="truncate" length="6"`))
	// A bare virama before a letter is a conjunct too.
	assert.Equal(t, "ab…", metaInline(t, "abक्षcd", `format="truncate" length="4"`))
}

func TestMrqlResultModeFlagsLayout(t *testing.T) {
	got := lintMessages(`[mrql query="type = note" format="table" layout="2006"]`, LintOptions{Known: KnownFromBuiltins()})
	assert.Contains(t, got, "layout= has no effect without value=")
}

func TestCalcAgeIsNumericForPlacementLint(t *testing.T) {
	assert.Empty(t, lintMessages(`<div style="width: [calc expr='0' format='age']px">x</div>`, LintOptions{Known: KnownFromBuiltins()}))
	assert.NotEmpty(t, lintMessages(`<div style="width: [calc expr='0' format='age' default='n/a']px">x</div>`, LintOptions{Known: KnownFromBuiltins()}))
}

func TestDocumentedLegacyTimeInputRules(t *testing.T) {
	e := formatEntity{Name: "1733493780"}
	ctx := MetaShortcodeContext{EntityType: "group", EntityID: 1, Entity: e}
	assert.Equal(t, "2024-12-06", Process(context.Background(), `[property path="Name" format="date" unit="s"]`, ctx, nil, nil))
	long := "2024-12-06T14:03:00." + strings.Repeat("0", 50) + "Z"
	assert.Equal(t, "14:03", metaInline(t, long, `format="time"`))
	assert.Equal(t, long, metaInline(t, long, `format="time" tz="America/New_York"`))
}

// Round 9.

func TestTruncateConjunctWithInterveningMark(t *testing.T) {
	assert.Equal(t, "ab…", metaInline(t, "abक्\u200d॑षcd", `format="truncate" length="6"`))
	assert.Equal(t, "ab…", metaInline(t, "abक्॑षcd", `format="truncate" length="5"`))
	// A chillu before a space still survives.
	assert.Equal(t, "അവന്\u200d…", metaInline(t, "അവന്\u200d എത്തി", `format="truncate" length="5"`))
}

func TestMrqlBlankValueWithBodyIsAnError(t *testing.T) {
	got := lintMessages(`[mrql query='type = note' value=" " format="currency"]Ignored[/mrql]`, LintOptions{Known: KnownFromBuiltins()})
	assert.Contains(t, got, "cannot have a block body")
}

func TestCurrencyWithoutTextIsNumericForPlacementLint(t *testing.T) {
	assert.Empty(t, lintMessages(`<div style="width: [calc expr='5' format='currency' symbol='' thousands='none']px">x</div>`, LintOptions{Known: KnownFromBuiltins()}))
	assert.NotEmpty(t, lintMessages(`<div style="width: [calc expr='5' format='currency' thousands='none']px">x</div>`, LintOptions{Known: KnownFromBuiltins()}))
	assert.NotEmpty(t, lintMessages(`<div style="width: [calc expr='5' format='currency' symbol='' thousands='none' point=',']px">x</div>`, LintOptions{Known: KnownFromBuiltins()}))
}

// Round 10.

func TestTruncateConjunctNeedsAnIndicConsonant(t *testing.T) {
	// A chillu before Latin text is complete (GB9c joins only an InCB consonant).
	assert.Equal(t, "അവന്\u200d…", metaInline(t, "അവന്\u200dabc", `format="truncate" length="5"`))
	// A flag is two regional indicators: never cut between them.
	assert.Equal(t, "…", metaInline(t, "🇮🇸 North", `format="truncate" length="1"`))
	assert.Equal(t, "🇮🇸…", metaInline(t, "🇮🇸🇫🇷 x", `format="truncate" length="3"`))
}

func TestCurrencyWithGroupingIsTextForPlacementLint(t *testing.T) {
	assert.NotEmpty(t, lintMessages(`<div style="width: [calc expr='1500' format='currency' symbol='']px">x</div>`, LintOptions{Known: KnownFromBuiltins()}))
}

func TestYesNoHonorsProtectedText(t *testing.T) {
	reqCtx := WithProtectedText(context.Background(), func(s string) bool { return s == "true" })
	raw, _ := json.Marshal(map[string]any{"v": "true"})
	ctx := MetaShortcodeContext{EntityType: "note", EntityID: 1, Meta: raw}
	assert.Equal(t, "true", Process(reqCtx, `[meta path="v" inline="true" format="yesno"]`, ctx, nil, nil))
}

// Round 11.

func TestOversizedLayoutDoesNotSelectTimestampMode(t *testing.T) {
	assert.Equal(t, "2.0 KB", metaInline(t, 2048, `format="filesize" unit="s" layout="`+strings.Repeat("2", 257)+`"`))
}

func TestTruncateChilluBeforeIndependentVowel(t *testing.T) {
	assert.Equal(t, "അവന്\u200d…", metaInline(t, "അവന്\u200dഅ", `format="truncate" length="5"`))
	// A real consonant after the linker is still a conjunct.
	assert.Equal(t, "ab…", metaInline(t, "abक्\u200dषcd", `format="truncate" length="5"`))
}

func TestCalcHelpOmitsLayout(t *testing.T) {
	for _, d := range BuiltinDocs() {
		for _, a := range d.Attrs {
			if a.Name == "format" && d.Name == "calc" {
				assert.NotContains(t, a.Description, "layout=")
			}
			if a.Name == "format" && d.Name == "property" {
				assert.Contains(t, a.Description, "layout= reshapes it")
			}
		}
	}
}

func TestListVisitCapIsPinned(t *testing.T) {
	items := []any{"a"}
	for i := 0; i < 999; i++ {
		items = append(items, nil)
	}
	items = append(items, "tail")
	assert.Equal(t, "a, more", metaInline(t, items, `format="list" more="more"`))
}

// Round 12.

func TestTruncateGB9cNeedsConsonantsOnBothSides(t *testing.T) {
	// ZWNJ extends the grapheme and stops the conjunct: क्\u200c is whole, 3 runes.
	assert.Equal(t, "…", metaInline(t, "क्\u200cषxx", `format="truncate" length="2"`))
	// An independent vowel before the linker: no conjunct with ष.
	assert.Equal(t, "abcअ्\u200d…", metaInline(t, "abcअ्\u200dषdef", `format="truncate" length="6"`))
	// A consonant on both sides still joins.
	assert.Equal(t, "ab…", metaInline(t, "abक्\u200dषcd", `format="truncate" length="5"`))
}

type uintptrObserved struct{ P uintptr }

func TestScalarObserverSeesUintptr(t *testing.T) {
	var seen []string
	ctx := MetaShortcodeContext{EntityType: "group", EntityID: 1, Entity: uintptrObserved{P: 1200}}
	reqCtx := WithScalarFormatObserver(context.Background(), func(s string) { seen = append(seen, s) })
	assert.Equal(t, "1,200", Process(reqCtx, `[property path="P" format="grouped"]`, ctx, nil, nil))
	assert.NotEmpty(t, seen)
}

// Round 13.

func TestInitialsAndHostDoNotAmplify(t *testing.T) {
	long := strings.Repeat("a ", 32768)
	allocs := testing.AllocsPerRun(5, func() { initials(long, 2) })
	assert.Less(t, allocs, 10.0, "initials streams: no per-word allocation")
	assert.Equal(t, "AB", initials("ada lovelace bob", 2))
	assert.Equal(t, "ALB", initials("ada lovelace bob", 3))
	assert.Equal(t, "A", initials("ada lovelace bob", 1))

	u := "https://user:p%61ss@Example.COM:8080/" + strings.Repeat("%61", 21800) + "?q#f"
	var host string
	bytes := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			host, _ = urlHost(u, true)
		}
	}).AllocedBytesPerOp()
	assert.Equal(t, "example.com", host)
	assert.Less(t, bytes, int64(4096), "host parses the authority only")
	_, ok := urlHost("ftp://example.com/x", true)
	assert.False(t, ok)
}

func TestTruncateHalfwidthMarkAndSpacingVowel(t *testing.T) {
	assert.Equal(t, "abc…", metaInline(t, "abcｶﾞdef", `format="truncate" length="4"`))
	assert.Equal(t, "abcक्ा…", metaInline(t, "abcक्ाषdef", `format="truncate" length="6"`))
}

func TestPluralZeroByteCapFollowsRunes(t *testing.T) {
	zero := strings.Repeat("写真", 45)
	assert.Equal(t, zero, metaInline(t, 0, `format="plural" one="photo" zero="`+zero+`"`))
	assert.NotContains(t, lintMessages(`[meta path="v" inline="true" format="plural" one="photo" zero="`+zero+`"]`, LintOptions{Known: KnownFromBuiltins()}), "longer than")
}

func TestLintUnitInactiveWithOversizedLayout(t *testing.T) {
	got := lintMessages(`[meta path="v" inline="true" format="filesize" unit="min" layout="`+strings.Repeat("2", 257)+`"]`, LintOptions{Known: KnownFromBuiltins()})
	assert.NotContains(t, got, "unit must be")
}

type stringerRow struct{ Name string }

func (stringerRow) String() string { return "debug" }

type stringerRows struct{ Rows []stringerRow }

func TestListPrefersName(t *testing.T) {
	ctx := MetaShortcodeContext{EntityType: "group", EntityID: 1, Entity: stringerRows{Rows: []stringerRow{{Name: "red"}}}}
	assert.Equal(t, "red", Process(context.Background(), `[property path="Rows" format="list"]`, ctx, nil, nil))
}

// Round 14.

func TestTruncateUsesGraphemeClusters(t *testing.T) {
	// Thai SpacingMark (U+0E33 is Lo but a grapheme SpacingMark).
	assert.Equal(t, "…", metaInline(t, "น้ำดื่ม", `format="truncate" length="2"`))
	// A mark between the virama and ZWJ: the chillu is still complete.
	assert.Equal(t, "അവന്॑\u200d…", metaInline(t, "അവന്॑\u200d abc", `format="truncate" length="6"`))
	// Earlier rounds' cases still hold.
	assert.Equal(t, "ab…", metaInline(t, "abक्\u200dषcd", `format="truncate" length="5"`))
	assert.Equal(t, "abcक्ा…", metaInline(t, "abcक्ाषdef", `format="truncate" length="6"`))
	assert.Equal(t, "🇮🇸…", metaInline(t, "🇮🇸🇫🇷 x", `format="truncate" length="3"`))
}

func TestHostKeepsURLParseAcceptance(t *testing.T) {
	for _, in := range []string{"httpſ://example.com/a", "https://bad user@example.com/a", "https://example.com/100%", "https://example.com/a#%zz", "https://example.com/\x01"} {
		_, ok := urlHost(in, true)
		assert.False(t, ok, in)
	}
	for in, want := range map[string]string{
		"HTTPS://Example.com/a?q=%zz":               "example.com", // the query is not validated
		"https://www.example.com:8080/a/b%20c#frag": "example.com",
		"https://user:pw@example.com/":              "example.com",
	} {
		got, ok := urlHost(in, true)
		assert.True(t, ok, in)
		assert.Equal(t, want, got, in)
	}
}

// Round 15.

func TestTruncateTrimsWholeClusters(t *testing.T) {
	// U+0600 (Prepend) and the comma are one cluster: trim it whole.
	assert.Equal(t, "ab…", metaInline(t, "ab؀,cd", `format="truncate" length="4"`))
}

func TestTruncateGB9cUsesInCBData(t *testing.T) {
	// U+302E is InCB=Extend (a spacing mark): the conjunct continues.
	assert.Equal(t, "…", metaInline(t, "क्〮षz", `format="truncate" length="3"`))
	// U+034F (CGJ) is not InCB=Extend: no conjunct.
	assert.Equal(t, "क्͏…", metaInline(t, "क्͏षz", `format="truncate" length="3"`))
}

func TestHostAllowsControlBytesInFragment(t *testing.T) {
	got, ok := urlHost("https://www.example.org/page#a\tb", true)
	assert.True(t, ok)
	assert.Equal(t, "example.org", got)
	_, ok = urlHost("https://www.example.org/pa\tge", true)
	assert.False(t, ok)
}

type anyRows struct{ Rows []any }

func TestListSkipsTypedNil(t *testing.T) {
	ctx := MetaShortcodeContext{EntityType: "group", EntityID: 1, Entity: anyRows{Rows: []any{"red", map[string]string(nil), []int(nil), "blue"}}}
	assert.Equal(t, "red, blue", Process(context.Background(), `[property path="Rows" format="list" default="none"]`, ctx, nil, nil))
}

// Round 16.

func TestTruncateDoesNotScanPastTheCut(t *testing.T) {
	text := "A." + strings.Repeat(" ", 64000) + "Z"
	start := time.Now()
	got := truncateText(text, 1000, "…")
	assert.Equal(t, "A.…", got)
	assert.Less(t, time.Since(start), 50*time.Millisecond, "grapheme-only segmentation")
}

func TestCalcLintSkipsRejectedFormatsAndLayout(t *testing.T) {
	got := lintMessages(`[calc expr="1" format="date" tz="Nowhere/Zone1"]`, LintOptions{Known: KnownFromBuiltins()})
	assert.NotContains(t, got, "tz=")
	got = lintMessages(`[calc expr="1" format="unix" layout="`+strings.Repeat("2", 257)+`"]`, LintOptions{Known: KnownFromBuiltins()})
	assert.NotContains(t, got, "timestamp number ignores it")
}

func TestGroupedTextFallbackIsText(t *testing.T) {
	assert.NotEmpty(t, lintMessages(`<span data-size=[calc expr="meta.missing" format="grouped" thousands="none" default="not set"]>x</span>`, LintOptions{Known: KnownFromBuiltins()}))
}

// Round 17.

func TestGroupedCommaIsNotACSSNumber(t *testing.T) {
	known := KnownFromBuiltins()
	assert.NotEmpty(t, Lint(`<div style="width: [calc expr='1500' format='grouped']px">x</div>`, LintOptions{Known: known}))
	assert.NotEmpty(t, Lint(`<div style="width: [calc expr='1500' format='grouped' thousands=',']px">x</div>`, LintOptions{Known: known}))
	assert.Empty(t, Lint(`<div style="width: [calc expr='1500' format='grouped' thousands='none']px">x</div>`, LintOptions{Known: known}))
}

func TestCalcRawIsNotReportedAsUnescaped(t *testing.T) {
	got := lintMessages(`<a title="[calc expr='1' format='currency' symbol='x' raw='true']">x</a>`, LintOptions{Known: KnownFromBuiltins()})
	assert.Contains(t, got, `unknown attribute "raw" on [calc]`)
	assert.NotContains(t, got, "raw=")
}

func TestIndexModeIgnoresLayoutLength(t *testing.T) {
	got := lintMessages(`[each path="xs"][item index="true" format="date" unit="s" layout="`+strings.Repeat("2", 257)+`"][/each]`, LintOptions{Known: KnownFromBuiltins()})
	assert.NotContains(t, got, "longer than")
}

func TestMRQLValueFormatWithoutValueWarns(t *testing.T) {
	known := KnownFromBuiltins()
	got := lintMessages(`[mrql query="type = note" format="currency"]`, LintOptions{Known: known})
	assert.Contains(t, got, `format="currency" has no effect without value=`)
	for _, f := range []string{"table", "list", "compact", "custom"} {
		assert.NotContains(t, lintMessages(`[mrql query="type = note" format="`+f+`"]`, LintOptions{Known: known}), "without value=", f)
	}
}
