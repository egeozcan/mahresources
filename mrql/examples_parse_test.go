package mrql

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every complete MRQL query shown to readers must parse and validate. Sources:
//   - untyped ``` fences in docs-site/docs/features/mrql*.md and the generated
//     skills reference, when the block's first non-empty line starts with
//     "type =" / "type=". A block preceded by <!-- mrql:not-a-query --> is
//     skipped. Inside a counted block, every line starting with "type" is a
//     query; other lines (comments, fragments) are ignored.
//   - <code data-mrql-example> elements in templates/mrql.tpl (HTML entities
//     decoded), for complete queries only; fragments stay unmarked.
//
// $params are bound to nothing: Parse and Validate do not need values.

var (
	exampleFence   = regexp.MustCompile("(?ms)^```([^\n]*)\n(.*?)^```")
	exampleTplCode = regexp.MustCompile(`(?s)<code[^>]*\bdata-mrql-example\b[^>]*>(.*?)</code>`)
	// Trailing "   # note" annotations are prose, not MRQL (the language has no comments).
	exampleComment  = regexp.MustCompile(`\s+#\s.*$`)
	exampleOptOut   = "<!-- mrql:not-a-query -->"
	exampleEntities = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&", "&quot;", `"`, "&#39;", "'", "&mdash;", "-")
)

type mrqlExample struct {
	src  string
	line int
	q    string
}

func isExampleQueryStart(s string) bool {
	s = strings.TrimSpace(s)
	return strings.HasPrefix(s, "type =") || strings.HasPrefix(s, "type=")
}

func fenceExamples(t *testing.T, path string) []mrqlExample {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	text := string(raw)
	var out []mrqlExample
	for _, m := range exampleFence.FindAllStringSubmatchIndex(text, -1) {
		lang := strings.TrimSpace(text[m[2]:m[3]])
		body := text[m[4]:m[5]]
		if lang != "" {
			continue
		}
		before := strings.TrimRight(text[:m[0]], " \t\r\n")
		if strings.HasSuffix(before, exampleOptOut) {
			continue
		}
		first := ""
		for _, l := range strings.Split(body, "\n") {
			if strings.TrimSpace(l) != "" {
				first = l
				break
			}
		}
		if !isExampleQueryStart(first) {
			continue
		}
		startLine := strings.Count(text[:m[4]], "\n") + 1
		for i, l := range strings.Split(body, "\n") {
			if !isExampleQueryStart(l) || strings.Contains(l, "<") {
				continue
			}
			out = append(out, mrqlExample{src: filepath.Base(path), line: startLine + i, q: strings.TrimSpace(exampleComment.ReplaceAllString(l, ""))})
		}
	}
	return out
}

func templateExamples(t *testing.T, path string) []mrqlExample {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	text := string(raw)
	var out []mrqlExample
	for _, m := range exampleTplCode.FindAllStringSubmatchIndex(text, -1) {
		q := strings.TrimSpace(exampleEntities.Replace(text[m[2]:m[3]]))
		out = append(out, mrqlExample{src: filepath.Base(path), line: strings.Count(text[:m[0]], "\n") + 1, q: q})
	}
	return out
}

func TestDocumentedMRQLExamplesParseAndValidate(t *testing.T) {
	root := ".."
	var all []mrqlExample
	docs, err := filepath.Glob(filepath.Join(root, "docs-site", "docs", "features", "mrql*.md"))
	if err != nil || len(docs) == 0 {
		t.Fatalf("no docs-site mrql pages found: %v", err)
	}
	for _, d := range docs {
		all = append(all, fenceExamples(t, d)...)
	}
	all = append(all, fenceExamples(t, filepath.Join(root, "skills", "mahresources-mrql", "references", "language.md"))...)
	all = append(all, templateExamples(t, filepath.Join(root, "templates", "mrql.tpl"))...)

	if len(all) < 40 {
		t.Fatalf("only %d examples extracted; the extractor is probably broken", len(all))
	}
	for _, ex := range all {
		q, err := Parse(ex.q)
		if err != nil {
			t.Errorf("%s:%d parse: %v\n  %s", ex.src, ex.line, err, ex.q)
			continue
		}
		if err := Validate(q); err != nil {
			t.Errorf("%s:%d validate: %v\n  %s", ex.src, ex.line, err, ex.q)
		}
	}
}
