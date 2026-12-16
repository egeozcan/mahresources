package plugin_system

import (
	"context"
	"encoding/json"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"mahresources/shortcodes"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
)

// Issue #169: meta-editors put shortcode attributes into Alpine expressions as
// JavaScript source. min/max/step went in bare, and html_escape cannot help
// where no quote has to be broken out of; a placeholder went into a
// single-quoted string that the browser's one attribute decode reopens. A
// Description author reaches these attributes under -auth.

// metaEditorsAlpine renders one meta-editors shortcode and returns every
// Alpine-evaluated attribute value, decoded once as the browser decodes it.
func metaEditorsAlpine(t *testing.T, pm *PluginManager, code string) []string {
	t.Helper()
	ctx := shortcodes.MetaShortcodeContext{
		EntityType: "group",
		EntityID:   7,
		Meta:       json.RawMessage(`{}`),
	}
	out := shortcodes.Process(context.Background(), code, ctx, bundledRenderer(pm), nil)
	var exprs []string
	z := html.NewTokenizer(strings.NewReader(out))
	for {
		switch z.Next() {
		case html.ErrorToken:
			require.NotEmpty(t, exprs, "%s rendered no Alpine component: %s", code, out)
			return exprs
		case html.StartTagToken, html.SelfClosingTagToken:
			for _, a := range z.Token().Attr {
				if strings.HasPrefix(a.Key, "x-") || strings.HasPrefix(a.Key, ":") || strings.HasPrefix(a.Key, "@") {
					exprs = append(exprs, a.Key+"="+a.Val)
				}
			}
		}
	}
}

// numericBound returns the decoded value of one numeric bound as the browser
// hands it to Alpine, as a whole token. The slider binds each bound in its own
// attribute (:min="0"); the stepper and the star rating keep them as fields of
// the x-data object ({ ..., min: 0, max: 100, step: 1, ... }). It fails the
// test unless exactly one such value exists, so "1000" never stands in for "100".
func numericBound(t *testing.T, exprs []string, widget, field string) float64 {
	t.Helper()
	var raw []string
	if widget == "slider" {
		for _, e := range exprs {
			if v, ok := strings.CutPrefix(e, ":"+field+"="); ok {
				raw = append(raw, v)
			}
		}
	} else {
		re := regexp.MustCompile(`[{,]\s*` + field + `:\s*([^,}\s]+)\s*[,}]`)
		for _, e := range exprs {
			if v, ok := strings.CutPrefix(e, "x-data="); ok {
				for _, m := range re.FindAllStringSubmatch(v, -1) {
					raw = append(raw, m[1])
				}
			}
		}
	}
	require.Len(t, raw, 1, "%s: want exactly one %s value in %q", widget, field, exprs)
	n, err := strconv.ParseFloat(raw[0], 64)
	require.NoError(t, err, "%s: %s is not a number literal: %q", widget, field, raw[0])
	return n
}

func TestMetaEditorsNumericAttrsAreNotJavaScript(t *testing.T) {
	pm := enableAllBundledPlugins(t)

	// Each widget's bounds and steps, by field. star-rating has only max.
	cases := []struct {
		name     string
		defaults map[string]float64
		accepted map[string]float64
	}{
		{"slider", map[string]float64{"min": 0, "max": 100, "step": 1}, map[string]float64{"min": 2, "max": 8.5, "step": 0.5}},
		{"stepper", map[string]float64{"min": 0, "max": 100, "step": 1}, map[string]float64{"min": 2, "max": 8.5, "step": 0.5}},
		{"star-rating", map[string]float64{"max": 5}, map[string]float64{"max": 8.5}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			expr := func(attrs string) []string {
				return metaEditorsAlpine(t, pm, `[plugin:meta-editors:`+c.name+` path="p" `+attrs+`]`)
			}

			// A fix that drops the widget would also pass the alert check, so
			// every field must still carry its exact default.
			hostile := expr(`min="alert(1)" max="alert(1)" step="alert(1)"`)
			assert.NotContains(t, strings.Join(hostile, "\n"), "alert(", "an attribute ran as JavaScript")
			for field, want := range c.defaults {
				assert.Equal(t, want, numericBound(t, hostile, c.name, field), "%s fallback", field)
			}

			// Input the helper accepts must come out as the exact value given.
			ok := expr(`min="2" max="8.5" step="0.5"`)
			for field, want := range c.accepted {
				assert.Equal(t, want, numericBound(t, ok, c.name, field), "%s accepted value", field)
			}
		})
	}
}

func TestMetaEditorsPathIsAJSStringLiteral(t *testing.T) {
	pm := enableAllBundledPlugins(t)
	exprs := strings.Join(metaEditorsAlpine(t, pm, `[plugin:meta-editors:slider path="a'b&c\"]`), "\n")
	want, err := json.Marshal(`a'b&c\`)
	require.NoError(t, err)
	assert.Contains(t, exprs, `window.__metaEditorsSave("group", 7, `+string(want)+`, v)`,
		"the meta path did not reach the save call as the original string")
}

func TestMetaEditorsPlaceholderStaysInsideItsString(t *testing.T) {
	pm := enableAllBundledPlugins(t)
	const payload = `x'+alert(1)+'`
	code := `[plugin:meta-editors:tags-input path="p" placeholder="x'+alert(1)+'"]`
	exprs := strings.Join(metaEditorsAlpine(t, pm, code), "\n")
	assert.NotContains(t, exprs, "'+alert(1)+'", "the placeholder closed its JS string")

	// A fix that deletes the placeholder would pass the check above: the
	// input must carry it as a plain attribute that decodes to the original.
	ctx := shortcodes.MetaShortcodeContext{EntityType: "group", EntityID: 7, Meta: json.RawMessage(`{}`)}
	out := shortcodes.Process(context.Background(), code, ctx, bundledRenderer(pm), nil)
	var found bool
	z := html.NewTokenizer(strings.NewReader(out))
	for tt := z.Next(); tt != html.ErrorToken; tt = z.Next() {
		if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
			continue
		}
		attrs := map[string]string{}
		for _, a := range z.Token().Attr {
			attrs[a.Key] = a.Val
		}
		if attrs["x-model"] == "input" {
			found = true
			assert.Equal(t, payload, attrs["placeholder"], "the input lost or changed its placeholder")
			assert.NotContains(t, attrs, ":placeholder", "the placeholder is still bound as JavaScript")
		}
	}
	assert.True(t, found, "no input with x-model=input in: %s", out)
}

// A step written in exponent notation is a valid number, and a shortcode that
// used one before the fix must keep it. GopherLua's tonumber accepts "1.0e-2"
// but not "1e-2", so the helper must parse the decimal form itself. The
// emitted value must be a finite JavaScript number literal.
func TestMetaEditorsNumericAttrsKeepExponentNotation(t *testing.T) {
	pm := enableAllBundledPlugins(t)
	numLiteral := regexp.MustCompile(`^-?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$`)
	stepRe := regexp.MustCompile(`step: ([^,}\s]+)`)

	cases := []struct {
		step string
		want float64
	}{
		{"1e-2", 0.01},
		{"1.0e-2", 0.01},
		{"2.5E3", 2500},
		{"2E+1", 20},
		{".5", 0.5},
		{"5.", 5},
		{"-1e-7", -1e-7},
		{"1e-7", 1e-7},
		{"0.5", 0.5},
		{" 3 ", 3},
		// numeric separators, JavaScript rules
		{"1_000", 1000},
		{"0x1_0", 16},
		{"0X1_f", 31},
		{"1_0.5", 10.5},
		{"1.5_5", 1.55},
		{"1e1_0", 1e10},
		{"1e+1_0", 1e10},
		{"1_0e-1_0", 10e-10},
		{"-1_0", -10},
		{"0b1_0_1", 5},
		{"0x1_0000_0000", 4294967296},
		{"_1", 1},
		{"1_", 1},
		{"1__0", 1},
		{"1_.0", 1},
		{"1._0", 1},
		{"1.0_", 1},
		{"0x_1", 1},
		{"0x1_", 1},
		{"0b_1", 1},
		{"0o_1", 1},
		{"1_e2", 1},
		{"1e_2", 1},
		{"1e2_", 1},
		{"1e+_2", 1},
		{"0_1", 1},
		{"01_0", 1},
		{"-_1", 1},
		{"_", 1},
		// not numbers, or not finite: the default
		{"1e999", 1},
		{"-1e999", 1},
		{"0x10", 16},
		{"0X1f", 31},
		{"0x00000000000010", 16},
		{"-0x0000000000000000002", -2},
		{"0x0000", 0},
		{"0x0001ffffffffffff", 0x1ffffffffffff},
		{"0x10000000000000", 4503599627370496}, // 2^52
		{"0x1fffffffffffff", 9007199254740991}, // 2^53 - 1
		{"0x20000000000000", 9007199254740992}, // 2^53
		{"0x20000000000001", 1},                // above 2^53
		{"0xffffffffffffff", 1},                // 14 digits, far above
		{"0x100000000000000", 1},               // 15 digits
		{"0b1010", 10},
		{"0B1010", 10},
		{"0o12", 10},
		{"0O12", 10},
		{"-0b1", -1},
		{"+0o7", 7},
		{"0B0", 0},
		{"0b0000000000000000000000000000000000000000000000000000000000001", 1},
		{"0b11111111111111111111111111111111111111111111111111111", 9007199254740991},  // 2^53 - 1
		{"0b100000000000000000000000000000000000000000000000000000", 9007199254740992}, // 2^53
		{"0b100000000000000000000000000000000000000000000000000001", 1},                // 2^53 + 1
		{"0b1000000000000000000000000000000000000000000000000000000", 1},               // 55 digits
		{"0o1000000000000000000", 1},
		{"0o400000000000000000", 9007199254740992},
		{"0o400000000000000001", 1},
		{"0o377777777777777777", 9007199254740991},
		{"0b", 1},
		{"0b2", 1},
		{"0b1.1", 1},
		{"0b1_0", 2},
		{"0o", 1},
		{"0o8", 1},
		{"0o1.1", 1},
		{"0o1_0", 8},
		// sloppy-mode legacy literals, as Alpine's new Function evaluates them
		{"012", 10},
		{"010", 8},
		{"08", 8},
		{"019", 19},
		{"-07", -7},
		{"00", 0},
		{"0", 0},
		{"010.5", 1},
		{"010e1", 1},
		{"010.", 1},
		{"08.5", 8.5},
		{"0_1", 1},
		{"01_0", 1},
		{"0" + "400000000000000000", 9007199254740992},
		{"0" + "400000000000000001", 1},
		{"0" + "1000000000000000000", 1},
		// the cap: a signed, fully separated 54-digit binary 2^53 is 110 bytes
		{"-0b1" + strings.Repeat("_0", 53), -9007199254740992},
		{"0b1" + strings.Repeat("_0", 53), 9007199254740992},
		{strings.Repeat(" ", 125) + "0x2", 2}, // exactly 128 bytes: accepted
		{strings.Repeat(" ", 126) + "0x2", 1}, // 129 bytes: the default
		{"-0x2", -2},
		{"+0x2", 2},
		{"0x", 1},
		{"0x1g", 1},
		{"0x1.8", 1},
		{"0x-1", 1},
		{"alert(1)", 1},
		{"1e", 1},
		{"e5", 1},
		{"1e5x", 1},
		{"1 2", 1},
		{"inf", 1},
		{"nan", 1},
		{"", 1},
	}
	for _, c := range cases {
		t.Run(c.step, func(t *testing.T) {
			exprs := strings.Join(metaEditorsAlpine(t, pm,
				`[plugin:meta-editors:stepper path="p" step="`+c.step+`"]`), "\n")
			assert.NotContains(t, exprs, "alert(")
			m := stepRe.FindStringSubmatch(exprs)
			require.NotNil(t, m, "no step in: %s", exprs)
			assert.Regexp(t, numLiteral, m[1], "step is not a JavaScript number literal")
			got, err := strconv.ParseFloat(m[1], 64)
			require.NoError(t, err)
			assert.False(t, math.IsInf(got, 0) || math.IsNaN(got))
			if c.want == math.Trunc(c.want) && math.Abs(c.want) <= 1<<53 {
				// Integral expectations are exact. ParseFloat would round a
				// token such as 9007199254740993 onto 2^53 and hide an
				// off-by-one, so an integer token is compared as text.
				assert.Equal(t, c.want, got)
				if n, ok := new(big.Int).SetString(m[1], 10); ok {
					assert.Equal(t, strconv.FormatInt(int64(c.want), 10), n.String(), "step token %q is not exactly %v", m[1], c.want)
				}
			} else {
				assert.InDelta(t, c.want, got, math.Abs(c.want)*1e-9)
			}
		})
	}
}

// A long malformed bound is rejected by length before any pattern runs, and the
// trim is linear: the plugin runs under the shared VM lock, in a native pattern
// call the Lua deadline cannot interrupt (issue #169 review).
func TestMetaEditorsOversizedNumericAttrsTakeTheDefaultQuickly(t *testing.T) {
	pm := enableAllBundledPlugins(t)
	stepRe := regexp.MustCompile(`step: ([^,}\s]+)`)
	cases := map[string]string{
		"spaces then x":  strings.Repeat(" ", 100000) + "x",
		"spaces only":    strings.Repeat(" ", 100000),
		"long digits":    strings.Repeat("1", 100000),
		"padded number":  strings.Repeat(" ", 100) + "5" + strings.Repeat(" ", 100),
		"separators":     strings.Repeat("1_", 50000),
		"interior space": "1" + strings.Repeat(" ", 100000) + "1",
	}
	for name, v := range cases {
		t.Run(name, func(t *testing.T) {
			start := time.Now()
			exprs := strings.Join(metaEditorsAlpine(t, pm,
				`[plugin:meta-editors:stepper path="p" step="`+v+`"]`), "\n")
			assert.Less(t, time.Since(start), 2*time.Second)
			m := stepRe.FindStringSubmatch(exprs)
			require.NotNil(t, m, "no step in: %s", exprs)
			assert.Equal(t, "1", m[1], "oversized or malformed step takes the default")
		})
	}
}

// The shortcode parser decodes &nbsp; to U+00A0, and the old Alpine expression
// trimmed it as whitespace. Every ECMAScript whitespace at the edges is trimmed;
// an interior one still takes the default.
func TestMetaEditorsNumericAttrsTrimECMAScriptWhitespace(t *testing.T) {
	pm := enableAllBundledPlugins(t)
	stepRe := regexp.MustCompile(`step: ([^,}\s]+)`)
	cases := []struct {
		name, attr, want string
	}{
		{"nbsp entity", `&nbsp;0.25`, "0.25"},
		{"nbsp entity both", `&nbsp;0.25&nbsp;`, "0.25"},
		{"literal nbsp", "\u00a00.25\u00a0", "0.25"},
		{"em space", "\u20030.25\u2003", "0.25"},
		{"bom", "\ufeff0.25\ufeff", "0.25"},
		{"ideographic and line sep", "\u3000\u2028 0.25\u2029\u3000", "0.25"},
		{"mixed vt ff", "\v\f\u1680\u202f\u205f\u200a0.25", "0.25"},
		{"interior nbsp", "0.\u00a025", "1"},
		{"interior em space", "0.\u200325", "1"},
		{"lone nbsp", "\u00a0", "1"},
		{"zero width space is not whitespace", "\u200b0.25", "1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			exprs := strings.Join(metaEditorsAlpine(t, pm,
				`[plugin:meta-editors:stepper path="p" step="`+c.attr+`"]`), "\n")
			m := stepRe.FindStringSubmatch(exprs)
			require.NotNil(t, m, "no step in: %s", exprs)
			assert.Equal(t, c.want, m[1])
		})
	}
}
