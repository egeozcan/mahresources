package plugin_system

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"mahresources/auth"
)

var htmlButtonTagRE = regexp.MustCompile(`(?i)<button\b[^>]*>`)

func TestBundledMetaEditors_EscapeXSSPayloads(t *testing.T) {
	pm := enableAllBundledPlugins(t)

	adminCtx := auth.WithPrincipal(context.Background(), &auth.Principal{Role: "admin", UserID: 1})
	xssPayload := `<script>alert("xss")</script>" onclick="alert(1)" [plugin:evil:x]`

	cases := []struct {
		editorType string
		value      any
	}{
		{
			editorType: "plugin:meta-editors:star-rating",
			value:      4,
		},
		{
			editorType: "plugin:meta-editors:color-swatch",
			value:      xssPayload,
		},
		{
			editorType: "plugin:meta-editors:geo-coords",
			value:      map[string]any{"lat": xssPayload, "lng": xssPayload},
		},
		{
			editorType: "plugin:meta-editors:tag-chips",
			value:      []any{xssPayload},
		},
	}

	for _, tc := range cases {
		t.Run(tc.editorType, func(t *testing.T) {
			res, err := pm.RenderMetaEditor(adminCtx, "meta-editors", tc.editorType, MetaEditorRenderContext{
				Value:      tc.value,
				FieldPath:  xssPayload,
				FieldLabel: xssPayload,
				EditorID:   "pme_xss_1",
				Mode:       "schema",
			})
			if err != nil {
				t.Fatalf("RenderMetaEditor(%s): %v", tc.editorType, err)
			}
			for _, forbidden := range []string{"<script>", `onclick="alert`, "[plugin:evil:x]"} {
				if strings.Contains(res.HTML, forbidden) {
					t.Errorf("rendered HTML for %s leaked unescaped %q:\n%s", tc.editorType, forbidden, res.HTML)
				}
			}
			// Every button inside a metadata editor must carry type="button" so it never submits the entity form.
			for _, tag := range htmlButtonTagRE.FindAllString(res.HTML, -1) {
				if !strings.Contains(strings.ToLower(tag), `type="button"`) {
					t.Errorf("rendered HTML for %s contains a <button> without type=\"button\": %s", tc.editorType, tag)
				}
			}
		})
	}
}
