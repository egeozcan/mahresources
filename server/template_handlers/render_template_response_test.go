package template_handlers

import (
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"

	"github.com/flosch/pongo2/v4"
	"mahresources/constants"
)

func TestRenderTemplateSkipsUnusedPage(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("templates", 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("templates/error.tpl", []byte("error {{ message }}"), 0644); err != nil {
		t.Fatal(err)
	}
	// The page is intentionally absent. Parsing it before choosing the
	// response would fail even though all these responses are available.
	for _, tc := range []struct {
		path, accept string
		context      pongo2.Context
		status       int
		contentType  string
		body         string
	}{
		{"/items.json", "", pongo2.Context{"message": "ok"}, 200, constants.JSON, "{\"message\":\"ok\"}\n"},
		{"/items", constants.JSON, pongo2.Context{"message": "bad", "_statusCode": 400}, 400, constants.JSON, "{\"message\":\"bad\"}\n"},
		{"/missing", "", pongo2.Context{"message": "missing", "_statusCode": 404}, 404, constants.HTML, "error missing"},
		{"/old", "", pongo2.Context{"_redirect": "/items"}, 302, "", ""},
	} {
		t.Run(tc.path, func(t *testing.T) {
			h := RenderTemplate("absent.tpl", func(*http.Request) pongo2.Context { return tc.context })
			req := httptest.NewRequest("GET", tc.path, nil)
			req.Header.Set("Accept", tc.accept)
			rr := httptest.NewRecorder()
			h(rr, req)
			if rr.Code != tc.status {
				t.Fatalf("status %d, want %d", rr.Code, tc.status)
			}
			if tc.status == http.StatusFound {
				if got := rr.Header().Get("Location"); got != "/items" {
					t.Errorf("redirect to %q", got)
				}
			} else if rr.Header().Get("Content-Type") != tc.contentType || rr.Body.String() != tc.body {
				t.Errorf("got %q %q, want %q %q", rr.Header().Get("Content-Type"), rr.Body, tc.contentType, tc.body)
			}
		})
	}
}

func TestRenderTemplateKeepsFormAndReloadsLayout(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("templates", 0755); err != nil {
		t.Fatal(err)
	}
	write := func(name, contents string) {
		t.Helper()
		if err := os.WriteFile("templates/"+name, []byte(contents), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("form.tpl", `{% extends "/base.tpl" %}{% block body %}{{ value }}{% endblock %}`)
	write("base.tpl", "full {% block body %}{% endblock %}")
	write("bodyOnly.tpl", "{% block body %}{% endblock %}")
	h := RenderTemplate("form.tpl", func(r *http.Request) pongo2.Context {
		return pongo2.Context{"value": r.URL.Query().Get("value"), "_statusCode": 400, "_statusKeepsPage": true}
	})
	check := func(path, want string) {
		rr := httptest.NewRecorder()
		h(rr, httptest.NewRequest("GET", path, nil))
		if rr.Code != 400 || rr.Body.String() != want {
			t.Errorf("%s got %d %q, want 400 %q", path, rr.Code, rr.Body, want)
		}
	}
	var wg sync.WaitGroup
	wg.Go(func() { check("/form?value=one", "full one") })
	wg.Go(func() { check("/form?value=two", "full two") })
	wg.Go(func() { check("/form.body?value=three", "three") })
	wg.Wait()
	write("base.tpl", "edited {% block body %}{% endblock %}")
	check("/form?value=four", "edited four")
}

func BenchmarkRenderTemplateResourceListJSON(b *testing.B) {
	b.Chdir("../..")
	h := RenderTemplate("listResources.tpl", func(*http.Request) pongo2.Context {
		return pongo2.Context{"resources": []string{}}
	})
	req := httptest.NewRequest("GET", "/resources.json", nil)
	b.ReportAllocs()
	for b.Loop() {
		rr := httptest.NewRecorder()
		h(rr, req)
		if rr.Code != 200 || rr.Body.String() != "{\"resources\":[]}\n" {
			b.Fatalf("got %d %q", rr.Code, rr.Body)
		}
	}
}
