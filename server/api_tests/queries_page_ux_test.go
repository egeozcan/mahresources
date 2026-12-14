package api_tests

import (
	"fmt"
	"html"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"mahresources/models"
)

// queryCard returns the markup of the /queries card whose title is name.
func queryCard(t *testing.T, body, name string) string {
	t.Helper()
	parts := strings.Split(body, `<article class="card query-card`)
	for _, p := range parts[1:] {
		end := strings.Index(p, "</article>")
		if end < 0 {
			continue
		}
		card := p[:end]
		if strings.Contains(card, ">"+html.EscapeString(name)+"</a>") {
			return card
		}
	}
	t.Fatalf("no card titled %q on the page", name)
	return ""
}

func getPage(t *testing.T, tc *TestContext, url string, headers map[string]string) string {
	t.Helper()
	resp := doReq(tc, http.MethodGet, url, headers, nil, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("GET %s = %d: %s", url, resp.Code, resp.Body.String())
	}
	return resp.Body.String()
}

var chipRe = regexp.MustCompile(`<span class="card-badge card-badge--muted">([^<]*)</span>`)

func TestQueryListCards(t *testing.T) {
	tc := SetupTestEnv(t)

	twelve := make([]string, 12)
	for i := range twelve {
		twelve[i] = fmt.Sprintf(":p%d", i)
	}
	tc.DB.Create(&models.Query{Name: "ux params", Text: "SELECT :ownerId AS a, :since AS b, :ownerId AS c", Description: "Owner's <files>"})
	tc.DB.Create(&models.Query{Name: "ux plain", Text: "SELECT 1 AS one"})
	tc.DB.Create(&models.Query{Name: "ux many", Text: "SELECT " + strings.Join(twelve, ", ")})
	tc.DB.Create(&models.Query{Name: "ux cast", Text: "SELECT :id::int AS v"})
	tc.DB.Create(&models.Query{Name: "ux description only", Text: "  \n", Description: "Only words"})
	verbatim := "SELECT '\"<b>&amp;</b>\"' AS x,\n  'it''s' AS y"
	tc.DB.Create(&models.Query{Name: "ux verbatim", Text: verbatim})

	body := getPage(t, tc, "/queries", nil)

	t.Run("parameter chips and description", func(t *testing.T) {
		card := queryCard(t, body, "ux params")
		chips := chipRe.FindAllStringSubmatch(card, -1)
		if len(chips) != 2 || chips[0][1] != ":ownerId" || chips[1][1] != ":since" {
			t.Fatalf("chips = %q, want [:ownerId :since]", chips)
		}
		if !strings.Contains(card, `<span class="sr-only">Parameters:</span>`) {
			t.Error("the chip row has no sr-only label")
		}
		if !strings.Contains(card, "Owner&#39;s &lt;files&gt;") {
			t.Error("the description is missing or not escaped")
		}
		if !strings.Contains(card, `class="card-description" x-show="$store.savedSetting.localSettings.showDescriptions ?? true"`) {
			t.Error("the description wrapper does not follow the show-descriptions setting")
		}
	})

	t.Run("more than eight chips", func(t *testing.T) {
		card := queryCard(t, body, "ux many")
		chips := chipRe.FindAllStringSubmatch(card, -1)
		if len(chips) != 9 || chips[7][1] != ":p7" || chips[8][1] != "+4 more" {
			t.Fatalf("chips = %q, want :p0..:p7 then +4 more", chips)
		}
	})

	t.Run("run links", func(t *testing.T) {
		plain := queryCard(t, body, "ux plain")
		var q models.Query
		tc.DB.Where("name = ?", "ux plain").First(&q)
		if !strings.Contains(plain, fmt.Sprintf(`href="/query?id=%d&amp;run=1"`, q.ID)) {
			t.Error("the zero-parameter card has no run=1 link")
		}
		if !strings.Contains(plain, `aria-label="Run ux plain">Run</a>`) {
			t.Error(`the zero-parameter Run link should read "Run" with the label "Run ux plain"`)
		}
		params := queryCard(t, body, "ux params")
		if !strings.Contains(params, `aria-label="Run ux params: enter parameters first">Run<span aria-hidden="true">…</span></a>`) {
			t.Error(`the parameterised Run link should read "Run…" with "Run" first in its label`)
		}
		cast := queryCard(t, body, "ux cast")
		if c := chipRe.FindAllStringSubmatch(cast, -1); len(c) != 1 || c[0][1] != ":id" {
			t.Errorf(":id::int chips = %q, want [:id] (no phantom :i)", c)
		}
		if !strings.Contains(cast, "&amp;run=1") {
			t.Error(":id::int still offers Run, as today")
		}
		if strings.Contains(plain, ">Edit<") {
			t.Error("cards carry no Edit button")
		}
	})

	t.Run("description without SQL", func(t *testing.T) {
		card := queryCard(t, body, "ux description only")
		if !strings.Contains(card, "Only words") {
			t.Error("a query with a description and blank SQL hides its description")
		}
		if strings.Contains(card, "query-card-sql") || strings.Contains(card, "run=1") || strings.Contains(card, "card-badge") {
			t.Error("a blank-SQL card shows a preview, chips or Run")
		}
	})

	t.Run("verbatim SQL", func(t *testing.T) {
		card := queryCard(t, body, "ux verbatim")
		m := regexp.MustCompile(`(?s)<pre class="query-card-sql[^"]*"><code>(.*?)</code></pre>`).FindStringSubmatch(card)
		if m == nil {
			t.Fatal("no SQL preview")
		}
		if got := html.UnescapeString(m[1]); got != verbatim {
			t.Fatalf("preview = %q, want %q", got, verbatim)
		}
	})

	t.Run("bare x-data on the card wrapper", func(t *testing.T) {
		card := queryCard(t, body, "ux plain")
		if !strings.Contains(card, "<div x-data>") {
			t.Error("the card wrapper lost its x-data; the description's x-show needs an x-data ancestor")
		}
		if strings.Contains(card, `"entity"`) {
			t.Error("the card still ships the entity JSON")
		}
	})

	t.Run("sidebar says SQL", func(t *testing.T) {
		for _, url := range []string{"/queries", "/queries/timeline"} {
			page := getPage(t, tc, url, nil)
			if !regexp.MustCompile(`<label[^>]*for="[^"]*"[^>]*>\s*SQL\s*</label>`).MatchString(page) && !strings.Contains(page, ">SQL<") {
				t.Errorf("%s: the Text filter is not labelled SQL", url)
			}
		}
	})

	t.Run("cards in the timeline preview fragment", func(t *testing.T) {
		frag := getPage(t, tc, "/queries.body", nil)
		if !strings.Contains(frag, "&amp;run=1") || !strings.Contains(frag, "query-card-params") {
			t.Error("/queries.body does not carry the new card markup")
		}
	})
}

func TestQueryListCardsWithoutRunAccess(t *testing.T) {
	tc := setupAuthEnv(t)
	g := &models.Group{Name: "ux-scope"}
	tc.DB.Create(g)
	tc.DB.Create(&models.Query{Name: "ux scoped", Text: "SELECT :a AS a"})

	scoped := scopedUserBearer(t, tc, g.ID)
	body := getPage(t, tc, "/queries", map[string]string{"Authorization": scoped})
	card := queryCard(t, body, "ux scoped")
	if strings.Contains(card, "run=1") {
		t.Error("a group-limited account is offered Run, which the runner refuses")
	}
	if !strings.Contains(card, ":a</span>") {
		t.Error("the chips should still show without Run")
	}
}

func TestQueryDetailPage(t *testing.T) {
	tc := SetupTestEnv(t)
	sqlText := "\n  SELECT :ownerId AS a,\n    :since AS b, :a_b AS c, :_x AS d  -- 'x' < \"y\" & z\n"
	q := &models.Query{Name: "ux detail", Text: sqlText, Description: "Shows owners"}
	tc.DB.Create(q)
	plain := &models.Query{Name: "ux detail plain", Text: "SELECT 1 AS one"}
	tc.DB.Create(plain)
	blank := &models.Query{Name: "ux detail blank", Text: " \n "}
	tc.DB.Create(blank)
	cast := &models.Query{Name: "ux detail cast", Text: "SELECT :id::int AS v"}
	tc.DB.Create(cast)

	body := getPage(t, tc, fmt.Sprintf("/query?id=%d&p.ownerId=%s", q.ID, "%22%3E%3Cb%3Ehi"), nil)

	t.Run("form, labels and inputs", func(t *testing.T) {
		if !strings.Contains(body, `<form class="query-run-form`) || !strings.Contains(body, `method="get" action="/query"`) {
			t.Fatal("no GET run form")
		}
		if !strings.Contains(body, fmt.Sprintf(`<input type="hidden" name="id" value="%d">`, q.ID)) {
			t.Error("the form has no hidden id")
		}
		if !strings.Contains(body, `<fieldset class="min-w-0" aria-describedby="query-run-help">`) {
			t.Error("the parameters are not a fieldset tied to the hint")
		}
		for i, name := range []string{"ownerId", "since", "a_b", "_x"} {
			label := fmt.Sprintf(`<label for="query-param-input-%d" class="[^"]*">%s</label>`, i, name)
			if !regexp.MustCompile(label).MatchString(body) {
				t.Errorf("no label for %s", name)
			}
			input := fmt.Sprintf(`id="query-param-input-%d" name="p.%s"`, i, name)
			if !strings.Contains(body, input) {
				t.Errorf("no input %s", input)
			}
		}
	})

	t.Run("values come from the page address, escaped", func(t *testing.T) {
		if !strings.Contains(body, `name="p.ownerId" value="&quot;&gt;&lt;b&gt;hi"`) {
			t.Error(`the ownerId input does not carry ?p.ownerId= as an escaped value`)
		}
		if !strings.Contains(body, `name="p.since" value=""`) {
			t.Error("a parameter missing from the address should have an empty value")
		}
	})

	t.Run("parameter names round-trip through data-query-params", func(t *testing.T) {
		m := regexp.MustCompile(`data-query-params='([^']*)'`).FindStringSubmatch(body)
		if m == nil || html.UnescapeString(m[1]) != `["ownerId","since","a_b","_x"]` {
			t.Fatalf("data-query-params = %v", m)
		}
	})

	t.Run("SQL block has no whitespace around the text", func(t *testing.T) {
		m := regexp.MustCompile(`(?s)<code x-ref="query" class="query-code">(.*?)</code>`).FindStringSubmatch(body)
		if m == nil {
			t.Fatal("no SQL block")
		}
		if got := html.UnescapeString(m[1]); got != sqlText {
			t.Fatalf("SQL block = %q, want exactly %q", got, sqlText)
		}
	})

	t.Run("one open tag mentions query-results", func(t *testing.T) {
		if n := len(regexp.MustCompile(`<[a-zA-Z][^>]*query-results`).FindAllString(body, -1)); n != 1 {
			t.Fatalf("%d open tags contain query-results, want exactly 1", n)
		}
	})

	t.Run("description wrapper", func(t *testing.T) {
		if !strings.Contains(body, `<div class="query-description">`) {
			t.Error("no query-description wrapper")
		}
	})

	t.Run("zero-parameter query has no fieldset", func(t *testing.T) {
		page := getPage(t, tc, fmt.Sprintf("/query?id=%d", plain.ID), nil)
		if !strings.Contains(page, `<form class="query-run-form`) || strings.Contains(page, `aria-describedby="query-run-help"`) {
			t.Error("a query without parameters should have the form and no fieldset")
		}
	})

	t.Run("blank SQL", func(t *testing.T) {
		page := getPage(t, tc, fmt.Sprintf("/query?id=%d", blank.ID), nil)
		if strings.Contains(page, "query-run-form") || !strings.Contains(page, "This query has no SQL yet.") {
			t.Error("a blank query should show the no-SQL note and no form")
		}
	})

	t.Run("a parameter followed by a cast still gets its input", func(t *testing.T) {
		page := getPage(t, tc, fmt.Sprintf("/query?id=%d", cast.ID), nil)
		if !strings.Contains(page, `name="p.id"`) || strings.Contains(page, `name="p.i"`) {
			t.Error(":id::int should render one input named p.id")
		}
	})
}

func TestQueryDetailPageWithoutRunAccess(t *testing.T) {
	tc := setupAuthEnv(t)
	g := &models.Group{Name: "ux-detail-scope"}
	tc.DB.Create(g)
	q := &models.Query{Name: "ux detail scoped", Text: "SELECT :a AS a"}
	tc.DB.Create(q)
	scoped := scopedUserBearer(t, tc, g.ID)
	page := getPage(t, tc, fmt.Sprintf("/query?id=%d", q.ID), map[string]string{"Authorization": scoped})
	if strings.Contains(page, "query-run-form") {
		t.Error("a group-limited account gets a run form the runner refuses")
	}
	if !strings.Contains(page, "This account can't run saved SQL: saved SQL queries are not available for group-limited accounts.") {
		t.Error("the note does not say why Run is missing")
	}
}
