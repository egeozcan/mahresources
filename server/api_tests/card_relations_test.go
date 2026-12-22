package api_tests

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"gorm.io/gorm"
	"mahresources/models"
)

// cardTemplate prints what a card knows of its entity's relations.
const cardTemplate = `<i class="probe">[property path="Name"]:[property path="Owner.Name" default="nobody"]:[property path="Owner.Category.Name" default="no category"]:[property path="Owner.Owner.Name" default="nobody"]:[conditional tag="URGENT"]urgent[else]calm[/conditional]:[property path="Tags" format="list" default="no tags"]</i>`

var cardProbe = regexp.MustCompile(`<i class="probe">([^<]*)</i>`)

type cardsFixture struct {
	category           *models.Category
	noteType           *models.NoteType
	resourceCategory   *models.ResourceCategory
	outside, root, sub *models.Group
	note               *models.Note
	resource           *models.Resource
	tag                *models.Tag
	series             *models.Series
	relation           *models.GroupRelation
	template           func(string)
	cards              int
}

// buildCards makes outside > root > sub > 12 groups, 12 notes and 12 resources,
// linked to each other so that every detail page embeds some of them as cards.
func buildCards(t *testing.T, tc *TestContext) *cardsFixture {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	create := func(row any) { t.Helper(); must(tc.DB.Create(row).Error) }
	f := &cardsFixture{cards: 12}
	f.category = &models.Category{Name: "cards-cat", CustomSummary: cardTemplate, CustomMRQLResult: cardTemplate, CustomEntityPickerResult: cardTemplate}
	f.noteType = &models.NoteType{Name: "cards-type", CustomSummary: cardTemplate, CustomMRQLResult: cardTemplate, CustomEntityPickerResult: cardTemplate}
	f.resourceCategory = &models.ResourceCategory{Name: "cards-rc", CustomSummary: cardTemplate, CustomMRQLResult: cardTemplate, CustomEntityPickerResult: cardTemplate}
	create(f.category)
	create(f.noteType)
	create(f.resourceCategory)
	f.template = func(body string) {
		t.Helper()
		for _, carrier := range []any{f.category, f.noteType, f.resourceCategory} {
			must(tc.DB.Model(carrier).Updates(map[string]any{"custom_summary": body, "custom_mrql_result": body}).Error)
		}
	}
	f.tag = &models.Tag{Name: "urgent"}
	f.series = &models.Series{Name: "cards-series", Slug: "cards-series"}
	create(f.tag)
	create(f.series)
	group := func(name string, owner *models.Group) *models.Group {
		g := &models.Group{Name: name, CategoryId: &f.category.ID, Meta: []byte(`{}`)}
		if owner != nil {
			g.OwnerId = &owner.ID
		}
		create(g)
		return g
	}
	link := func(model any, association string, values ...any) {
		t.Helper()
		must(tc.DB.Model(model).Association(association).Append(values...))
	}
	f.outside = group("outside-secret", nil)
	f.root = group("cards-root", f.outside)
	f.sub = group("cards-sub", f.root)
	relationType := &models.GroupRelationType{Name: "linked", FromCategoryId: &f.category.ID, ToCategoryId: &f.category.ID}
	create(relationType)
	for i := range f.cards {
		g := group(fmt.Sprintf("leaf-%02d", i), f.sub)
		n := &models.Note{Name: fmt.Sprintf("note-%02d", i), OwnerId: &f.sub.ID, NoteTypeId: &f.noteType.ID, Meta: []byte(`{}`)}
		create(n)
		r := &models.Resource{Name: fmt.Sprintf("pic-%02d", i), OwnerId: &f.sub.ID, ResourceCategoryId: f.resourceCategory.ID, SeriesID: &f.series.ID, Hash: fmt.Sprint("h", i), Meta: []byte(`{}`), OwnMeta: []byte(`{}`)}
		create(r)
		for _, entity := range []any{g, n, r} {
			link(entity, "Tags", f.tag)
		}
		relation := &models.GroupRelation{FromGroupId: &f.sub.ID, ToGroupId: &g.ID, RelationTypeId: &relationType.ID}
		create(relation)
		link(f.sub, "RelatedGroups", g)
		link(f.sub, "RelatedNotes", n)
		link(f.sub, "RelatedResources", r)
		if i == 0 {
			f.note, f.resource, f.relation = n, r, relation
		} else {
			link(f.note, "Groups", g)
			link(f.note, "Resources", r)
			link(f.resource, "Groups", g)
			link(f.resource, "Notes", n)
		}
	}
	return f
}

func probes(body string) map[string]int {
	found := map[string]int{}
	for _, match := range cardProbe.FindAllStringSubmatch(body, -1) {
		found[html.UnescapeString(match[1])]++
	}
	return found
}

func probe(card string) string { return cardProbe.FindStringSubmatch(card)[1] }

func TestEmbeddedCardsLoadTheirRelations(t *testing.T) {
	runEmbeddedCardsLoadTheirRelations(t, setupAuthEnv(t))
}

func runEmbeddedCardsLoadTheirRelations(t *testing.T, tc *TestContext) {
	f := buildCards(t, tc)
	admin := roleBearer(t, tc, models.RoleAdmin)
	guest := scopedUserBearer(t, tc, f.root.ID)
	pages := map[string]string{
		"group":             fmt.Sprintf("/group?id=%d", f.sub.ID),
		"parent group":      fmt.Sprintf("/group?id=%d", f.root.ID),
		"tag":               fmt.Sprintf("/tag?id=%d", f.tag.ID),
		"note":              fmt.Sprintf("/note?id=%d", f.note.ID),
		"note text":         fmt.Sprintf("/note/text?id=%d", f.note.ID),
		"resource":          fmt.Sprintf("/resource?id=%d", f.resource.ID),
		"category":          fmt.Sprintf("/category?id=%d", f.category.ID),
		"note type":         fmt.Sprintf("/noteType?id=%d", f.noteType.ID),
		"resource category": fmt.Sprintf("/resourceCategory?id=%d", f.resourceCategory.ID),
		"series":            fmt.Sprintf("/series?id=%d", f.series.ID),
		"relation":          fmt.Sprintf("/relation?id=%d", f.relation.ID),
		"dashboard":         "/dashboard",
		"groups":            "/groups",
		"notes":             "/notes",
		"resources":         "/resources",
		"group hover card":  fmt.Sprintf("/hovercard?type=group&id=%d", f.sub.ID),
		"note hover card":   fmt.Sprintf("/hovercard?type=note&id=%d", f.note.ID),
		"resource hover":    fmt.Sprintf("/hovercard?type=resource&id=%d", f.resource.ID),
	}
	// want is what a card says, by the name of its entity. A confined reader sees
	// nothing above the root.
	want := func(card string, confined bool) string {
		name, _, _ := strings.Cut(card, ":")
		switch {
		case name == "outside-secret" && !confined:
			return name + ":nobody:no category:nobody:calm:no tags"
		case name == "cards-root" && confined:
			return name + ":nobody:no category:nobody:calm:no tags"
		case name == "cards-root":
			return name + ":outside-secret:cards-cat:nobody:calm:no tags"
		case name == "cards-sub" && confined:
			return name + ":cards-root:cards-cat:nobody:calm:no tags"
		case name == "cards-sub":
			return name + ":cards-root:cards-cat:outside-secret:calm:no tags"
		}
		return name + ":cards-sub:cards-cat:cards-root:urgent:urgent"
	}
	check := func(page, body string, confined bool) {
		t.Helper()
		cards := probes(body)
		// The JSON answers also carry the category, whose template is not a card.
		if strings.Contains(page, "render=") {
			delete(cards, probe(cardTemplate))
		}
		if len(cards) == 0 && page != "note text" {
			t.Errorf("%s: no card rendered", page)
		}
		for card := range cards {
			if expected := want(card, confined); card != expected {
				t.Errorf("%s (confined %v): card says %q, want %q", page, confined, card, expected)
			}
		}
		if confined && strings.Contains(body, "outside-secret") {
			t.Errorf("%s: shows the group above the reader's scope", page)
		}
	}
	for page, url := range pages {
		check(page, getHTML(t, tc, admin, url), false)
		check(page, getHTML(t, tc, guest, url), true)
	}

	for _, entity := range []string{"group", "note", "resource"} {
		for _, bearer := range []string{admin, guest} {
			confined := bearer == guest
			for _, mode := range []string{"list", "1"} {
				body, _ := json.Marshal(map[string]any{"query": "type = " + entity})
				rr := doReq(tc, http.MethodPost, "/v1/mrql?render="+mode, map[string]string{
					"Accept": "application/json", "Content-Type": "application/json", "Authorization": bearer,
				}, nil, strings.NewReader(string(body)))
				check(entity+" render="+mode, strings.NewReplacer(`\u003c`, "<", `\u003e`, ">", `\"`, `"`).Replace(rr.Body.String()), confined)
			}
			rr := doReq(tc, http.MethodGet, "/v1/entity-picker?entity="+entity, map[string]string{"Accept": "application/json", "Authorization": bearer}, nil, nil)
			check(entity+" picker", strings.NewReplacer(`\u003c`, "<", `\u003e`, ">", `\"`, `"`).Replace(rr.Body.String()), confined)
		}
	}
}

// A detail page loads each relation its cards ask for once, however many cards
// it shows, and nothing when they ask for none.
func TestEmbeddedCardsLoadEachRelationOnce(t *testing.T) {
	tc := setupAuthEnv(t)
	f := buildCards(t, tc)
	admin := roleBearer(t, tc, models.RoleAdmin)
	var statements atomic.Int64
	count := func(db *gorm.DB) {
		if !db.DryRun {
			statements.Add(1)
		}
	}
	if err := tc.DB.Callback().Query().Before("gorm:query").Register("test:card_queries", count); err != nil {
		t.Fatal(err)
	}
	if err := tc.DB.Callback().Row().Before("gorm:row").Register("test:card_rows", count); err != nil {
		t.Fatal(err)
	}
	get := func(url string) string {
		if query, ok := strings.CutPrefix(url, "mrql:"); ok {
			body, _ := json.Marshal(map[string]any{"query": query})
			rr := doReq(tc, http.MethodPost, "/v1/mrql?render=list", map[string]string{
				"Accept": "application/json", "Content-Type": "application/json", "Authorization": admin,
			}, nil, strings.NewReader(string(body)))
			return strings.NewReplacer(`\u003c`, "<", `\u003e`, ">", `\"`, `"`).Replace(rr.Body.String())
		}
		return getHTML(t, tc, admin, url)
	}
	measure := func(url, template string) (int64, int) {
		f.template(template)
		get(url) // fills what is cached across requests
		statements.Store(0)
		body := get(url)
		return statements.Load(), strings.Count(body, `<i class="probe">`)
	}
	const plain = `<i class="probe">[property path="Name"]</i>`
	for page, url := range map[string]string{
		"group": fmt.Sprintf("/group?id=%d", f.sub.ID),
		"tag":   fmt.Sprintf("/tag?id=%d", f.tag.ID),
		"note":  fmt.Sprintf("/note?id=%d", f.note.ID),
		"mrql":  "mrql:type = resource",
	} {
		base, cards := measure(url, plain)
		if cards < f.cards {
			t.Fatalf("%s: control, %d cards", page, cards)
		}
		for template, limit := range map[string]int64{
			strings.Replace(plain, "Name", "Tags", 1):                        1,
			strings.Replace(plain, "Name", "Owner.Name", 1):                  1,
			strings.Replace(plain, "Name", "Owner.Category.Name", 1):         2,
			strings.Replace(plain, "Name", "Owner.Owner.Name", 1):            2,
			`<i class="probe">[conditional tag="urgent"]x[/conditional]</i>`: 1,
		} {
			if got, _ := measure(url, template); got-base > limit {
				t.Errorf("%s: %s on %d cards took %d more statements, want at most %d", page, template, cards, got-base, limit)
			}
		}
	}
}
