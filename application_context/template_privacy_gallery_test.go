package application_context

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"mahresources/models"
	"mahresources/shortcodes"
)

// [gallery query=] and [thumbnail] in a Privacy-mode preview: names and hashes
// are masked in the tiles, the picture and their addresses, and the guard does
// not trip on what is left.
func TestPrivacyModeMasksGalleryAndThumbnail(t *testing.T) {
	ctx := context.Background()
	p := NewTemplatePrivacy("gal")
	raw := &shortcodes.QueryResult{EntityType: "resource", Mode: "flat", Items: []shortcodes.QueryResultItem{
		{EntityType: "resource", EntityID: 17, Entity: &models.Resource{ID: 17, Name: "SECRET_TILE_NAME", Hash: "SECRETHASH17", ContentType: "image/png", Width: 4000, Height: 3000}},
	}}
	executor := func(c context.Context, _ string, _ shortcodes.QueryOptions) (*shortcodes.QueryResult, error) {
		return p.QueryResult(c, raw)
	}
	target, err := p.Entity(ctx, &models.Resource{ID: 42, Name: "SECRET_TARGET_NAME", Hash: "SECRETHASH42", Width: 4000, Height: 3000})
	if err != nil {
		t.Fatal(err)
	}
	out := shortcodes.Process(ctx, `[thumbnail][gallery query="type = resource"]`,
		shortcodes.MetaShortcodeContext{EntityType: "resource", EntityID: 42, Entity: target}, nil, executor)
	for _, secret := range []string{"SECRET_TILE_NAME", "SECRET_TARGET_NAME", "SECRETHASH17", "SECRETHASH42"} {
		if strings.Contains(out, secret) {
			t.Errorf("%q survived masking: %s", secret, out)
		}
	}
	for _, want := range []string{`class="mr-thumbnail"`, "/v1/resource/preview?id=42&amp;height=96", "data-lightbox-item", "/v1/resource/preview?id=17&amp;width=96"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q: %s", want, out)
		}
	}
	payload, _ := json.Marshal(map[string]string{"html": out})
	if err := p.CheckOutbound(ctx, payload); err != nil {
		t.Fatalf("the masked pictures tripped the guard: %v", err)
	}
}
