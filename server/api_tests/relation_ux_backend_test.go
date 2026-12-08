package api_tests

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"mahresources/application_context"
	"mahresources/models"
)

// relUX is the Person/Company graph the relations UX tests read: Alice works at
// Acme (auto-created reverse: Acme employs Alice), Acme sponsors Alice (a type
// with no reverse), and Loner has no category.
type relUX struct {
	person, company            *models.Category
	worksAt, employs, sponsors *models.GroupRelationType
	alice, acme, loner         *models.Group
	forward, reverse, oneWay   *models.GroupRelation
}

func buildRelUX(t *testing.T, tc *TestContext) *relUX {
	t.Helper()
	w := &relUX{}
	mk := func(v any) {
		t.Helper()
		if err := tc.DB.Create(v).Error; err != nil {
			t.Fatalf("create %T: %v", v, err)
		}
	}
	// The test environment seeds some default categories; reuse them by name.
	w.person, w.company = &models.Category{Name: "Person"}, &models.Category{Name: "Company"}
	for _, c := range []*models.Category{w.person, w.company} {
		if err := tc.DB.Where("name = ?", c.Name).FirstOrCreate(c).Error; err != nil {
			t.Fatal(err)
		}
	}
	w.worksAt = &models.GroupRelationType{Name: "works at", FromCategoryId: &w.person.ID, ToCategoryId: &w.company.ID}
	w.employs = &models.GroupRelationType{Name: "employs", FromCategoryId: &w.company.ID, ToCategoryId: &w.person.ID}
	w.sponsors = &models.GroupRelationType{Name: "sponsors", FromCategoryId: &w.company.ID, ToCategoryId: &w.person.ID}
	mk(w.worksAt)
	mk(w.employs)
	mk(w.sponsors)
	w.worksAt.BackRelationId, w.employs.BackRelationId = &w.employs.ID, &w.worksAt.ID
	for _, rt := range []*models.GroupRelationType{w.worksAt, w.employs} {
		if err := tc.DB.Save(rt).Error; err != nil {
			t.Fatal(err)
		}
	}
	w.alice = &models.Group{Name: "Alice Moreau", CategoryId: &w.person.ID}
	w.acme = &models.Group{Name: "Acme Robotics", CategoryId: &w.company.ID}
	w.loner = &models.Group{Name: "Loner"}
	mk(w.alice)
	mk(w.acme)
	mk(w.loner)
	edge := func(from, to *models.Group, typ *models.GroupRelationType, name string) *models.GroupRelation {
		r := &models.GroupRelation{Name: name, FromGroupId: &from.ID, ToGroupId: &to.ID, RelationTypeId: &typ.ID}
		mk(r)
		return r
	}
	w.forward = edge(w.alice, w.acme, w.worksAt, "Since 2021")
	w.reverse = edge(w.acme, w.alice, w.employs, "")
	w.oneWay = edge(w.acme, w.alice, w.sponsors, "")
	return w
}

func getJSON(t *testing.T, tc *TestContext, path string) map[string]any {
	t.Helper()
	rr := tc.requestWithAccept(http.MethodGet, path, "application/json", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("GET %s = %d: %s", path, rr.Code, rr.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatalf("GET %s: %v\n%s", path, err, rr.Body.String())
	}
	return out
}

func sub(t *testing.T, m map[string]any, path ...string) any {
	t.Helper()
	var cur any = m
	for _, p := range path {
		obj, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = obj[p]
	}
	return cur
}

// failOnce makes the next update of group_relations fail, and reports whether it fired.
func failNextRelationUpdate(t *testing.T, db *gorm.DB) *atomic.Bool {
	t.Helper()
	fired := &atomic.Bool{}
	name := fmt.Sprintf("test:fail_relation_update_%s", t.Name())
	if err := db.Callback().Update().Before("gorm:update").Register(name, func(tx *gorm.DB) {
		if tx.Statement.Table == "group_relations" && fired.CompareAndSwap(false, true) {
			_ = tx.AddError(errors.New("forced relation write failure"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Callback().Update().Remove(name) })
	return fired
}

func postForm(tc *TestContext, target, accept string, form url.Values) (code int, location, body string) {
	rr := tc.requestWithAccept(http.MethodPost, target, accept, form.Encode())
	return rr.Code, rr.Header().Get("Location"), rr.Body.String()
}

func TestRelationEditFailureReturnsToTheEditFormWithTheTypedValues(t *testing.T) {
	tc := SetupTestEnv(t)
	w := buildRelUX(t, tc)
	fired := failNextRelationUpdate(t, tc.DB)

	redirect := fmt.Sprintf("/group?id=%d#relation-%d", w.alice.ID, w.forward.ID)
	code, location, _ := postForm(tc, "/v1/relation?redirect="+url.QueryEscape(redirect), browserAccept, url.Values{
		"ID": {fmt.Sprint(w.forward.ID)}, "Name": {"typed name"}, "Description": {"typed description"},
	})
	if !fired.Load() {
		t.Fatal("the forced update failure never fired: the test would pass for the wrong reason")
	}
	if code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", code)
	}
	loc, err := url.Parse(location)
	if err != nil {
		t.Fatal(err)
	}
	if loc.Path != "/relation/edit" {
		t.Fatalf("an edit failure went to %q, want /relation/edit (it used to open the create form)", loc.Path)
	}
	q := loc.Query()
	if q.Get("id") != fmt.Sprint(w.forward.ID) || q.Get("Name") != "typed name" || q.Get("Description") != "typed description" ||
		!strings.Contains(q.Get("Error"), "forced relation write failure") || q.Get("redirect") != redirect {
		t.Errorf("edit URL query = %v", q)
	}

	// Following the redirect renders the edit form with the typed values, not the saved ones.
	rr := tc.requestWithAccept(http.MethodGet, location, browserAccept, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("GET %s = %d", location, rr.Code)
	}
	body := rr.Body.String()
	for _, want := range []string{"typed name", "typed description", "forced relation write failure"} {
		if !strings.Contains(body, want) {
			t.Errorf("the edit form does not show %q", want)
		}
	}
	if strings.Contains(body, "Since 2021") {
		t.Error("the edit form shows the saved name beside the typed one")
	}
	// Positive control: without Error the saved values show.
	rr = tc.requestWithAccept(http.MethodGet, fmt.Sprintf("/relation/edit?id=%d", w.forward.ID), browserAccept, "")
	if !strings.Contains(rr.Body.String(), "Since 2021") {
		t.Error("the plain edit form lost the saved name")
	}
}

// R6-30: a JSON edit whose Name is "" or null keeps the saved name. If that request
// accepts HTML and the write fails, the redirect must not carry Name=, or the edit
// form shows a blank and saving it clears the name the request meant to keep.
func TestRelationJSONEditFailureRetryKeepsTheSavedName(t *testing.T) {
	for _, nameJSON := range []string{`""`, `null`} {
		t.Run(nameJSON, func(t *testing.T) {
			tc := SetupTestEnv(t)
			w := buildRelUX(t, tc)
			fired := failNextRelationUpdate(t, tc.DB)

			body := fmt.Sprintf(`{"ID":%d,"Name":%s,"Description":"typed description"}`, w.forward.ID, nameJSON)
			req, _ := http.NewRequest(http.MethodPost, "/v1/relation", strings.NewReader(body))
			req.Header.Set("Accept", browserAccept)
			req.Header.Set("Content-Type", "application/json")
			rr := httptest.NewRecorder()
			tc.Router.ServeHTTP(rr, req)
			if !fired.Load() {
				t.Fatal("the forced update failure never fired: the test would pass for the wrong reason")
			}
			if rr.Code != http.StatusSeeOther {
				t.Fatalf("status = %d, want 303", rr.Code)
			}
			location := rr.Header().Get("Location")
			loc, err := url.Parse(location)
			if err != nil {
				t.Fatal(err)
			}
			if loc.Query().Has("Name") {
				t.Errorf("the retry URL carries Name= for a request that kept the name: %s", location)
			}
			if loc.Query().Get("Description") != "typed description" {
				t.Errorf("the retry URL lost the description that was to be written: %s", location)
			}

			// The edit form shows the saved name; submitting it as a browser would
			// stores that name, it does not clear it.
			page := tc.requestWithAccept(http.MethodGet, location, browserAccept, "")
			if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "Since 2021") {
				t.Fatalf("the retry form does not show the saved name (status %d)", page.Code)
			}
			code, _, _ := postForm(tc, "/v1/relation", browserAccept, url.Values{
				"ID": {fmt.Sprint(w.forward.ID)}, "Name": {"Since 2021"}, "Description": {loc.Query().Get("Description")},
			})
			if code != http.StatusSeeOther && code != http.StatusOK {
				t.Fatalf("resubmitting the form = %d", code)
			}
			var stored models.GroupRelation
			if err := tc.DB.First(&stored, w.forward.ID).Error; err != nil {
				t.Fatal(err)
			}
			if stored.Name != "Since 2021" || stored.Description != "typed description" {
				t.Errorf("stored name %q description %q, want the kept name and the typed description", stored.Name, stored.Description)
			}
		})
	}
}

func TestRelationCreateFailureKeepsTodaysURLAndAddsASafeRedirect(t *testing.T) {
	tc := SetupTestEnv(t)
	w := buildRelUX(t, tc)
	dup := url.Values{
		"FromGroupId": {fmt.Sprint(w.alice.ID)}, "ToGroupId": {fmt.Sprint(w.acme.ID)},
		"GroupRelationTypeId": {fmt.Sprint(w.worksAt.ID)}, "Name": {"dup"}, "Description": {"d"},
	}

	_, plain, _ := postForm(tc, "/v1/relation", browserAccept, dup)
	loc, _ := url.Parse(plain)
	if loc.Path != "/relation/new" || loc.Query().Get("Error") == "" || loc.Query().Get("Name") != "dup" || loc.Query().Has("redirect") {
		t.Errorf("create failure without redirect: %s", plain)
	}

	target := fmt.Sprintf("/group?id=%d#relations", w.alice.ID)
	_, withRedirect, _ := postForm(tc, "/v1/relation?redirect="+url.QueryEscape(target), browserAccept, dup)
	loc, _ = url.Parse(withRedirect)
	if loc.Path != "/relation/new" || loc.Query().Get("redirect") != target {
		t.Errorf("create failure with redirect: %s", withRedirect)
	}

	for _, unsafe := range []string{"//evil.example/x", "https://evil.example/x", `/\evil.example`} {
		_, got, _ := postForm(tc, "/v1/relation?redirect="+url.QueryEscape(unsafe), browserAccept, dup)
		l, _ := url.Parse(got)
		if l.Query().Has("redirect") || strings.Contains(got, "evil.example") {
			t.Errorf("unsafe redirect %q reached the error URL: %s", unsafe, got)
		}
	}
}

func TestRelationWriteErrorsForJSONClientsAreUnchanged(t *testing.T) {
	tc := SetupTestEnv(t)
	w := buildRelUX(t, tc)
	failNextRelationUpdate(t, tc.DB)
	code, location, body := postForm(tc, "/v1/relation?redirect="+url.QueryEscape("/group?id=1"), "application/json", url.Values{
		"ID": {fmt.Sprint(w.forward.ID)}, "Name": {"x"},
	})
	if code != http.StatusBadRequest || location != "" || !strings.Contains(body, "forced relation write failure") {
		t.Errorf("JSON edit failure: %d %q %s", code, location, body)
	}
	code, location, body = postForm(tc, "/v1/relation", "application/json", url.Values{
		"FromGroupId": {fmt.Sprint(w.alice.ID)}, "ToGroupId": {fmt.Sprint(w.acme.ID)}, "GroupRelationTypeId": {fmt.Sprint(w.worksAt.ID)},
	})
	if code != http.StatusBadRequest || location != "" || body == "" {
		t.Errorf("JSON create failure: %d %q %s", code, location, body)
	}
}

// A safe explicit redirect wins before the Accept check; without one only HTML
// requests are redirected. The relation UX relies on both halves.
func TestRelationWriteRedirectNegotiationIsPinned(t *testing.T) {
	tc := SetupTestEnv(t)
	w := buildRelUX(t, tc)
	target := fmt.Sprintf("/group?id=%d#relations", w.alice.ID)

	code, location, _ := postForm(tc, "/v1/relation?redirect="+url.QueryEscape(target), "application/json", url.Values{
		"ID": {fmt.Sprint(w.forward.ID)}, "Name": {"renamed"},
	})
	if code != http.StatusSeeOther || location != target {
		t.Errorf("JSON request with a safe redirect: %d %q, want 303 to %q", code, location, target)
	}
	code, location, body := postForm(tc, "/v1/relation", "application/json", url.Values{
		"ID": {fmt.Sprint(w.forward.ID)}, "Name": {"renamed again"},
	})
	if code != http.StatusOK || location != "" || !strings.Contains(body, "renamed again") {
		t.Errorf("JSON request without a redirect: %d %q %s", code, location, body)
	}
	code, location, _ = postForm(tc, "/v1/relation", browserAccept, url.Values{
		"ID": {fmt.Sprint(w.forward.ID)}, "Name": {"renamed by form"},
	})
	if code != http.StatusSeeOther || location != fmt.Sprintf("/relation?id=%d", w.forward.ID) {
		t.Errorf("HTML request without a redirect: %d %q", code, location)
	}
}

func TestRelationTemplateJSONDeltas(t *testing.T) {
	tc := SetupTestEnv(t)
	w := buildRelUX(t, tc)
	id := func(r *models.GroupRelation) string { return fmt.Sprint(r.ID) }

	// /relation.json
	detail := getJSON(t, tc, "/relation.json?id="+id(w.forward))
	if sub(t, detail, "relation", "FromGroup", "Category", "Name") != "Person" || sub(t, detail, "relation", "ToGroup", "Category", "Name") != "Company" {
		t.Errorf("relation lacks the endpoint categories: %v", detail["relation"])
	}
	if sub(t, detail, "relation", "RelationType", "FromCategory", "Name") != "Person" || sub(t, detail, "relation", "RelationType", "ToCategory", "Name") != "Company" {
		t.Errorf("relation.RelationType lacks its categories")
	}
	if sub(t, detail, "mainEntity", "FromGroup", "Category", "Name") != "Person" {
		t.Error("mainEntity (the same pointer) lacks the nested categories")
	}
	if sub(t, detail, "reverse", "ID") != float64(w.reverse.ID) {
		t.Errorf("reverse = %v, want row %d", detail["reverse"], w.reverse.ID)
	}
	wantConfirm := `Delete "Alice Moreau works at Acme Robotics"? This also deletes its reverse, "Acme Robotics employs Alice Moreau".`
	if got := sub(t, detail, "deleteAction", "Confirm"); got != wantConfirm {
		t.Errorf("deleteAction.Confirm = %q, want %q", got, wantConfirm)
	}
	oneWay := getJSON(t, tc, "/relation.json?id="+id(w.oneWay))
	if _, present := oneWay["reverse"]; present {
		t.Error("a relation with no reverse type still has a reverse key")
	}
	if got := sub(t, oneWay, "deleteAction", "Confirm"); got != `Delete "Acme Robotics sponsors Alice Moreau"?` {
		t.Errorf("one-way confirm = %q", got)
	}
	// A reverse type with the row missing says "if any".
	if err := tc.DB.Delete(&models.GroupRelation{}, w.reverse.ID).Error; err != nil {
		t.Fatal(err)
	}
	orphan := getJSON(t, tc, "/relation.json?id="+id(w.forward))
	if _, present := orphan["reverse"]; present {
		t.Error("reverse present although the reverse row is gone")
	}
	if got := sub(t, orphan, "deleteAction", "Confirm"); got != `Delete "Alice Moreau works at Acme Robotics"? Its reverse, if any, is deleted too.` {
		t.Errorf("confirm without a reverse row = %q", got)
	}
	// The sidebar says so, and links to no reverse relation.
	orphanRR := tc.requestWithAccept(http.MethodGet, "/relation?id="+id(w.forward), "text/html", "")
	if orphanRR.Code != http.StatusOK {
		t.Fatalf("GET /relation (orphan) = %d: %s", orphanRR.Code, orphanRR.Body.String())
	}
	orphanHTML := orphanRR.Body.String()
	if !strings.Contains(orphanHTML, "This relation has no reverse row.") {
		t.Error("the sidebar lacks the missing-reverse-row fallback text")
	}
	if strings.Contains(orphanHTML, "Open reverse relation") {
		t.Error("the sidebar links to a reverse relation although the row is gone")
	}
	w.reverse = &models.GroupRelation{FromGroupId: &w.acme.ID, ToGroupId: &w.alice.ID, RelationTypeId: &w.employs.ID}
	if err := tc.DB.Create(w.reverse).Error; err != nil {
		t.Fatal(err)
	}

	// /relation/edit.json
	edit := getJSON(t, tc, "/relation/edit?id="+id(w.forward))
	if _, present := edit["mainEntity"]; present {
		t.Error("the edit JSON gained a mainEntity")
	}
	if sub(t, edit, "relation", "FromGroup", "Category", "Name") != "Person" {
		t.Error("edit relation lacks the nested categories")
	}
	if sub(t, edit, "reverse", "ID") != float64(w.reverse.ID) {
		t.Errorf("edit reverse = %v", edit["reverse"])
	}
	if edit["formAction"] != "/v1/relation" || edit["cancelUrl"] != "/relation?id="+id(w.forward) {
		t.Errorf("edit formAction/cancelUrl = %v / %v", edit["formAction"], edit["cancelUrl"])
	}
	back := fmt.Sprintf("/group?id=%d#relation-%d", w.alice.ID, w.forward.ID)
	withBack := getJSON(t, tc, "/relation/edit?id="+id(w.forward)+"&redirect="+url.QueryEscape(back))
	if withBack["formAction"] != "/v1/relation?redirect="+url.QueryEscape(back) || withBack["cancelUrl"] != back {
		t.Errorf("edit with redirect: formAction %v cancelUrl %v", withBack["formAction"], withBack["cancelUrl"])
	}
	unsafe := getJSON(t, tc, "/relation/edit?id="+id(w.forward)+"&redirect="+url.QueryEscape("//evil.example"))
	if unsafe["formAction"] != "/v1/relation" || unsafe["cancelUrl"] != "/relation?id="+id(w.forward) {
		t.Errorf("an unsafe redirect changed the form: %v / %v", unsafe["formAction"], unsafe["cancelUrl"])
	}
	// Error present: the typed values replace the saved ones, an empty value counts.
	typed := getJSON(t, tc, "/relation/edit?id="+id(w.forward)+"&Name=typed&Description=&Error=boom")
	if sub(t, typed, "relation", "Name") != "typed" || sub(t, typed, "relation", "Description") != "" {
		t.Errorf("edit with Error: relation = %v", typed["relation"])
	}
	saved := getJSON(t, tc, "/relation/edit?id="+id(w.forward)+"&Name=typed")
	if sub(t, saved, "relation", "Name") != "Since 2021" {
		t.Errorf("without Error the query values must not replace the saved ones: %v", saved["relation"])
	}
	noReverse := getJSON(t, tc, "/relation/edit?id="+id(w.oneWay))
	if _, present := noReverse["reverse"]; present {
		t.Error("edit JSON has a reverse key for a one-way relation")
	}

	// /relation/new.json
	created := getJSON(t, tc, "/relation/new")
	if created["formAction"] != "/v1/relation" || created["cancelUrl"] != "/relations" {
		t.Errorf("new formAction/cancelUrl = %v / %v", created["formAction"], created["cancelUrl"])
	}
	if list, ok := created["uncategorisedGroups"].([]any); !ok || len(list) != 0 {
		t.Errorf("uncategorisedGroups = %#v, want an empty list", created["uncategorisedGroups"])
	}
	prefilled := getJSON(t, tc, fmt.Sprintf("/relation/new?FromGroupId=%d&ToGroupId=%d&redirect=%s", w.loner.ID, w.alice.ID, url.QueryEscape(back)))
	list, _ := prefilled["uncategorisedGroups"].([]any)
	if len(list) != 1 || sub(t, map[string]any{"g": list[0]}, "g", "Name") != "Loner" {
		t.Errorf("uncategorisedGroups = %#v, want only Loner", prefilled["uncategorisedGroups"])
	}
	if prefilled["cancelUrl"] != back || prefilled["formAction"] != "/v1/relation?redirect="+url.QueryEscape(back) {
		t.Errorf("new with redirect: %v / %v", prefilled["formAction"], prefilled["cancelUrl"])
	}

	// /relations.json
	list2 := getJSON(t, tc, "/relations.json")
	// returnUrl is the HTML list's Edit/Delete return target; it is not part of
	// the JSON contract.
	if _, has := list2["returnUrl"]; has {
		t.Errorf("/relations.json carries returnUrl: %v", list2["returnUrl"])
	}
	listHTML := doReq(tc, http.MethodGet, "/relations?page=1", map[string]string{"Accept": browserAccept}, nil, nil).Body.String()
	if !strings.Contains(listHTML, "redirect="+url.QueryEscape("/relations?page=1")) {
		t.Errorf("/relations HTML lost the RequestURI-based return target")
	}
	rels, _ := list2["relations"].([]any)
	if len(rels) != 3 {
		t.Fatalf("relations = %d", len(rels))
	}
	for _, r := range rels {
		m := r.(map[string]any)
		if m["ID"] == float64(w.forward.ID) && sub(t, m, "RelationType", "BackRelation", "Name") != "employs" {
			t.Errorf("relation row lacks RelationType.BackRelation: %v", m["RelationType"])
		}
	}
	reverses, ok := list2["reverses"].(map[string]any)
	if !ok || sub(t, reverses, fmt.Sprint(w.forward.ID), "ID") != float64(w.reverse.ID) || sub(t, reverses, fmt.Sprint(w.reverse.ID), "ID") != float64(w.forward.ID) {
		t.Errorf("reverses = %#v", list2["reverses"])
	}
	if _, has := reverses[fmt.Sprint(w.oneWay.ID)]; has {
		t.Error("reverses has an entry for a one-way relation")
	}
}

func TestRelationTypeTemplateJSONDeltas(t *testing.T) {
	tc := SetupTestEnv(t)
	w := buildRelUX(t, tc)
	tid := func(rt *models.GroupRelationType) string { return fmt.Sprint(rt.ID) }

	list := getJSON(t, tc, "/relationTypes.json")
	types, _ := list["relationTypes"].([]any)
	seen := 0
	for _, x := range types {
		m := x.(map[string]any)
		if n, _ := m["Name"].(string); n != "works at" && n != "employs" && n != "sponsors" {
			continue
		}
		seen++
		if m["FromCategory"] == nil || m["ToCategory"] == nil {
			t.Errorf("%v: categories missing", m["Name"])
		}
		if m["Name"] == "works at" && sub(t, m, "BackRelation", "Name") != "employs" {
			t.Errorf("works at: BackRelation = %v", m["BackRelation"])
		}
		if m["Name"] == "sponsors" && m["BackRelation"] != nil {
			t.Errorf("sponsors: BackRelation = %v", m["BackRelation"])
		}
	}
	if seen != 3 {
		t.Fatalf("saw %d of the 3 test types in %d listed", seen, len(types))
	}

	detail := getJSON(t, tc, "/relationType.json?id="+tid(w.worksAt))
	if sub(t, detail, "relationType", "BackRelation", "FromCategory", "Name") != "Company" || sub(t, detail, "mainEntity", "BackRelation", "ToCategory", "Name") != "Person" {
		t.Errorf("type detail lacks the reverse type's categories")
	}
	if detail["relationCount"] != float64(1) || detail["reverseRelationCount"] != float64(1) {
		t.Errorf("counts = %v / %v, want 1 / 1", detail["relationCount"], detail["reverseRelationCount"])
	}
	want := `Delete the relation type "works at"? Its 1 relation is deleted too, and so is the 1 relation of its reverse type "employs"; the reverse type itself is kept.`
	if got := sub(t, detail, "deleteAction", "Confirm"); got != want {
		t.Errorf("confirm = %q\nwant      %q", got, want)
	}
	oneWay := getJSON(t, tc, "/relationType.json?id="+tid(w.sponsors))
	if oneWay["relationCount"] != float64(1) {
		t.Errorf("sponsors relationCount = %v", oneWay["relationCount"])
	}
	if _, present := oneWay["reverseRelationCount"]; present {
		t.Error("a type with no reverse has reverseRelationCount")
	}
	if got := sub(t, oneWay, "deleteAction", "Confirm"); got != `Delete the relation type "sponsors"? Its 1 relation is deleted too.` {
		t.Errorf("one-way confirm = %q", got)
	}

	// A self-reverse type has no separate reverse count.
	knows := &models.GroupRelationType{Name: "knows", FromCategoryId: &w.person.ID, ToCategoryId: &w.person.ID}
	if err := tc.DB.Create(knows).Error; err != nil {
		t.Fatal(err)
	}
	knows.BackRelationId = &knows.ID
	if err := tc.DB.Save(knows).Error; err != nil {
		t.Fatal(err)
	}
	self := getJSON(t, tc, "/relationType.json?id="+tid(knows))
	if _, present := self["reverseRelationCount"]; present || self["relationCount"] != float64(0) {
		t.Errorf("self-reverse counts: %v / %v", self["relationCount"], self["reverseRelationCount"])
	}

	edit := getJSON(t, tc, "/relationType/edit.json?id="+tid(w.worksAt))
	if sub(t, edit, "relationType", "BackRelation", "FromCategory", "Name") != "Company" {
		t.Error("type edit lacks the reverse type's categories")
	}
}

func TestRelationTypeCountsAndConfirmFollowTheViewer(t *testing.T) {
	tc := setupAuthEnv(t)
	w := buildRelUX(t, tc)
	f := buildScopingFixture(t, tc) // scoped user bearer, subtree root f.rootID
	editor := cmpBearer(t, tc, &application_context.UserInput{Username: "relEditor", Password: "password1", Role: models.RoleEditor})
	// A plain user with no scope group is unscoped but not an editor.
	user := cmpBearer(t, tc, &application_context.UserInput{Username: "relUser", Password: "password1", Role: models.RoleUser})

	get := func(bearer string) map[string]any {
		rr := doReq(tc, http.MethodGet, fmt.Sprintf("/relationType.json?id=%d", w.worksAt.ID), map[string]string{"Authorization": bearer, "Accept": "application/json"}, nil, nil)
		if rr.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rr.Code, rr.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	uncounted := `Delete the relation type "works at" and its relations?`
	counted := `Delete the relation type "works at"? Its 1 relation is deleted too, and so is the 1 relation of its reverse type "employs"; the reverse type itself is kept.`

	ed := get(editor)
	if ed["relationCount"] != float64(1) || sub(t, ed, "deleteAction", "Confirm") != counted {
		t.Errorf("editor: count %v confirm %v", ed["relationCount"], sub(t, ed, "deleteAction", "Confirm"))
	}
	u := get(user)
	if u["relationCount"] != float64(1) {
		t.Errorf("unscoped user: relationCount = %v, want present", u["relationCount"])
	}
	if sub(t, u, "deleteAction", "Confirm") != uncounted {
		t.Errorf("a non-editor got %v", sub(t, u, "deleteAction", "Confirm"))
	}
	sc := get(f.bearer)
	if _, present := sc["relationCount"]; present {
		t.Error("a scoped principal got relationCount")
	}
	if _, present := sc["reverseRelationCount"]; present {
		t.Error("a scoped principal got reverseRelationCount")
	}
	if sub(t, sc, "deleteAction", "Confirm") != uncounted {
		t.Errorf("scoped confirm = %v", sub(t, sc, "deleteAction", "Confirm"))
	}
}

// A scoped principal reads a pair whose two groups are in its subtree, and never
// an edge with an endpoint outside it. The reverse lookup carries no subtree
// predicate, so this pins that it cannot reveal anything the page did not show.
func TestRelationPagesForAScopedPrincipal(t *testing.T) {
	tc := setupAuthEnv(t)
	f := buildScopingFixture(t, tc)
	person, company := &models.Category{Name: "P"}, &models.Category{Name: "C"}
	for _, c := range []*models.Category{person, company} {
		if err := tc.DB.Create(c).Error; err != nil {
			t.Fatal(err)
		}
	}
	worksAt := &models.GroupRelationType{Name: "scoped-works-at", FromCategoryId: &person.ID, ToCategoryId: &company.ID}
	employs := &models.GroupRelationType{Name: "scoped-employs", FromCategoryId: &company.ID, ToCategoryId: &person.ID}
	for _, rt := range []*models.GroupRelationType{worksAt, employs} {
		if err := tc.DB.Create(rt).Error; err != nil {
			t.Fatal(err)
		}
	}
	worksAt.BackRelationId, employs.BackRelationId = &employs.ID, &worksAt.ID
	for _, rt := range []*models.GroupRelationType{worksAt, employs} {
		if err := tc.DB.Save(rt).Error; err != nil {
			t.Fatal(err)
		}
	}
	edge := func(from, to uint, typ *models.GroupRelationType, name string) *models.GroupRelation {
		r := &models.GroupRelation{Name: name, FromGroupId: &from, ToGroupId: &to, RelationTypeId: &typ.ID}
		if err := tc.DB.Create(r).Error; err != nil {
			t.Fatal(err)
		}
		return r
	}
	// In scope: root -> child and the reverse child -> root.
	fwd := edge(f.rootID, f.childID, worksAt, "in-scope-forward")
	rev := edge(f.childID, f.rootID, employs, "in-scope-reverse")
	// Across the boundary: child -> outside, with its reverse outside -> child.
	out := edge(f.childID, f.outsideID, worksAt, "hidden-forward-name")
	outRev := edge(f.outsideID, f.childID, employs, "hidden-reverse-name")
	headers := map[string]string{"Authorization": f.bearer, "Accept": "application/json"}
	read := func(path string) (int, string) {
		rr := doReq(tc, http.MethodGet, path, headers, nil, nil)
		return rr.Code, rr.Body.String()
	}

	code, body := read("/relations.json")
	if code != http.StatusOK {
		t.Fatalf("/relations.json = %d", code)
	}
	var list struct {
		Relations []map[string]any `json:"relations"`
		Reverses  map[string]map[string]any
	}
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatal(err)
	}
	if list.Reverses[fmt.Sprint(fwd.ID)]["ID"] != float64(rev.ID) || list.Reverses[fmt.Sprint(rev.ID)]["ID"] != float64(fwd.ID) {
		t.Errorf("the in-scope pair lost its reverse lookup: %v", list.Reverses)
	}
	for _, leak := range []string{"hidden-forward-name", "hidden-reverse-name"} {
		if strings.Contains(body, leak) {
			t.Errorf("/relations.json leaks %q", leak)
		}
	}
	if len(list.Relations) != 2 {
		t.Errorf("/relations.json lists %d relations, want the 2 inside the subtree", len(list.Relations))
	}
	for _, r := range list.Relations {
		if r["ID"] == float64(out.ID) || r["ID"] == float64(outRev.ID) {
			t.Errorf("/relations.json lists the cross-boundary row %v", r["ID"])
		}
	}
	for _, id := range []uint{out.ID, outRev.ID} {
		if _, has := list.Reverses[fmt.Sprint(id)]; has {
			t.Errorf("reverses has an entry for the out-of-scope row %d", id)
		}
	}

	code, body = read(fmt.Sprintf("/relation.json?id=%d", fwd.ID))
	if code != http.StatusOK || !strings.Contains(body, "in-scope-reverse") {
		t.Errorf("/relation.json for the in-scope pair: %d, reverse present = %v", code, strings.Contains(body, "in-scope-reverse"))
	}
	code, body = read(fmt.Sprintf("/relation.json?id=%d", out.ID))
	if code == http.StatusOK || strings.Contains(body, "hidden-") {
		t.Errorf("/relation.json for a cross-boundary edge: %d %s", code, body)
	}
	// The HTML pages carry the same guarantees.
	htmlHeaders := map[string]string{"Authorization": f.bearer, "Accept": browserAccept}
	rr := doReq(tc, http.MethodGet, "/relations", htmlHeaders, nil, nil)
	listHTML := rr.Body.String()
	if rr.Code != http.StatusOK {
		t.Fatalf("/relations HTML = %d", rr.Code)
	}
	if strings.Contains(listHTML, "hidden-") {
		t.Error("/relations HTML leaks a cross-boundary relation name")
	}
	// Positive controls: the in-scope pair renders, so the negative check above
	// cannot pass on an empty page.
	for _, want := range []string{"in-scope-forward", "in-scope-reverse", "scoped-works-at", "scoped-employs",
		fmt.Sprintf("/relation?id=%d", fwd.ID), fmt.Sprintf("/relation?id=%d", rev.ID)} {
		if !strings.Contains(listHTML, want) {
			t.Errorf("/relations HTML lacks %q for the in-scope pair", want)
		}
	}
	rr = doReq(tc, http.MethodGet, fmt.Sprintf("/relation?id=%d", fwd.ID), htmlHeaders, nil, nil)
	detailHTML := rr.Body.String()
	if rr.Code != http.StatusOK {
		t.Fatalf("/relation HTML for the in-scope pair = %d", rr.Code)
	}
	for _, want := range []string{"in-scope-forward", "scoped-works-at", fmt.Sprintf("/relation?id=%d", rev.ID)} {
		if !strings.Contains(detailHTML, want) {
			t.Errorf("/relation HTML for the in-scope pair lacks %q", want)
		}
	}
	for _, id := range []uint{out.ID, outRev.ID} {
		rr = doReq(tc, http.MethodGet, fmt.Sprintf("/relation?id=%d", id), htmlHeaders, nil, nil)
		if rr.Code != http.StatusNotFound {
			t.Errorf("/relation HTML for the cross-boundary edge %d = %d, want 404", id, rr.Code)
		}
		for _, leak := range []string{"hidden-", "scoped-works-at", "scoped-employs", fmt.Sprintf("/relation?id=%d", fwd.ID)} {
			if strings.Contains(rr.Body.String(), leak) {
				t.Errorf("/relation HTML for the cross-boundary edge %d contains %q", id, leak)
			}
		}
	}
}

// /v1 payloads are unchanged: the shape readers belong to the template providers.
func TestV1RelationTypesShapeIsUnchanged(t *testing.T) {
	tc := SetupTestEnv(t)
	buildRelUX(t, tc)
	rr := tc.MakeRequest(http.MethodGet, "/v1/relationTypes", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("status %d", rr.Code)
	}
	var types []map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &types); err != nil {
		t.Fatal(err)
	}
	if len(types) < 3 {
		t.Fatalf("types = %d", len(types))
	}
	for _, m := range types {
		for _, key := range []string{"FromCategory", "ToCategory", "BackRelation"} {
			if m[key] != nil {
				t.Errorf("/v1/relationTypes: %v.%s = %v, want null (it is a template-only preload)", m["Name"], key, m[key])
			}
		}
	}
	// Positive control: the template route does carry them.
	shaped := getJSON(t, tc, "/relationTypes.json")
	first := shaped["relationTypes"].([]any)[0].(map[string]any)
	if first["FromCategory"] == nil {
		t.Error("control: the template list has no FromCategory")
	}
}

// failCategoryReads makes every read of the categories table fail while the
// returned flag is armed. A relation type's shape preloads (BackRelation.FromCategory
// and friends) are the only reads of that table on a name-only edit, so this
// breaks the description preservation read when it carries those preloads.
func failCategoryReads(t *testing.T, db *gorm.DB) (arm func(), fired *atomic.Bool) {
	t.Helper()
	fired = &atomic.Bool{}
	var armed atomic.Bool
	name := fmt.Sprintf("test:fail_category_reads_%s", t.Name())
	if err := db.Callback().Query().Before("gorm:query").Register(name, func(tx *gorm.DB) {
		if armed.Load() && tx.Statement.Table == "categories" {
			fired.Store(true)
			_ = tx.AddError(errors.New("forced category read failure"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Callback().Query().Remove(name) })
	return func() { armed.Store(true) }, fired
}

func TestRelationTypeNameOnlyEditKeepsDescriptionWhenAReadFails(t *testing.T) {
	tc := SetupTestEnv(t)
	w := buildRelUX(t, tc)
	if err := tc.DB.Model(w.worksAt).Update("description", "kept text").Error; err != nil {
		t.Fatal(err)
	}
	stored := func() string {
		var rt models.GroupRelationType
		if err := tc.DB.First(&rt, w.worksAt.ID).Error; err != nil {
			t.Fatal(err)
		}
		return rt.Description
	}

	arm, fired := failCategoryReads(t, tc.DB)
	arm()
	code, _, body := postForm(tc, "/v1/relationType/edit", "application/json", url.Values{
		"Id": {fmt.Sprint(w.worksAt.ID)}, "Name": {"works for"},
	})
	if code != http.StatusOK {
		t.Fatalf("name-only edit = %d %s: a shape-preload fault must not break the write", code, body)
	}
	if fired.Load() {
		t.Error("the edit path read the categories table: the preservation read still carries shape preloads")
	}
	if got := stored(); got != "kept text" {
		t.Errorf("stored description = %q, want %q", got, "kept text")
	}
}

// postJSONBody sends a real JSON-body request (Content-Type application/json),
// unlike postForm, whose form body only asks for a JSON answer.
func postJSONBody(tc *TestContext, target string, payload map[string]any) (code int, body string) {
	raw, _ := json.Marshal(payload)
	req, _ := http.NewRequest(http.MethodPost, target, strings.NewReader(string(raw)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	rr := httptest.NewRecorder()
	tc.Router.ServeHTTP(rr, req)
	return rr.Code, rr.Body.String()
}

// commitBeforeFirstReadOf runs commit once, right before the first read of table
// made once armed from inside a transaction: the writer's own read of the row,
// after the handler has decoded the request. A read made outside a transaction
// (a handler prefetch) does not fire it, and sees the row as it was before commit,
// so a writer that decided about an omitted field from such a read would restore
// what commit replaced. The competing write runs on another connection before the
// locked read, so it never waits on a lock the transaction holds; the lock-held
// interleave has its own Postgres test in application_context.
func commitBeforeFirstReadOf(t *testing.T, db *gorm.DB, table string, commit func()) (arm func(), fired *atomic.Bool) {
	t.Helper()
	fired = &atomic.Bool{}
	var armed atomic.Bool
	name := fmt.Sprintf("test:commit_before_first_read_%s", t.Name())
	if err := db.Callback().Query().Before("gorm:query").Register(name, func(tx *gorm.DB) {
		if _, inTx := tx.Statement.ConnPool.(*sql.Tx); !inTx {
			return
		}
		if armed.Load() && tx.Statement.Table == table && tx.Error == nil && fired.CompareAndSwap(false, true) {
			commit()
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Callback().Query().Remove(name) })
	return func() { armed.Store(true) }, fired
}

type relEditTarget struct {
	path, idKey    string
	id             uint
	table          string
	setDescription func(string)
	stored         func() (name, description string)
}

func relEditTargets(t *testing.T, tc *TestContext, w *relUX) map[string]relEditTarget {
	t.Helper()
	return map[string]relEditTarget{
		"relationType": {
			path: "/v1/relationType/edit", idKey: "Id", id: w.worksAt.ID, table: "group_relation_types",
			setDescription: func(d string) {
				if err := tc.DB.Model(&models.GroupRelationType{}).Where("id = ?", w.worksAt.ID).Update("description", d).Error; err != nil {
					t.Error(err)
				}
			},
			stored: func() (string, string) {
				var rt models.GroupRelationType
				if err := tc.DB.First(&rt, w.worksAt.ID).Error; err != nil {
					t.Fatal(err)
				}
				return rt.Name, rt.Description
			},
		},
		"relation": {
			path: "/v1/relation", idKey: "ID", id: w.forward.ID, table: "group_relations",
			setDescription: func(d string) {
				if err := tc.DB.Model(&models.GroupRelation{}).Where("id = ?", w.forward.ID).Update("description", d).Error; err != nil {
					t.Error(err)
				}
			},
			stored: func() (string, string) {
				var r models.GroupRelation
				if err := tc.DB.First(&r, w.forward.ID).Error; err != nil {
					t.Fatal(err)
				}
				return r.Name, r.Description
			},
		},
	}
}

func sendEdit(tc *TestContext, transport string, target relEditTarget, fields map[string]any) (int, string) {
	if transport == "json" {
		payload := map[string]any{target.idKey: target.id}
		for k, v := range fields {
			payload[k] = v
		}
		return postJSONBody(tc, target.path, payload)
	}
	form := url.Values{target.idKey: {fmt.Sprint(target.id)}}
	for k, v := range fields {
		form.Set(k, fmt.Sprint(v))
	}
	code, _, body := postForm(tc, target.path, "application/json", form)
	return code, body
}

// A name-only edit keeps the description of the row the writer reads: a description
// update committed before that locked read survives the rename, on both endpoints
// and both transports.
func TestNameOnlyEditDoesNotOverwriteAConcurrentDescriptionUpdate(t *testing.T) {
	for _, entity := range []string{"relationType", "relation"} {
		for _, transport := range []string{"form", "json"} {
			t.Run(entity+"/"+transport, func(t *testing.T) {
				tc := SetupTestEnv(t)
				w := buildRelUX(t, tc)
				target := relEditTargets(t, tc, w)[entity]
				target.setDescription("old text")

				arm, fired := commitBeforeFirstReadOf(t, tc.DB, target.table, func() { target.setDescription("newer text") })
				arm()
				code, body := sendEdit(tc, transport, target, map[string]any{"Name": "renamed"})
				if !fired.Load() {
					t.Fatal("the competing write never ran: the test would pass for the wrong reason")
				}
				if code != http.StatusOK {
					t.Fatalf("status = %d, body %s", code, body)
				}
				name, description := target.stored()
				if name != "renamed" {
					t.Errorf("name = %q, want renamed", name)
				}
				if description != "newer text" {
					t.Errorf("description = %q, want the concurrent update %q", description, "newer text")
				}
			})
		}
	}
}

// An omitted Description is kept; a sent empty one clears it.
func TestEditKeepsAnOmittedDescriptionAndClearsASentEmptyOne(t *testing.T) {
	for _, entity := range []string{"relationType", "relation"} {
		for _, transport := range []string{"form", "json"} {
			t.Run(entity+"/"+transport, func(t *testing.T) {
				tc := SetupTestEnv(t)
				w := buildRelUX(t, tc)
				target := relEditTargets(t, tc, w)[entity]
				target.setDescription("kept text")

				if code, body := sendEdit(tc, transport, target, map[string]any{"Name": "renamed"}); code != http.StatusOK {
					t.Fatalf("name-only edit = %d %s", code, body)
				}
				if _, d := target.stored(); d != "kept text" {
					t.Errorf("omitted description became %q, want kept text", d)
				}
				if code, body := sendEdit(tc, transport, target, map[string]any{"Name": "renamed", "Description": ""}); code != http.StatusOK {
					t.Fatalf("clearing edit = %d %s", code, body)
				}
				if _, d := target.stored(); d != "" {
					t.Errorf("sent empty description left %q, want it cleared", d)
				}
			})
		}
	}
}

// A form that posts an empty Name clears a relation's optional name and the detail
// page shows the unnamed heading; a JSON body without Name keeps it.
func TestRelationNameClearedByFormKeptWhenOmittedInJSON(t *testing.T) {
	tc := SetupTestEnv(t)
	w := buildRelUX(t, tc)
	if err := tc.DB.Model(&models.GroupRelation{}).Where("id = ?", w.forward.ID).Update("name", "since 2019").Error; err != nil {
		t.Fatal(err)
	}
	storedName := func() string {
		var r models.GroupRelation
		if err := tc.DB.First(&r, w.forward.ID).Error; err != nil {
			t.Fatal(err)
		}
		return r.Name
	}

	if code, body := postJSONBody(tc, "/v1/relation", map[string]any{"ID": w.forward.ID, "Description": "d"}); code != http.StatusOK {
		t.Fatalf("json edit without Name = %d %s", code, body)
	}
	if got := storedName(); got != "since 2019" {
		t.Fatalf("a JSON body without Name changed the name to %q", got)
	}

	code, _, body := postForm(tc, "/v1/relation", "text/html", url.Values{
		"ID": {fmt.Sprint(w.forward.ID)}, "Name": {""}, "Description": {"d"},
	})
	if code != http.StatusSeeOther && code != http.StatusFound && code != http.StatusOK {
		t.Fatalf("form edit with an empty Name = %d %s", code, body)
	}
	if got := storedName(); got != "" {
		t.Fatalf("name after a form edit with an empty Name = %q, want it cleared", got)
	}

	rr := tc.requestWithAccept(http.MethodGet, fmt.Sprintf("/relation?id=%d", w.forward.ID), "text/html", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("detail page = %d", rr.Code)
	}
	want := "Relation from Alice Moreau to Acme Robotics"
	if !strings.Contains(rr.Body.String(), want) {
		t.Errorf("detail page has no unnamed heading %q", want)
	}
}

// "Add relation of this type" needs both categories. The API refuses a type
// without them, so a legacy row with one null category is written directly.
func TestAddOfTypeLinkNeedsBothCategories(t *testing.T) {
	tc := setupAuthEnv(t)
	w := buildRelUX(t, tc)
	editor := cmpBearer(t, tc, &application_context.UserInput{Username: "relEditor", Password: "password1", Role: models.RoleEditor})
	legacy := &models.GroupRelationType{Name: "legacy link", FromCategoryId: &w.person.ID, ToCategoryId: &w.company.ID}
	if err := tc.DB.Create(legacy).Error; err != nil {
		t.Fatal(err)
	}
	if err := tc.DB.Model(&models.GroupRelationType{}).Where("id = ?", legacy.ID).Update("to_category_id", nil).Error; err != nil {
		t.Fatal(err)
	}
	page := func(id uint) string {
		rr := doReq(tc, http.MethodGet, fmt.Sprintf("/relationType?id=%d", id), map[string]string{"Authorization": editor, "Accept": "text/html"}, nil, nil)
		if rr.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rr.Code, rr.Body.String())
		}
		return rr.Body.String()
	}
	const add = "Add relation of this type"
	if body := page(legacy.ID); strings.Contains(body, add) || !strings.Contains(body, "(no category)") {
		t.Errorf("legacy type: has Add link %v, shows (no category) %v", strings.Contains(body, add), strings.Contains(body, "(no category)"))
	}
	if body := page(w.worksAt.ID); !strings.Contains(body, add) {
		t.Error("a complete type lost its Add link")
	}
}

// requestNoBody sends a request with no Content-Type and no body, the shape that
// makes the decoder read ID, Name and Description from the URL query.
func requestNoBody(tc *TestContext, target string) (int, string) {
	req, _ := http.NewRequest(http.MethodPost, target, nil)
	req.Header.Set("Accept", "application/json")
	rr := httptest.NewRecorder()
	tc.Router.ServeHTTP(rr, req)
	return rr.Code, rr.Body.String()
}

// R6-13: an edit whose fields are all in the URL (no body content type) saves them,
// a Description included, on both routes.
func TestQueryOnlyEditsAreSaved(t *testing.T) {
	for _, entity := range []string{"relationType", "relation"} {
		t.Run(entity, func(t *testing.T) {
			tc := SetupTestEnv(t)
			w := buildRelUX(t, tc)
			target := relEditTargets(t, tc, w)[entity]
			target.setDescription("old text")

			q := url.Values{target.idKey: {fmt.Sprint(target.id)}, "Name": {"from the url"}, "Description": {"url text"}}
			if code, body := requestNoBody(tc, target.path+"?"+q.Encode()); code != http.StatusOK {
				t.Fatalf("query-only edit = %d %s", code, body)
			}
			name, description := target.stored()
			if name != "from the url" || description != "url text" {
				t.Errorf("stored name %q, description %q; want the URL's values", name, description)
			}

			// Without a Description in the URL it is kept, as on every other transport.
			q = url.Values{target.idKey: {fmt.Sprint(target.id)}, "Name": {"second"}}
			if code, body := requestNoBody(tc, target.path+"?"+q.Encode()); code != http.StatusOK {
				t.Fatalf("query-only name edit = %d %s", code, body)
			}
			if name, description = target.stored(); name != "second" || description != "url text" {
				t.Errorf("stored name %q, description %q; want second and the kept url text", name, description)
			}
		})
	}
}

// R6-11: JSON never clears a relation's name: omitted, null and "" all keep it. A
// form that posts an empty Name does clear it (TestRelationNameClearedByFormKeptWhenOmittedInJSON).
func TestJSONNameOmittedNullOrEmptyKeepsTheRelationName(t *testing.T) {
	cases := map[string]map[string]any{
		"omitted": {"Description": "d"},
		"null":    {"Name": nil, "Description": "d"},
		"empty":   {"Name": "", "Description": "d"},
	}
	for label, extra := range cases {
		t.Run(label, func(t *testing.T) {
			tc := SetupTestEnv(t)
			w := buildRelUX(t, tc)
			payload := map[string]any{"ID": w.forward.ID}
			for k, v := range extra {
				payload[k] = v
			}
			if code, body := postJSONBody(tc, "/v1/relation", payload); code != http.StatusOK {
				t.Fatalf("edit = %d %s", code, body)
			}
			var r models.GroupRelation
			if err := tc.DB.First(&r, w.forward.ID).Error; err != nil {
				t.Fatal(err)
			}
			if r.Name != "Since 2021" || r.Description != "d" {
				t.Errorf("stored name %q, description %q; want the name kept and the description written", r.Name, r.Description)
			}
		})
	}
}

// R6-14: the response carries the persisted row (fields and UpdatedAt), not the
// record as it was before the update.
func TestEditResponsesCarryThePersistedRow(t *testing.T) {
	for _, entity := range []string{"relationType", "relation"} {
		for _, transport := range []string{"form", "json"} {
			t.Run(entity+"/"+transport, func(t *testing.T) {
				tc := SetupTestEnv(t)
				w := buildRelUX(t, tc)
				target := relEditTargets(t, tc, w)[entity]
				old := time.Now().Add(-48 * time.Hour).UTC()
				table := map[string]any{"relationType": &models.GroupRelationType{}, "relation": &models.GroupRelation{}}[entity]
				if err := tc.DB.Model(table).Where("id = ?", target.id).UpdateColumn("updated_at", old).Error; err != nil {
					t.Fatal(err)
				}

				code, body := sendEdit(tc, transport, target, map[string]any{"Name": "persisted", "Description": "persisted text"})
				if code != http.StatusOK {
					t.Fatalf("edit = %d %s", code, body)
				}
				var resp struct {
					Name, Description string
					UpdatedAt         time.Time
				}
				if err := json.Unmarshal([]byte(body), &resp); err != nil {
					t.Fatal(err)
				}
				var stored struct {
					Name, Description string
					UpdatedAt         time.Time
				}
				if err := tc.DB.Table(map[string]string{"relationType": "group_relation_types", "relation": "group_relations"}[entity]).
					Where("id = ?", target.id).Take(&stored).Error; err != nil {
					t.Fatal(err)
				}
				// Storage must hold the submitted values: an edit that only advanced
				// UpdatedAt and returned the unchanged row would satisfy every
				// response-versus-storage comparison below.
				if stored.Name != "persisted" || stored.Description != "persisted text" {
					t.Errorf("stored name/description %q/%q, want the submitted persisted/persisted text", stored.Name, stored.Description)
				}
				if resp.Name != stored.Name || resp.Description != stored.Description {
					t.Errorf("response name/description %q/%q, stored %q/%q", resp.Name, resp.Description, stored.Name, stored.Description)
				}
				if !resp.UpdatedAt.After(old.Add(time.Hour)) {
					t.Errorf("response UpdatedAt %v was not advanced past the pre-edit %v", resp.UpdatedAt, old)
				}
				if d := resp.UpdatedAt.Sub(stored.UpdatedAt); d > time.Millisecond || d < -time.Millisecond {
					t.Errorf("response UpdatedAt %v differs from the stored %v", resp.UpdatedAt, stored.UpdatedAt)
				}
			})
		}
	}
}

// R6-15: a row deleted before the writer's locked read is not found, and the edit
// does not recreate it (Save would insert a row it did not find).
func TestEditOfAJustDeletedRowIsRefusedAndDoesNotRecreateIt(t *testing.T) {
	for _, entity := range []string{"relationType", "relation"} {
		t.Run(entity, func(t *testing.T) {
			tc := SetupTestEnv(t)
			w := buildRelUX(t, tc)
			target := relEditTargets(t, tc, w)[entity]
			table := map[string]string{"relationType": "group_relation_types", "relation": "group_relations"}[entity]
			remove := func() {
				if entity == "relationType" {
					if err := tc.DB.Exec("DELETE FROM group_relations WHERE relation_type_id = ?", target.id).Error; err != nil {
						t.Error(err)
					}
					// The reverse type points back at this one.
					_ = tc.DB.Exec("UPDATE group_relation_types SET back_relation_id = NULL WHERE back_relation_id = ?", target.id).Error
				}
				if err := tc.DB.Exec("DELETE FROM "+table+" WHERE id = ?", target.id).Error; err != nil {
					t.Error(err)
				}
			}
			arm, fired := commitBeforeFirstReadOf(t, tc.DB, table, remove)
			arm()
			code, body := sendEdit(tc, "json", target, map[string]any{"Name": "ghost", "Description": "ghost"})
			if !fired.Load() {
				t.Fatal("the delete never ran: the test would pass for the wrong reason")
			}
			if code == http.StatusOK {
				t.Fatalf("edit of a deleted row answered 200 %s", body)
			}
			var n int64
			if err := tc.DB.Table(table).Where("id = ?", target.id).Count(&n).Error; err != nil {
				t.Fatal(err)
			}
			if n != 0 {
				t.Errorf("the edit recreated the deleted row")
			}
		})
	}
}

// R6-16: a failed partial HTML edit sends back only the fields it carried, so the
// retry form shows the saved value for an omitted one instead of a blank.
func TestFailedPartialEditRedirectOmitsUnsentFields(t *testing.T) {
	cases := []struct {
		label    string
		form     func(id uint) url.Values
		wantName *string
		wantDesc *string
	}{
		{"description only", func(id uint) url.Values { return url.Values{"ID": {fmt.Sprint(id)}, "Description": {"d"}} }, nil, ptr("d")},
		{"name only", func(id uint) url.Values { return url.Values{"ID": {fmt.Sprint(id)}, "Name": {"n"}} }, ptr("n"), nil},
		{"sent empty name", func(id uint) url.Values {
			return url.Values{"ID": {fmt.Sprint(id)}, "Name": {""}, "Description": {"d"}}
		}, ptr(""), ptr("d")},
	}
	for _, c := range cases {
		t.Run(c.label, func(t *testing.T) {
			tc := SetupTestEnv(t)
			w := buildRelUX(t, tc)
			fired := failNextRelationUpdate(t, tc.DB)
			code, location, _ := postForm(tc, "/v1/relation", browserAccept, c.form(w.forward.ID))
			if !fired.Load() || code != http.StatusSeeOther {
				t.Fatalf("fired=%v code=%d", fired.Load(), code)
			}
			loc, err := url.Parse(location)
			if err != nil {
				t.Fatal(err)
			}
			q := loc.Query()
			check := func(key string, want *string) {
				if want == nil {
					if q.Has(key) {
						t.Errorf("redirect carries an unsent %s=%q", key, q.Get(key))
					}
				} else if !q.Has(key) || q.Get(key) != *want {
					t.Errorf("redirect %s = %q (present %v), want %q", key, q.Get(key), q.Has(key), *want)
				}
			}
			check("Name", c.wantName)
			check("Description", c.wantDesc)

			// The retry form shows the saved value for an absent key.
			rr := tc.requestWithAccept(http.MethodGet, location, browserAccept, "")
			if rr.Code != http.StatusOK {
				t.Fatalf("GET %s = %d", location, rr.Code)
			}
			if c.wantName == nil && !strings.Contains(rr.Body.String(), "Since 2021") {
				t.Error("the retry form lost the saved name that the request did not send")
			}
		})
	}
}

func ptr(s string) *string { return &s }

// R6-22: a JSON body's description-preservation follows the base contract: only
// the exact key "Description" counts as sent. A lowercase "description" (which
// encoding/json still decodes into the field) as null or "" keeps the stored
// text; the canonical key as null or "" clears it; an omitted key keeps it.
func TestJSONDescriptionPresenceIsAnExactKeyMatch(t *testing.T) {
	cases := []struct {
		name    string
		fields  map[string]any
		cleared bool
	}{
		{"omitted", map[string]any{}, false},
		{"lowercase null", map[string]any{"description": nil}, false},
		{"lowercase empty", map[string]any{"description": ""}, false},
		{"canonical null", map[string]any{"Description": nil}, true},
		{"canonical empty", map[string]any{"Description": ""}, true},
	}
	for _, entity := range []string{"relationType", "relation"} {
		for _, c := range cases {
			t.Run(entity+"/"+c.name, func(t *testing.T) {
				tc := SetupTestEnv(t)
				w := buildRelUX(t, tc)
				target := relEditTargets(t, tc, w)[entity]
				target.setDescription("kept text")
				fields := map[string]any{"Name": "renamed"}
				for k, v := range c.fields {
					fields[k] = v
				}
				if code, body := sendEdit(tc, "json", target, fields); code != http.StatusOK {
					t.Fatalf("edit = %d %s", code, body)
				}
				want := "kept text"
				if c.cleared {
					want = ""
				}
				if _, d := target.stored(); d != want {
					t.Errorf("stored description = %q, want %q", d, want)
				}
			})
		}
	}
}

// An imported or legacy self-edge is one row in both of the group's preloads. The
// group page lists it once (under Outgoing), so its anchor id is unique.
func TestGroupPageRendersAStoredSelfEdgeOnce(t *testing.T) {
	tc := SetupTestEnv(t)
	w := buildRelUX(t, tc)
	self := &models.GroupRelation{Name: "self", FromGroupId: &w.alice.ID, ToGroupId: &w.alice.ID, RelationTypeId: &w.worksAt.ID}
	if err := tc.DB.Create(self).Error; err != nil {
		t.Fatal(err)
	}
	rr := tc.requestWithAccept(http.MethodGet, fmt.Sprintf("/group?id=%d", w.alice.ID), "text/html", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /group = %d", rr.Code)
	}
	body := rr.Body.String()
	anchor := fmt.Sprintf(`id="relation-%d"`, self.ID)
	if n := strings.Count(body, anchor); n != 1 {
		t.Errorf("%d elements with %s, want exactly 1", n, anchor)
	}
	// The other rows are still there.
	if !strings.Contains(body, fmt.Sprintf(`id="relation-%d"`, w.forward.ID)) {
		t.Error("the ordinary outgoing row is missing")
	}
}

// R6-41: a stored self-edge of a self-reverse type is not its own reverse, so
// neither the detail nor the edit page links or promises a separate reverse row.
func TestRelationPagesDoNotPresentASelfEdgeAsItsOwnReverse(t *testing.T) {
	tc := SetupTestEnv(t)
	w := buildRelUX(t, tc)
	knows := &models.GroupRelationType{Name: "knows", FromCategoryId: &w.person.ID, ToCategoryId: &w.person.ID}
	if err := tc.DB.Create(knows).Error; err != nil {
		t.Fatal(err)
	}
	knows.BackRelationId = &knows.ID
	if err := tc.DB.Save(knows).Error; err != nil {
		t.Fatal(err)
	}
	self := &models.GroupRelation{FromGroupId: &w.alice.ID, ToGroupId: &w.alice.ID, RelationTypeId: &knows.ID}
	if err := tc.DB.Create(self).Error; err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/relation.json?id=%d", "/relation/edit?id=%d"} {
		if _, present := getJSON(t, tc, fmt.Sprintf(path, self.ID))["reverse"]; present {
			t.Errorf("GET %s: JSON has a reverse for a self-edge", path)
		}
	}
	for _, path := range []string{"/relation?id=%d", "/relation/edit?id=%d"} {
		rr := tc.requestWithAccept(http.MethodGet, fmt.Sprintf(path, self.ID), "text/html", "")
		if rr.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", path, rr.Code)
		}
		body := rr.Body.String()
		for _, bad := range []string{"Open reverse relation", "Edit reverse", "keeps its own name and description"} {
			if strings.Contains(body, bad) {
				t.Errorf("GET %s: HTML contains %q for a self-edge", path, bad)
			}
		}
	}
}
