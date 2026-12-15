package template_handlers

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/flosch/pongo2/v8"
	"mahresources/server/template_handlers/loaders"
	"mahresources/server/template_handlers/template_filters"
)

func TestShippedTemplatesParse(t *testing.T) {
	t.Chdir("../..")
	page := template_filters.NewSet("page", loaders.MustNewLocalFileSystemLoader("./templates", nil))
	body := template_filters.NewSet("body", loaders.MustNewLocalFileSystemLoader("./templates", map[string]string{"/base.tpl": "/bodyOnly.tpl"}))

	err := fs.WalkDir(os.DirFS("templates"), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(name, ".tpl") {
			return nil
		}
		if _, err := page.FromFile(name); err != nil {
			t.Errorf("page %s: %v", name, err)
		}
		// The share server has its own layout and never serves .body requests.
		if !strings.HasPrefix(name, "shared/") {
			if _, err := body.FromFile(name); err != nil {
				t.Errorf("body %s: %v", name, err)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestRenderTemplateRedirectOnlyLocal(t *testing.T) {
	t.Chdir("../..")
	serve := func(v string) *httptest.ResponseRecorder {
		h := RenderTemplate("partials/form/autocompleter.tpl", func(*http.Request) pongo2.Context {
			return pongo2.Context{"_redirect": v, "id": "x"}
		})
		rr := httptest.NewRecorder()
		h(rr, httptest.NewRequest("GET", "/partials/autocompleter", nil))
		return rr
	}
	for _, v := range []string{"https://evil.example", "//evil.example", "http:/evil.example", "/\\evil.example"} {
		if rr := serve(v); rr.Code == http.StatusFound || rr.Header().Get("Location") != "" {
			t.Errorf("%q: code=%d Location=%q", v, rr.Code, rr.Header().Get("Location"))
		}
	}
	if rr := serve("/notes?page=2"); rr.Code != http.StatusFound || rr.Header().Get("Location") != "/notes?page=2" {
		t.Errorf("local: %d %q", rr.Code, rr.Header().Get("Location"))
	}
}
