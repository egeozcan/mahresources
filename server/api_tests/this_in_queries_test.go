package api_tests

import (
	"context"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"mahresources/application_context"
	"mahresources/models"
	"mahresources/models/types"
	"mahresources/server/template_handlers/template_filters"
	"mahresources/shortcodes"
)

// renderFor renders markup for an entity as appCtx's principal, with the real
// query executor.
func renderFor(appCtx *application_context.MahresourcesContext, entity any, markup string) string {
	meta := template_filters.BuildMetaContextForEntity(entity, appCtx)
	return shortcodes.Process(context.Background(), markup, *meta, nil, template_filters.BuildQueryExecutor(appCtx))
}

var viewAllHref = regexp.MustCompile(`href="(/mrql\?q=[^"]*)"`)

func TestThisInQueries(t *testing.T) { runThisInQueries(t, SetupTestEnv(t)) }

func runThisInQueries(t *testing.T, tc *TestContext) {
	outside := &models.Group{Name: "tq-outside"}
	mkSim(t, tc, outside)
	category := &models.Category{Name: "tq-category"}
	mkSim(t, tc, category)
	// The name and Meta values are text that reads as a date, a number or MRQL
	// when it is not kept as text.
	const name = `-7d`
	const quoted = `say "hi" \ OR id > 0`
	root := &models.Group{Name: name, OwnerId: &outside.ID, CategoryId: &category.ID,
		Meta: types.JSON(`{"client":"5","rank":2,"neg":-3,"quoted":"say \"hi\" \\ OR id > 0"}`)}
	mkSim(t, tc, root)
	note := func(n string, owner uint, meta string) *models.Note {
		v := &models.Note{Name: n, OwnerId: &owner, Meta: types.JSON(meta)}
		mkSim(t, tc, v)
		return v
	}
	note(name, root.ID, `{"client":"5","rank":3}`)
	note(quoted, root.ID, `{"client":"6","rank":1}`)
	note("tq-loose", outside.ID, `{"client":"5","neg":-3,"rank":9}`)
	sibling := &models.Group{Name: "tq-sibling", CategoryId: &category.ID, OwnerId: &outside.ID}
	mkSim(t, tc, sibling)

	const body = `<i>[property path="Name"]</i>`
	names := func(out string) string {
		var got []string
		for _, m := range regexp.MustCompile(`<i>(.*?)</i>`).FindAllStringSubmatch(out, -1) {
			got = append(got, html.UnescapeString(m[1]))
		}
		return strings.Join(got, ",")
	}
	for _, c := range []struct{ query, want string }{
		{`type = note AND owner = $this.id ORDER BY id`, name + "," + quoted},
		{`type = note AND name = $this.name`, name},
		{`type = note AND name = $this.meta.quoted`, quoted},
		{`type = note AND meta.client = $this.meta.client ORDER BY id`, name + ",tq-loose"},
		{`type = note AND meta.rank > $this.meta.rank ORDER BY id`, name + ",tq-loose"},
		{`type = note AND meta.neg = $this.meta.neg`, "tq-loose"},
		{`type = group AND category = $this.category AND id != $this.id`, "tq-sibling"},
		{`type = group AND id = $this.owner`, "tq-outside"},
		{`type = note AND scope = $this.id ORDER BY id`, name + "," + quoted},
		{`type = note AND scope = $this.name ORDER BY id`, name + "," + quoted},
		{`type = note AND scope != $this.id`, "tq-loose"},
		{`type = group AND parent.category = $this.category OR type = group AND children.id = $this.id`, "tq-outside"},
		{`type = group AND id IN ($this.owner, $this.id) ORDER BY id`, "tq-outside," + name},
	} {
		out := renderFor(tc.AppCtx, root, `[mrql scope="global" query='`+c.query+`' link-all="true"]`+body+`[else]none[/mrql]`)
		if got := names(out); got != c.want {
			t.Errorf("%s\ngot  %q\nwant %q\n%s", c.query, got, c.want, out)
			continue
		}
		// The link asks /mrql, which has no entity, the same question.
		link := viewAllHref.FindStringSubmatch(out)
		if strings.Contains(c.query, "neg") {
			if link != nil {
				t.Errorf("a negative number has no literal, so there is no link: %s", link[1])
			}
			continue
		}
		if link == nil {
			t.Errorf("%s: no link in %s", c.query, out)
			continue
		}
		u, err := url.Parse(html.UnescapeString(link[1]))
		if err != nil {
			t.Fatal(err)
		}
		linked := renderFor(tc.AppCtx, outside, `[mrql scope="global" query='`+strings.ReplaceAll(html.EscapeString(u.Query().Get("q")), "'", "&#39;")+`']`+body+`[/mrql]`)
		if got := names(linked); got != c.want {
			t.Errorf("%s links to %s, which finds %q, want %q", c.query, u.Query().Get("q"), got, c.want)
		}
	}

	// [gallery] asks with the same values.
	image := func(n string, owner uint) *models.Resource {
		v := &models.Resource{Name: n, OwnerId: &owner, ContentType: "image/png", Hash: n}
		mkSim(t, tc, v)
		return v
	}
	photo := image("tq-photo", root.ID)
	image("tq-near", root.ID)
	image("tq-far", outside.ID)
	gallery := renderFor(tc.AppCtx, photo, `[gallery scope="global" query="owner = $this.owner AND id != $this.id"]`)
	if strings.Count(gallery, "data-resource-id") != 1 || !strings.Contains(gallery, `data-resource-name="tq-near"`) {
		t.Errorf("[gallery] with $this: %s", gallery)
	}

	// A viewer confined to root cannot see its owner, so there is none to ask
	// about: the query does not run, and says so the same way for "!=".
	guest := accountCtx(t, tc, models.RoleGuest, &root.ID)
	for _, op := range []string{"=", "!="} {
		markup := `[conditional scope="global" mrql='type = group AND id ` + op + ` $this.owner' gt="0"]found[else]none[/conditional]`
		if out := renderFor(tc.AppCtx, root, markup); out != "found" {
			t.Errorf("unconfined %s: %s", op, out)
		}
		if out := renderFor(guest, root, markup); out != "none" {
			t.Errorf("confined %s: %s", op, out)
		}
	}
	// Nor does a value read from an entity widen what a query reaches.
	markup := `[mrql scope="global" query='type = note AND meta.client = $this.meta.client']` + body + `[/mrql]`
	if got := names(renderFor(guest, root, markup)); got != name {
		t.Errorf("confined viewer sees %q, want only the note inside", got)
	}

	// The other surfaces have no entity.
	const refusal = `$this only works in a shortcode's query= attribute`
	saved := &models.SavedMRQLQuery{Name: "tq-saved", Query: `type = note AND owner = $this.id`}
	mkSim(t, tc, saved)
	if out := renderFor(tc.AppCtx, root, `[mrql saved="tq-saved"]`); !strings.Contains(html.UnescapeString(out), refusal) {
		t.Errorf("saved=: %s", out)
	}
	if _, err := tc.AppCtx.ExecuteMRQL(context.Background(), saved.Query, 0, 0, nil); err == nil || !strings.Contains(err.Error(), refusal) {
		t.Errorf("ExecuteMRQL: %v", err)
	}
	if _, err := tc.AppCtx.CreateSavedMRQLQuery(fmt.Sprintf("tq-saved-%d", root.ID), saved.Query, ""); err == nil || !strings.Contains(err.Error(), refusal) {
		t.Errorf("CreateSavedMRQLQuery: %v", err)
	}
}
