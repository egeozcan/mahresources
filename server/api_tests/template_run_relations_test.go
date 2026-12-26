package api_tests

import (
	"strings"
	"testing"

	"mahresources/application_context"
	"mahresources/models"
	"mahresources/server/api_handlers"
)

// The preview tool shows the owner of a resource's owner as the page does, and
// under Privacy mode as a placeholder.
func TestToolPreviewLoadsTheOwnersOwner(t *testing.T) {
	const content = `[property path="Owner.Name"]|[property path="Owner.Owner.Name"]|[property path="Owner.Owner.Category.Name"]`
	for _, private := range []bool{false, true} {
		var privacy *application_context.TemplatePrivacy
		if private {
			privacy = application_context.NewTemplatePrivacy("rel")
		}
		var resourceID uint
		f := newToolFixture(t, nil, func(c *api_handlers.TemplateRunToolsConfig, f *toolFixture) {
			category := &models.Category{Name: "TopCategory"}
			mkSim(t, f.tc, category)
			top := &models.Group{Name: "SecretTop", CategoryId: &category.ID}
			mkSim(t, f.tc, top)
			middle := &models.Group{Name: "SecretMiddle", OwnerId: &top.ID}
			mkSim(t, f.tc, middle)
			resource := &models.Resource{Name: "SecretFile", OwnerId: &middle.ID, Hash: "h-toolrel", Location: "toolrel.jpg"}
			mkSim(t, f.tc, resource)
			resourceID, c.Privacy = resource.ID, privacy
		})
		out := f.call(t, "preview", map[string]any{"field": "CustomHeader", "content": content, "entityType": "resource", "entityId": resourceID})
		if out.IsError {
			t.Fatal(out.Text)
		}
		parts := strings.Split(decode(t, payload(t, out))["html"].(string), "|")
		if len(parts) != 3 || parts[2] != "TopCategory" {
			t.Fatalf("private %t: %q", private, parts)
		}
		if !private {
			if parts[0] != "SecretMiddle" || parts[1] != "SecretTop" {
				t.Errorf("%q", parts)
			}
			continue
		}
		for _, part := range parts[:2] {
			if _, issued := privacy.ContainsIssued(part); !issued || strings.Contains(part, "Secret") {
				t.Errorf("not masked: %q", part)
			}
		}
	}
}
