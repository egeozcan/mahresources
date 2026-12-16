package plugin_system

import (
	"context"
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"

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

func TestMetaEditorsNumericAttrsAreNotJavaScript(t *testing.T) {
	pm := enableAllBundledPlugins(t)

	cases := []struct {
		name     string
		defaults []string
	}{
		{"slider", []string{`:min=0`, `:max=100`, `:step=1`}},
		{"stepper", []string{`min: 0, max: 100, step: 1`}},
		{"star-rating", []string{`max: 5`}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			exprs := strings.Join(metaEditorsAlpine(t, pm,
				`[plugin:meta-editors:`+c.name+` path="p" min="alert(1)" max="alert(1)" step="alert(1)"]`), "\n")
			assert.NotContains(t, exprs, "alert(", "an attribute ran as JavaScript")
			// A fix that drops the widget would also pass the line above.
			for _, d := range c.defaults {
				assert.Contains(t, exprs, d, "the numeric default was not used")
			}

			exprs = strings.Join(metaEditorsAlpine(t, pm,
				`[plugin:meta-editors:`+c.name+` path="p" min="2" max="8.5" step="0.5"]`), "\n")
			assert.Contains(t, exprs, "8.5", "a numeric attribute was lost")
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
		// not numbers, or not finite: the default
		{"1e999", 1},
		{"-1e999", 1},
		{"0x10", 1},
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
			assert.InDelta(t, c.want, got, math.Abs(c.want)*1e-9)
		})
	}
}
