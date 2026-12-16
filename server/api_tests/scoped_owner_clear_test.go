package api_tests

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"mahresources/models"
)

// #104: a group-limited user must not be able to leave a group or note with no
// owner, and saving its scope root (whose parent it cannot see) must keep that
// parent rather than clear it or fail.
func TestScopedOwnerClearOverHTTP(t *testing.T) {
	checkScopedOwnerClearOverHTTP(t, setupAuthEnv(t))
}

func checkScopedOwnerClearOverHTTP(t *testing.T, tc *TestContext) {
	t.Helper()
	p := &models.Group{Name: "oc-parent"}
	tc.DB.Create(p)
	pID := p.ID
	r := &models.Group{Name: "oc-root", OwnerId: &pID}
	tc.DB.Create(r)
	rID := r.ID
	c := &models.Group{Name: "oc-child", OwnerId: &rID}
	tc.DB.Create(c)
	n := &models.Note{Name: "oc-note", OwnerId: &rID}
	tc.DB.Create(n)

	res0 := &models.Resource{Name: "oc-resource", OwnerId: &rID, Hash: "oc-resource-hash", HashType: "SHA1", Location: "/oc-resource"}
	tc.DB.Create(res0)

	bearer := scopedUserBearer(t, tc, r.ID)
	jsonH := map[string]string{"Accept": "application/json", "Content-Type": "application/json", "Authorization": bearer}
	formH := map[string]string{"Accept": "application/json", "Content-Type": "application/x-www-form-urlencoded", "Authorization": bearer}
	ownerOf := func(table string, id uint) *uint {
		var row struct{ OwnerId *uint }
		tc.DB.Table(table).Select("owner_id").Where("id = ?", id).Scan(&row)
		return row.OwnerId
	}
	wantOwner := func(what, table string, id, want uint) {
		t.Helper()
		if got := ownerOf(table, id); got == nil || *got != want {
			t.Fatalf("%s: owner of %s %d = %v, want %d", what, table, id, got, want)
		}
	}
	form := func(path string, v url.Values) *http.Response {
		rr := doReq(tc, http.MethodPost, path, formH, nil, strings.NewReader(v.Encode()))
		return rr.Result()
	}

	// The scope root saves, by form and by JSON, and keeps its parent.
	if res := form("/v1/group", url.Values{"ID": {fmt.Sprint(r.ID)}, "Name": {"oc-root-form"}}); res.StatusCode != http.StatusOK {
		t.Fatalf("form save of the scope root = %d", res.StatusCode)
	}
	wantOwner("form save", "groups", r.ID, p.ID)
	rr := doReq(tc, http.MethodPost, "/v1/group", jsonH, nil, strings.NewReader(fmt.Sprintf(`{"ID":%d,"Name":"oc-root-json"}`, r.ID)))
	if rr.Code != http.StatusOK {
		t.Fatalf("JSON save of the scope root = %d %s", rr.Code, rr.Body.String())
	}
	wantOwner("JSON save", "groups", r.ID, p.ID)

	// An explicit empty owner is refused, on the scope root, a child and a note.
	for _, tcase := range []struct {
		what, path, table string
		id, want          uint
	}{
		{"scope root", "/v1/group", "groups", r.ID, p.ID},
		{"child group", "/v1/group", "groups", c.ID, r.ID},
		{"note", "/v1/note", "notes", n.ID, r.ID},
		{"resource", "/v1/resource/edit", "resources", res0.ID, r.ID},
	} {
		res := form(tcase.path, url.Values{"ID": {fmt.Sprint(tcase.id)}, "Name": {"oc-x"}, "ownerId": {""}})
		if res.StatusCode != http.StatusForbidden {
			t.Errorf("%s: an empty ownerId answered %d, want exactly 403", tcase.what, res.StatusCode)
		}
		wantOwner(tcase.what+" with ownerId=", tcase.table, tcase.id, tcase.want)
	}

	// An unscoped admin may still clear an owner.
	adminBearer := unscopedAdminBearer(t, tc)
	adminForm := func(path string, v url.Values) *http.Response {
		h := map[string]string{"Accept": "application/json", "Content-Type": "application/x-www-form-urlencoded", "Authorization": adminBearer}
		return doReq(tc, http.MethodPost, path, h, nil, strings.NewReader(v.Encode())).Result()
	}
	ag := &models.Group{Name: "oc-admin-group", OwnerId: &rID}
	tc.DB.Create(ag)
	an := &models.Note{Name: "oc-admin-note", OwnerId: &rID}
	tc.DB.Create(an)
	for _, a := range []struct {
		path, table string
		id          uint
	}{{"/v1/group", "groups", ag.ID}, {"/v1/note", "notes", an.ID}} {
		if res := adminForm(a.path, url.Values{"ID": {fmt.Sprint(a.id)}, "Name": {"oc-admin"}, "ownerId": {""}}); res.StatusCode != http.StatusOK {
			t.Errorf("admin clear of %s %d answered %d, want 200", a.table, a.id, res.StatusCode)
		}
		if got := ownerOf(a.table, a.id); got != nil {
			t.Errorf("admin clear of %s %d left owner %d", a.table, a.id, *got)
		}
	}

	// The edit page of the scope root posts no owner field, so saving it keeps
	// the parent; a child's edit page still offers one.
	page := func(id uint) string {
		rr := doReq(tc, http.MethodGet, fmt.Sprintf("/group/edit?id=%d", id), map[string]string{"Accept": "text/html", "Authorization": bearer}, nil, nil)
		if rr.Code != http.StatusOK {
			t.Fatalf("GET /group/edit?id=%d = %d", id, rr.Code)
		}
		return rr.Body.String()
	}
	if body := page(r.ID); strings.Contains(body, `name="ownerId"`) {
		t.Error("the scope root's edit page posts an ownerId field, which a save would send empty")
	}
	if body := page(c.ID); !strings.Contains(body, `name="ownerId"`) {
		t.Error("a child group's edit page lost its ownerId field")
	}
}
