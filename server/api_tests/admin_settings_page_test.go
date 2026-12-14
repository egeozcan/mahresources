package api_tests

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"mahresources/application_context"
)

// Every registered runtime setting renders exactly once, as a row inside one
// of the page's sections, and every section id is unique.
func TestAdminSettingsPage_EveryRuntimeKeyOnceInASection(t *testing.T) {
	tc := SetupTestEnv(t)
	code, body := tc.getHTML(t, "/admin/settings")
	if code != http.StatusOK {
		t.Fatalf("GET /admin/settings = %d", code)
	}
	sections := regexp.MustCompile(`<section id="section-([a-z-]+)" data-settings-section="([a-z-]+)"`).FindAllStringSubmatch(body, -1)
	seen := map[string]bool{}
	for _, m := range sections {
		if m[1] != m[2] {
			t.Errorf("section id %q and data-settings-section %q differ", m[1], m[2])
		}
		if seen[m[1]] {
			t.Errorf("section %q rendered twice", m[1])
		}
		seen[m[1]] = true
	}
	for _, want := range []string{"uploads", "downloads", "ai", "index-builds", "restart"} {
		if !seen[want] {
			t.Errorf("no section %q", want)
		}
	}
	// Split the page into section bodies so a row can be placed.
	starts := regexp.MustCompile(`<section id="section-`).FindAllStringIndex(body, -1)
	// A row is inside a section when the nearest section start before it has
	// not been closed yet (sections do not nest).
	inSection := func(idx int) bool {
		last := -1
		for _, s := range starts {
			if s[0] < idx {
				last = s[0]
			}
		}
		if last < 0 {
			return false
		}
		closeAt := strings.Index(body[last:], "</section>")
		return closeAt >= 0 && last+closeAt > idx
	}
	for key, spec := range application_context.BuildSpecsExported() {
		if spec.Group == application_context.GroupAI {
			continue
		}
		needle := `data-setting-key="` + key + `"`
		if n := strings.Count(body, needle); n != 1 {
			t.Errorf("%s: %d rows, want 1", key, n)
			continue
		}
		if !inSection(strings.Index(body, needle)) {
			t.Errorf("%s: row is not inside a section", key)
		}
	}
}

// The row component comes from the bundle (Alpine.data). An inline
// window.settingRow left behind would shadow it with the old behaviour.
func TestAdminSettingsPage_NoInlineSettingRow(t *testing.T) {
	tc := SetupTestEnv(t)
	_, body := tc.getHTML(t, "/admin/settings")
	for _, stale := range []string{"window.settingRow", "function settingRow"} {
		if strings.Contains(body, stale) {
			t.Errorf("page still defines %s inline", stale)
		}
	}
}

// More detail and the AI additions use <summary>/<p>, never new headings:
// only h2 section headings and the AI keys h3 sit under the page h1.
func TestAdminSettingsPage_NoNewHeadingLevels(t *testing.T) {
	tc := SetupTestEnv(t)
	_, body := tc.getHTML(t, "/admin/settings")
	if n := strings.Count(body, "<h1"); n != 1 {
		t.Errorf("%d h1 elements, want 1", n)
	}
	for _, tag := range []string{"<h4", "<h5", "<h6"} {
		if strings.Contains(body, tag) {
			t.Errorf("page has a %s heading", tag)
		}
	}
}
