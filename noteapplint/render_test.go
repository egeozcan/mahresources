package noteapplint

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

const renderRSVP = `<h1>Party RSVP</h1>
<form id="f" aria-label="RSVP">
  <label for="n">Your name</label>
  <input id="n" autocomplete="name">
  <label>Coming? <select id="g"><option>yes</option></select></label>
  <input id="x" aria-label="Guests">
  <input type="hidden" name="h">
  <textarea id="t"></textarea>
  <button type="submit">Send RSVP</button>
  <input type="submit" value="Also send">
</form>
<h2>Who is coming</h2>
<div role="status"></div>
<script>
  mah.create('rsvps', {name: 'x'});
  mah.list("rsvps", {page: 1});
  mah.update('rsvps', 'k', {});
  mah.remove('rsvps', 'k');
  mah.query('open_tasks', {q: 'a'});
  mah.query(name, {});
  mah.info();
</script>`

func TestRender_ReportsWhatTheCodeDoes(t *testing.T) {
	r := Describe(renderRSVP, []RenderGrant{
		{Name: "rsvps", Kind: "collection", Ops: []string{"list", "create"}},
		{Name: "open_tasks", Kind: "query", Ops: []string{"query"}},
	})

	names := map[string]string{}
	for _, c := range r.Controls {
		names[c.ID] = c.Name
	}
	want := map[string]string{"n": "Your name", "g": "Coming? yes", "x": "Guests", "t": ""}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("control names = %v, want %v", names, want)
	}
	for _, c := range r.Controls {
		if c.Type == "hidden" {
			t.Fatalf("a hidden input is not a control: %+v", c)
		}
	}

	var buttons []string
	for _, b := range r.Buttons {
		buttons = append(buttons, b.Name)
	}
	if !reflect.DeepEqual(buttons, []string{"Send RSVP", "Also send"}) {
		t.Fatalf("buttons = %v", buttons)
	}
	if len(r.Headings) != 2 || r.Headings[0].Level != 1 || r.Headings[1].Text != "Who is coming" {
		t.Fatalf("headings = %+v", r.Headings)
	}
	if r.LiveRegions != 1 || r.Forms != 1 {
		t.Fatalf("live regions %d forms %d", r.LiveRegions, r.Forms)
	}

	type key struct{ m, g string }
	got := map[key]int{}
	dynamic := 0
	for _, c := range r.Calls {
		if c.Dynamic {
			dynamic++
			continue
		}
		got[key{c.Method, c.Grant}]++
		if c.Line == 0 {
			t.Errorf("call %+v has no line", c)
		}
	}
	for _, k := range []key{{"create", "rsvps"}, {"list", "rsvps"}, {"update", "rsvps"}, {"remove", "rsvps"}, {"query", "open_tasks"}} {
		if got[k] != 1 {
			t.Errorf("missing call %v in %+v", k, r.Calls)
		}
	}
	if dynamic != 1 {
		t.Errorf("dynamic calls = %d, want 1", dynamic)
	}

	// update and remove are not permitted by the rsvps grant here.
	joined := strings.Join(r.Problems, "\n")
	if !strings.Contains(joined, "update") || !strings.Contains(joined, "delete") {
		t.Errorf("problems should name the unpermitted ops: %v", r.Problems)
	}
	if strings.Contains(joined, "open_tasks") {
		t.Errorf("a permitted query was flagged: %v", r.Problems)
	}
}

func TestRender_UnknownGrantAndWrongKind(t *testing.T) {
	r := Describe(`<script>mah.create('typo', {}); mah.query('rsvps', {}); mah.list('open_tasks')</script>`,
		[]RenderGrant{{Name: "rsvps", Kind: "collection", Ops: []string{"list", "create"}}, {Name: "open_tasks", Kind: "query", Ops: []string{"query"}}})
	joined := strings.Join(r.Problems, "\n")
	for _, w := range []string{`"typo"`, `query`, `list`} {
		if !strings.Contains(joined, w) {
			t.Errorf("problems %v lack %q", r.Problems, w)
		}
	}
	if len(r.Problems) != 3 {
		t.Errorf("problems = %v", r.Problems)
	}
}

func TestRender_NoGrantsKnownSkipsProblems(t *testing.T) {
	r := Describe(`<script>mah.create('whatever', {})</script>`, nil)
	if len(r.Problems) != 0 || len(r.Calls) != 1 {
		t.Fatalf("%+v", r)
	}
}

func TestRender_JSONHasNoNullLists(t *testing.T) {
	b, _ := json.Marshal(Describe(`<p>hi</p>`, []RenderGrant{}))
	for _, k := range []string{"controls", "buttons", "headings", "calls", "problems"} {
		if !strings.Contains(string(b), `"`+k+`":[]`) {
			t.Errorf("%s is not an empty list in %s", k, b)
		}
	}
}

func TestRender_ScriptAndStyleTextIsNotLabelText(t *testing.T) {
	r := Describe(`<label for="a">Name<script>var x = 1</script></label><input id="a">`, nil)
	if len(r.Controls) != 1 || r.Controls[0].Name != "Name" {
		t.Fatalf("%+v", r.Controls)
	}
}
