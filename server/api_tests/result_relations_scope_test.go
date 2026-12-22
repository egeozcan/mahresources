package api_tests

import (
	"encoding/json"
	"html"
	"net/http"
	"strings"
	"testing"

	"mahresources/models"
	"mahresources/models/query_models"
)

// The /mrql page renders each row's Custom MRQL Result through the render API,
// whose handle carries no ORM scope filter. The owner and the tags a template
// asks for load there too, and never show a group above the viewer's subtree.
func TestMRQLRenderAPILoadsOwnersAndTagsWithinTheScope(t *testing.T) {
	tc := setupAuthEnv(t)
	f := buildScopingFixture(t, tc)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const template = `<i>[property path="Name"]:[property path="Owner.Name" default="nobody"]:[conditional tag="URGENT"]urgent[else]calm[/conditional]:[property path="Tags" format="list" default="no tags"]</i>`
	category := &models.Category{Name: "rr-cat", CustomMRQLResult: template}
	must(tc.DB.Create(category).Error)
	noteType := &models.NoteType{Name: "rr-type", CustomMRQLResult: template}
	must(tc.DB.Create(noteType).Error)
	// The scope root is owned by a group its viewer may not see.
	must(tc.DB.Model(&models.Group{}).Where("id = ?", f.rootID).Updates(map[string]any{"owner_id": f.outsideID, "category_id": category.ID}).Error)
	must(tc.DB.Model(&models.Group{}).Where("id = ?", f.childID).Update("category_id", category.ID).Error)
	must(tc.DB.Model(&models.Note{}).Where("id = ?", f.nInID).Update("note_type_id", noteType.ID).Error)
	tag := &models.Tag{Name: "urgent"}
	must(tc.DB.Create(tag).Error)
	must(tc.DB.Model(&models.Group{ID: f.childID}).Association("Tags").Append(tag))

	render := func(bearer, query string) string {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"query": query})
		rr := doReq(tc, http.MethodPost, "/v1/mrql?render=1", map[string]string{
			"Accept": "application/json", "Content-Type": "application/json", "Authorization": bearer,
		}, nil, strings.NewReader(string(body)))
		if rr.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", query, rr.Code, rr.Body.String())
		}
		var out any
		must(json.Unmarshal(rr.Body.Bytes(), &out))
		plain := &strings.Builder{}
		enc := json.NewEncoder(plain)
		enc.SetEscapeHTML(false)
		must(enc.Encode(out))
		return html.UnescapeString(plain.String())
	}

	admin := roleBearer(t, tc, models.RoleAdmin)
	for _, query := range []string{"type = group", "type = group GROUP BY name"} {
		got := render(f.bearer, query)
		if !strings.Contains(got, "<i>sf-child:sf-root:urgent:urgent</i>") || !strings.Contains(got, "<i>sf-root:nobody:calm:no tags</i>") {
			t.Errorf("%s: %s", query, got)
		}
		if strings.Contains(got, "sf-outside") {
			t.Errorf("%s: a confined reader sees the owner above the scope: %s", query, got)
		}
		if got := render(admin, query); !strings.Contains(got, "<i>sf-root:sf-outside:calm:no tags</i>") {
			t.Errorf("%s: control, an administrator sees the owner: %s", query, got)
		}
	}
	if got := render(f.bearer, "type = note"); !strings.Contains(got, "<i>sf-nIn:sf-child:calm:no tags</i>") {
		t.Errorf("note rows: %s", got)
	}
}

// Resource cards know the category of their owner, as group and note cards do.
func TestResourceCardsKnowTheirOwnersCategory(t *testing.T) {
	tc := SetupTestEnv(t)
	category := &models.Category{Name: "Client"}
	if err := tc.DB.Create(category).Error; err != nil {
		t.Fatal(err)
	}
	owner := &models.Group{Name: "acme", CategoryId: &category.ID}
	if err := tc.DB.Create(owner).Error; err != nil {
		t.Fatal(err)
	}
	if err := tc.DB.Create(&models.Resource{Name: "logo", OwnerId: &owner.ID, ResourceCategoryId: 1}).Error; err != nil {
		t.Fatal(err)
	}
	resources, err := tc.AppCtx.GetResources(0, 10, &query_models.ResourceSearchQuery{})
	if err != nil || len(resources) != 1 {
		t.Fatalf("%d resources, %v", len(resources), err)
	}
	if o := resources[0].Owner; o == nil || o.Name != "acme" || o.Category == nil || o.Category.Name != "Client" {
		t.Errorf("owner of the card: %+v", o)
	}
}

// The editor's lint warns about a tag that does not exist and about a column the
// query's results do not have.
func TestLintReportsUnknownTagsAndColumns(t *testing.T) {
	tc := SetupTestEnv(t)
	if err := tc.DB.Create(&models.Tag{Name: "Urgent"}).Error; err != nil {
		t.Fatal(err)
	}
	for content, want := range map[string]string{
		`[conditional tag="urgent"]x[/conditional]`:                             "",
		`[conditional tag="urgnt"]x[/conditional]`:                              "urgnt",
		`[mrql query="type = note" format="table" columns="name, startDate"]`:   "",
		`[mrql query="type = note" format="table" columns="name, contentType"]`: "contentType",
	} {
		rr := tc.MakeRequest(http.MethodPost, "/v1/shortcodes/lint", map[string]any{"content": content})
		var out struct {
			Issues []struct{ Message string } `json:"issues"`
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s: %d %v", content, rr.Code, err)
		}
		if want == "" && len(out.Issues) > 0 || want != "" && (len(out.Issues) != 1 || !strings.Contains(out.Issues[0].Message, want)) {
			t.Errorf("%s: %+v", content, out.Issues)
		}
	}
}
