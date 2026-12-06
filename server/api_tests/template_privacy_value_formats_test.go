package api_tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"mahresources/application_context"
	"mahresources/models/types"
	"mahresources/server/api_handlers"
)

// TestPrivacyPreviewKeepsIssuedTextThroughValueFormats: a value format must not
// reshape an issued URL alias or Placeholder into text that Draft validation no
// longer recognizes, while an ordinary value is still formatted.
func TestPrivacyPreviewKeepsIssuedTextThroughValueFormats(t *testing.T) {
	privacy := application_context.NewTemplatePrivacy("vf")
	f := newToolFixture(t, nil, func(c *api_handlers.TemplateRunToolsConfig, f *toolFixture) {
		u, _ := url.Parse("https://secret.example.org/private/path")
		link := types.URL(*u)
		f.child.URL = &link
		if err := f.tc.DB.Save(f.child).Error; err != nil {
			t.Fatal(err)
		}
		c.Privacy = privacy
	})
	content := `<p>[property path="URL" format="host"]|[property path="URL" format="upper"]|[property path="Name" format="truncate" length="3"]|[meta path="n" inline="true" format="compact"]</p>`
	out := f.call(t, "preview", map[string]any{"field": "CustomHeader", "content": content})
	if out.IsError {
		t.Fatal(out.Text)
	}
	html := decode(t, payload(t, out))["html"].(string)
	if strings.Contains(html, "secret") || strings.Contains(html, "Child") {
		t.Fatalf("a real value reached the preview: %s", html)
	}
	if strings.Contains(html, "placeholder.invalid|") || strings.Contains(html, "PLACEHOLDER") {
		t.Errorf("an issued alias was reshaped: %s", html)
	}
	parts := strings.Split(strings.TrimSuffix(strings.TrimPrefix(html, "<p>"), "</p>"), "|")
	if len(parts) != 4 {
		t.Fatalf("parts: %q", html)
	}
	for i, p := range parts[:3] {
		if _, issued := privacy.ContainsIssued(p); !issued {
			t.Errorf("part %d (%q) is no longer recognized as issued", i, p)
		}
	}
	// A preserved number is still formatted.
	// The Meta number is a float64 (12345678901234567168), so this is exact.
	if parts[3] != "12345678.9T" {
		t.Errorf("compact on a preserved number: %q", parts[3])
	}
}

// TestPrivacyDraftRefusesFormattedIssuedText runs the outbound path: a preview
// that formats a protected URL, Name and Meta value is submitted as a Draft,
// and the run refuses it because the issued text survived the formats.
func TestPrivacyDraftRefusesFormattedIssuedText(t *testing.T) {
	f := newPrivacyFixture(t)
	childID := f.child.ID
	content := `[property path="URL" format="host"]|[property path="Name" format="upper"]|[property path="Name" format="truncate" length="4"]|[meta path="READABLE_META_KEY" inline="true" format="title"]`
	f.script = func(n int, req map[string]any) map[string]any {
		switch n {
		case 1:
			return chatToolCalls(call("p1", "preview", map[string]any{"field": "CustomHeader", "content": content, "entityType": "group", "entityId": childID}))
		case 2:
			var res map[string]any
			body := f.toolResults()["p1"]
			body = body[strings.Index(body, "{") : strings.LastIndex(body, "}")+1] // drop the result envelope
			if err := json.Unmarshal([]byte(body), &res); err != nil {
				t.Errorf("preview result: %v %q", err, f.toolResults()["p1"])
			}
			html, _ := res["html"].(string)
			// One Draft per formatted value, so each must be recognized on
			// its own.
			parts := strings.Split(html, "|")
			if len(parts) != 4 {
				t.Errorf("preview parts: %q", html)
			}
			var calls []map[string]string
			for i, p := range parts {
				calls = append(calls, call(fmt.Sprintf("s%d", i), "submit", map[string]any{"fields": map[string]string{"CustomCSS": "/* " + p + " */"}}))
			}
			return chatToolCalls(calls...)
		default:
			return chatToolCalls(call("done", "submit", map[string]any{"fields": map[string]string{"CustomCSS": ".a{}"}, "done": true}))
		}
	}
	f.install(t, "harness")
	res := f.generate(t, "/v1/category/generateTemplate", nil)
	if res.code != http.StatusOK {
		t.Fatalf("run: %d %.300s", res.code, res.body)
	}
	results := f.toolResults()
	for _, p := range f.protected {
		if strings.Contains(results["p1"], p) {
			t.Fatalf("the preview sent %s: %s", p, results["p1"])
		}
	}
	for i := 0; i < 4; i++ {
		id := fmt.Sprintf("s%d", i)
		if !strings.Contains(results[id], "refused: contains the Placeholder") {
			t.Errorf("Draft %s carrying formatted issued text was accepted: %q (preview %q)", id, results[id], results["p1"])
		}
	}
}
