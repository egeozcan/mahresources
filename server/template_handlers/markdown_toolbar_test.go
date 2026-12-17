package template_handlers

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/flosch/pongo2/v8"
	"mahresources/server/template_handlers/loaders"
	"mahresources/server/template_handlers/template_filters"
)

func renderMarkdownToolbar(t *testing.T, ctx pongo2.Context) string {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	set := template_filters.NewSet("page", loaders.MustNewLocalFileSystemLoader(filepath.Join(root, "templates"), nil))
	tpl, err := set.FromFile("partials/form/markdownToolbar.tpl")
	if err != nil {
		t.Fatal(err)
	}
	out, err := tpl.Execute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// The description forms' toolbar is the default variant, and the block variant is a
// separate branch of the same partial. Without toolbarVariant the output must be
// what it was before the block variant existed, byte for byte.
func TestMarkdownToolbarDefaultVariantIsUnchanged(t *testing.T) {
	cases := map[string]pongo2.Context{
		"markdown_toolbar_default.html":         {"toolbar_label": "Description"},
		"markdown_toolbar_default_preview.html": {"toolbar_label": "Description", "has_preview": true},
	}
	for file, ctx := range cases {
		got := renderMarkdownToolbar(t, ctx)
		path := filepath.Join("testdata", file)
		if os.Getenv("UPDATE_GOLDEN") == "1" {
			if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if got != string(want) {
			t.Errorf("%s: default variant output changed", file)
		}
	}
}

var buttonRe = regexp.MustCompile(`(?s)<button\b[^>]*?aria-label="([^"]+)"[^>]*?title="([^"]+)"[^>]*>(.*?)</button>`)

// The block toolbar repeats the description toolbar's seven formatting buttons: the
// same labels, titles and glyphs in the same order.
func TestMarkdownToolbarBlockVariantMatchesDefaultButtons(t *testing.T) {
	type btn struct{ label, title, glyph string }
	extract := func(html string) []btn {
		var out []btn
		for _, m := range buttonRe.FindAllStringSubmatch(html, -1) {
			out = append(out, btn{m[1], m[2], strings.TrimSpace(m[3])})
		}
		return out
	}
	def := extract(renderMarkdownToolbar(t, pongo2.Context{"toolbar_label": "Description"}))
	blk := extract(renderMarkdownToolbar(t, pongo2.Context{"toolbarVariant": "block"}))
	if len(def) != 7 {
		t.Fatalf("default variant has %d formatting buttons, want 7", len(def))
	}
	if len(blk) != len(def) {
		t.Fatalf("block variant has %d buttons, want %d", len(blk), len(def))
	}
	for i := range def {
		if def[i] != blk[i] {
			t.Errorf("button %d: block %+v, default %+v", i, blk[i], def[i])
		}
	}
}

func TestMarkdownToolbarBlockVariantIsARovingToolbar(t *testing.T) {
	out := renderMarkdownToolbar(t, pongo2.Context{"toolbarVariant": "block"})
	for _, want := range []string{`role="toolbar"`, `data-note-context-toolbar`, `aria-disabled`, "formatCurrent('bold')"} {
		if !strings.Contains(out, want) {
			t.Errorf("block variant lacks %q", want)
		}
	}
	if strings.Contains(out, ":disabled") || strings.Contains(out, " disabled") {
		t.Error("block variant must use aria-disabled, never disabled")
	}
}
