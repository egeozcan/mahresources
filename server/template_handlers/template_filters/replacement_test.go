package template_filters

import (
	"testing"

	"github.com/flosch/pongo2/v8"
	"github.com/stretchr/testify/require"
	"mahresources/models"
)

func TestReplacementContent(t *testing.T) {
	for _, tt := range []struct {
		html           string
		title, preview bool
	}{
		{" plain text ", true, true},
		{`<strong class="name">Nice &amp; clear</strong>`, true, true},
		{`<span aria-hidden="true">★</span> Album`, true, true},
		{`<span aria-hidden="true">★</span>`, false, true},
		{`<span hidden>hidden</span>`, false, false},
		{`<i style="display:none">hidden</i>`, false, false},
		{`<img src="/cover" alt="">`, false, true},
		{`<img src="">`, false, false},
		{`<em>Test</em><span class="`, false, false},
		{`<strong>Draft</strong><!-- artist notes`, false, false},
		{`Name <!-- comment -->`, true, true},
		{`<svg><path d=""/></svg>`, false, false},
		{`<svg><polygon points=" "/></svg>`, false, false},
		{`<svg><rect width="" height="20"/></svg>`, false, false},
		{`<svg><circle r="4"/></svg>`, false, true},
		{`<svg><clipPath id="crop"><circle r="4"/></clipPath></svg>`, false, false},
		{`<svg><mask><rect width="8" height="8"/></mask></svg>`, false, false},
		{`<svg></svg>`, false, false},
		{`<img src="/cover" aria-hidden="true">`, false, true},
		{`<span aria-hidden="true"><i>star</i></span>`, false, true},
		{`<span style="display:none">Off</span>On`, true, true},
		{`<span class="sr-only">Hidden</span>`, false, false},
		{`<span contenteditable>Click</span>`, false, false},
		{`<span @click="toggle">Click</span>`, false, false},
		{`<span class="mrql-error">Invalid</span>`, false, false},
		{`<div><svg viewBox="0 0 1 1"><path d="M0 0L1 1"/></svg></div>`, false, true},
		{` <!-- empty --> &nbsp;`, false, false},
		{`<button>Open</button>`, false, false},
		{`<span tabindex="0">Focus</span>`, false, false},
		{`<span x-text="entity.Name">Label</span>`, false, false},
		{`<meta-shortcode data-editable="false"></meta-shortcode> name`, false, false},
		{`<a href="/">Link</a>`, false, false},
		{`<span class="shortcode-error">warning</span>`, false, false},
		{`</a>broken`, false, false},
		{`<strong>unclosed`, false, false},
	} {
		require.Equal(t, tt.title, validReplacement(tt.html, false), tt.html)
		require.Equal(t, tt.preview, validReplacement(tt.html, true), tt.html)
	}
}

func TestShowsContent(t *testing.T) {
	for markup, want := range map[string]bool{
		"":                                  false,
		" \n &nbsp;":                        false,
		"<!-- note --><div><br></div>":      false,
		"<style>.a{color:red}</style>":      false,
		"<script>let a = 1</script>":        false,
		"<template><p>later</p></template>": false,
		`<template><template>a</template>b</template>`: false,
		`<img src="/a" alt="">`:                        false,
		`<img src="/a" alt="An empty shelf">`:          true,
		"<style>.a{}</style><p>Nothing yet</p>":        true,
		"<template>a</template><a href=/x>Add</a>":     true,
		"plain": true,
	} {
		require.Equal(t, want, showsContent(markup), markup)
	}
}

func TestReplacementWarningForListSlots(t *testing.T) {
	require.Empty(t, ReplacementWarning("CustomCellHeader", "<b>Rating</b>"))
	require.Contains(t, ReplacementWarning("CustomCellHeader", "<button>x</button>"), `"Custom"`)
	require.Empty(t, ReplacementWarning("CustomListEmpty", "<a href='/x'>Add one</a>"))
	require.Contains(t, ReplacementWarning("CustomListEmpty", "<!-- none -->"), "built-in message")
}

func TestReplacementCapture(t *testing.T) {
	tpl, err := pongo2.FromString(`{% for slot in slots %}{% process_shortcodes slot e as label %}{% if label|validReplacement:"title" %}{{ label|safe }}{% else %}default{% endif %}{% endfor %}`)
	require.NoError(t, err)
	out, err := tpl.Execute(pongo2.Context{"slots": []string{`<b>[property path="Name"]</b>`, "", "<button>Oops</button>"}, "e": &models.Group{Name: "A & B"}})
	require.NoError(t, err)
	require.Equal(t, "<b>A &amp; B</b>defaultdefault", out)
}
