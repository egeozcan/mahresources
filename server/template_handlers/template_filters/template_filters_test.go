package template_filters

import (
	"encoding/json"
	"testing"

	"github.com/flosch/pongo2/v8"
	"github.com/stretchr/testify/require"
)

func TestTemplateSetExtensions(t *testing.T) {
	const value = "\\n\\r\n\r🎨"
	for name, set := range map[string]*pongo2.TemplateSet{
		"default": pongo2.DefaultSet,
		"fresh":   NewSet("fresh", pongo2.DefaultLoader),
	} {
		t.Run(name, func(t *testing.T) {
			tpl, err := set.FromString(`"{% process_shortcodes kind|entityPath entity %}|{{ value|escapejs }}"`)
			require.NoError(t, err)
			out, err := tpl.Execute(pongo2.Context{"kind": "note", "value": value})
			require.NoError(t, err)
			var decoded string
			require.NoError(t, json.Unmarshal([]byte(out), &decoded))
			require.Equal(t, "/note|"+value, decoded)
		})
	}
}

func TestEscapeJsFilterPreservesValidUFFFDAndStripsInvalidUTF8(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{name: "valid U+FFFD preserved", input: "/a\uFFFD/", want: "/a\uFFFD/"},
		{name: "invalid raw byte stripped", input: "/a\xff/", want: "/a/"},
		{name: "valid U+FFFD kept alongside invalid byte", input: "/a\uFFFD\xffb/", want: "/a\uFFFDb/"},
	}

	tpl, err := pongo2.DefaultSet.FromString(`"{{ value|escapejs }}"`)
	require.NoError(t, err)

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := tpl.Execute(pongo2.Context{"value": tc.input})
			require.NoError(t, err)
			var decoded string
			require.NoError(t, json.Unmarshal([]byte(out), &decoded))
			require.Equal(t, tc.want, decoded)
		})
	}
}
