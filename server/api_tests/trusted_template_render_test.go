package api_tests

import (
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"mahresources/models"
)

var trustedTemplateSeq atomic.Int64

// renderAsTemplate renders text through a template slot (a Note Type's or a
// Category's CustomHeader) on the entity's detail page, as bearer, and returns
// the rendered slot. A template is trusted content, so its [mrql], [using] and
// related shortcodes run as the viewer: the surface for checking that the
// query executor confines them to the viewer's subtree. A Description is
// untrusted under -auth and runs no query at all (#106).
func renderAsTemplate(t *testing.T, tc *TestContext, bearer, entity string, id uint, text string) string {
	t.Helper()
	// Tags, not plain text: the page also carries the header's source in a JSON
	// blob, where '<' is written \u003c, so only the rendered slot matches.
	const start, end = `<i data-tpl-probe="start"></i>`, `<i data-tpl-probe="end"></i>`
	header := start + text + end
	name := fmt.Sprintf("trusted-probe-%d", trustedTemplateSeq.Add(1))
	switch entity {
	case "note":
		nt := &models.NoteType{Name: name, CustomHeader: header}
		if err := tc.DB.Create(nt).Error; err != nil {
			t.Fatalf("create note type: %v", err)
		}
		if err := tc.DB.Model(&models.Note{}).Where("id = ?", id).Update("note_type_id", nt.ID).Error; err != nil {
			t.Fatalf("set note type: %v", err)
		}
	case "group":
		cat := &models.Category{Name: name, CustomHeader: header}
		if err := tc.DB.Create(cat).Error; err != nil {
			t.Fatalf("create category: %v", err)
		}
		if err := tc.DB.Model(&models.Group{}).Where("id = ?", id).Update("category_id", cat.ID).Error; err != nil {
			t.Fatalf("set category: %v", err)
		}
	default:
		t.Fatalf("renderAsTemplate: unsupported entity %q", entity)
	}
	headers := map[string]string{"Accept": "text/html"}
	if bearer != "" {
		headers["Authorization"] = bearer
	}
	rr := doReq(tc, http.MethodGet, fmt.Sprintf("/%s?id=%d", entity, id), headers, nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /%s?id=%d: expected 200, got %d", entity, id, rr.Code)
	}
	body := rr.Body.String()
	i := strings.Index(body, start)
	if i < 0 {
		t.Fatalf("template slot not found on the %s page", entity)
	}
	rest := body[i+len(start):]
	j := strings.Index(rest, end)
	if j < 0 {
		t.Fatalf("template slot end not found on the %s page", entity)
	}
	return rest[:j]
}
