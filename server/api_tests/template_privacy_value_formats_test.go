package api_tests

import (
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
	if parts[3] != "12345678.9T" && !strings.HasSuffix(parts[3], "T") {
		t.Errorf("compact on a preserved number: %q", parts[3])
	}
}
