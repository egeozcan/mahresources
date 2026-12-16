package api_tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"mahresources/models"
)

// Issues #151 and #163: a request value placed inside a single-quoted JS string
// in an Alpine expression is protected by HTML autoescape only in appearance.
// Autoescape turns ' into &#39;, the browser decodes it again while parsing the
// attribute, and Alpine then evaluates a string literal that the value has
// already closed. These tests read the attributes the way a browser does
// (decoded once) and look for the break-out.

// alpineExpressions returns the decoded value of every attribute Alpine
// evaluates as JavaScript: x-data, x-init and the other x-* directives, and
// the :bind and @event shorthands.
func alpineExpressions(t *testing.T, body string) []string {
	t.Helper()
	var exprs []string
	z := html.NewTokenizer(strings.NewReader(body))
	for {
		switch z.Next() {
		case html.ErrorToken:
			return exprs
		case html.StartTagToken, html.SelfClosingTagToken:
			for _, a := range z.Token().Attr {
				if strings.HasPrefix(a.Key, "x-") || strings.HasPrefix(a.Key, ":") || strings.HasPrefix(a.Key, "@") {
					exprs = append(exprs, a.Key+"="+a.Val)
				}
			}
		}
	}
}

// jsonStringLiteral matches a complete double-quoted JS/JSON string literal.
var jsonStringLiteral = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)

// assertNoBreakout fails when a decoded Alpine expression carries the payload
// outside a double-quoted string literal, i.e. the value escaped the literal
// the |json filter wrapped it in. Inside one it is only data, quotes included.
func assertNoBreakout(t *testing.T, body, breakout string) {
	t.Helper()
	for _, e := range alpineExpressions(t, body) {
		if strings.Contains(jsonStringLiteral.ReplaceAllString(e, `""`), breakout) {
			t.Errorf("a request value escaped its JS string literal in an Alpine expression: %s", e)
		}
	}
}

// jsonLit is the JS expression the |json filter renders for a string.
func jsonLit(t *testing.T, v string) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func adminExportXData(t *testing.T, body string) string {
	t.Helper()
	for _, e := range alpineExpressions(t, body) {
		if strings.HasPrefix(e, "x-data=adminExport(") {
			return strings.TrimPrefix(e, "x-data=")
		}
	}
	t.Fatalf("no adminExport x-data in the page")
	return ""
}

func TestAdminExportPreselectedGroupsAreOnlyIDs(t *testing.T) {
	tc := SetupTestEnv(t)
	cases := []struct {
		groups string
		want   string
	}{
		{"1,2,3", `adminExport({ preselectedIds: "1,2,3" })`},
		{"'+alert(document.domain)+'", `adminExport({ preselectedIds: "" })`},
		{"'});window.__xss=1;({a:'", `adminExport({ preselectedIds: "" })`},
		{"5,'x',7", `adminExport({ preselectedIds: "5,7" })`},
		{" 8 , 0, -1, 9x, 10", `adminExport({ preselectedIds: "8,10" })`},
		{"", `adminExport({ preselectedIds: "" })`},
	}
	for _, c := range cases {
		code, body := tc.getHTML(t, "/admin/export?groups="+url.QueryEscape(c.groups))
		if code != http.StatusOK {
			t.Fatalf("groups=%q: status %d", c.groups, code)
		}
		if got := adminExportXData(t, body); got != c.want {
			t.Errorf("groups=%q: x-data %q, want %q", c.groups, got, c.want)
		}
	}
}

func TestAutocompleterRequestValuesStayInsideTheirStrings(t *testing.T) {
	tc := SetupTestEnv(t)
	const payload = "x'+alert(1)+'"
	const breakout = "'+alert(1)+'"
	q := url.QueryEscape(payload)

	requests := map[string]string{
		"entity":        "/partials/autocompleter?profile=single&id=i1&elName=e&entity=" + q,
		"usage (tag)":   "/partials/autocompleter?profile=tag&id=i2&elName=e&usage=" + q,
		"usage (multi)": "/partials/autocompleter?profile=multi&id=i3&elName=e&usage=" + q,
		"elName":        "/partials/autocompleter?profile=single&id=i4&elName=" + q,
		"min":           "/partials/autocompleter?profile=single&id=i5&elName=e&min=" + q,
		"max":           "/partials/autocompleter?profile=single&id=i6&elName=e&max=" + q,
		"id":            "/partials/autocompleter?profile=single&elName=e&min=1&id=" + q,
		"title":         "/partials/autocompleter?profile=single&id=i7&elName=e&title=" + q,
	}
	for name, path := range requests {
		rr := doReq(tc, http.MethodGet, path, nil, nil, nil)
		if rr.Code != http.StatusOK {
			t.Errorf("%s: status %d", name, rr.Code)
			continue
		}
		t.Run(name, func(t *testing.T) { assertNoBreakout(t, rr.Body.String(), breakout) })
	}
}

// The listbox is named by a static aria-label, never by a bound expression, so
// the title reaches a screen reader as plain decoded text.
func TestAutocompleterListboxAccessibleName(t *testing.T) {
	tc := SetupTestEnv(t)
	cases := []struct{ name, query, want string }{
		{"supplied title", "&title=" + url.QueryEscape(`Pick 'a' "tag" <b>&`), `Pick 'a' "tag" <b>&`},
		// An empty title is the only way to reach the default: a request with
		// no title parameter inherits the site-wide "mahresources" title.
		{"default (empty title)", "&title=", "Select an option"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rr := doReq(tc, http.MethodGet, "/partials/autocompleter?profile=single&id=i8&elName=e"+c.query, nil, nil, nil)
			if rr.Code != http.StatusOK {
				t.Fatalf("status %d", rr.Code)
			}
			var labels []string
			z := html.NewTokenizer(strings.NewReader(rr.Body.String()))
			for tt := z.Next(); tt != html.ErrorToken; tt = z.Next() {
				if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
					continue
				}
				tok := z.Token()
				attrs := map[string]string{}
				for _, a := range tok.Attr {
					attrs[a.Key] = a.Val
				}
				if attrs["role"] == "listbox" {
					if _, bound := attrs[":aria-label"]; bound {
						t.Errorf("the listbox name is a bound expression: %q", attrs[":aria-label"])
					}
					labels = append(labels, attrs["aria-label"])
				}
			}
			if len(labels) != 1 || labels[0] != c.want {
				t.Errorf("role=listbox aria-label values %q, want exactly [%q]", labels, c.want)
			}
		})
	}
}

// The legitimate values the two first-party fetchers send must survive the
// validation: bulkSelection.js sends a Math.random() id and elName=editedId,
// mountEntitySelector.js an entity name and a generated id.
func TestAutocompleterKeepsLegitimateRequestValues(t *testing.T) {
	tc := SetupTestEnv(t)
	rr := doReq(tc, http.MethodGet, "/partials/autocompleter?profile=tag&usage=group&title=Edit%20tags&id=tagEditor_0.123456&elName=editedId&min=1&max=3", nil, nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("code %d", rr.Code)
	}
	exprs := strings.Join(alpineExpressions(t, rr.Body.String()), "\n")
	for _, want := range []string{`usage: "group"`, `name: "editedId"`, `parseInt("1")`, `parseInt("3")`, `"tagEditor_0.123456" + '-result-'`} {
		if !strings.Contains(exprs, want) {
			t.Errorf("missing %q in the Alpine expressions:\n%s", want, exprs)
		}
	}

	rr = doReq(tc, http.MethodGet, "/partials/autocompleter?profile=single&entity=resourceCategory&title=Category&id=entity-selector-3&standalone=true", nil, nil, nil)
	if !strings.Contains(strings.Join(alpineExpressions(t, rr.Body.String()), "\n"), `entity: "resourceCategory"`) {
		t.Errorf("entity name was dropped")
	}
}

// Ids and field names are validated against what HTML and forms allow (an id
// is non-empty with no whitespace; neither carries control characters), not
// against the spellings the built-in callers use: a colon-bearing id and a
// Unicode or spaced field name are legitimate and must survive.
func TestAutocompleterKeepsUnusualButValidIdsAndNames(t *testing.T) {
	tc := SetupTestEnv(t)
	cases := []struct{ id, name string }{
		{"selector:owner", "owner"},
		{"i1", "Gr\u00f6\u00dfe"},
		{"i2", "a b"},
		// A horizontal tab is a legal form field name character.
		{"i2t", "a\tb"},
		{"i3", "tags[0].name"},
		// |json and HTML autoescape encode each value for its context, so
		// these survive as data instead of being dropped (review round 2).
		{"i4", "R&D"},
		{"R&D", "e"},
		{"i5", "it's \"q\" \\ <b>"},
		{"a'b\"c\\d<i>&amp;", "e"},
		{"x'+alert(1)+'", "x'+alert(1)+'"},
	}
	for _, c := range cases {
		rr := doReq(tc, http.MethodGet, "/partials/autocompleter?profile=single&id="+url.QueryEscape(c.id)+"&elName="+url.QueryEscape(c.name), nil, nil, nil)
		if rr.Code != http.StatusOK {
			t.Errorf("id=%q name=%q: status %d", c.id, c.name, rr.Code)
			continue
		}
		body := rr.Body.String()
		exprs := strings.Join(alpineExpressions(t, body), "\n")
		for _, want := range []string{"name: " + jsonLit(t, c.name), jsonLit(t, c.id) + " + '-result-'"} {
			if !strings.Contains(exprs, want) {
				t.Errorf("id=%q name=%q: missing %q in:\n%s", c.id, c.name, want, exprs)
			}
		}
		z := html.NewTokenizer(strings.NewReader(body))
		var field, hidden, inputID bool
		for tt := z.Next(); tt != html.ErrorToken; tt = z.Next() {
			if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
				continue
			}
			for _, a := range z.Token().Attr {
				switch {
				case a.Key == "data-selector-field" && a.Val == c.name:
					field = true
				case a.Key == "name" && a.Val == c.name:
					hidden = true
				case a.Key == "id" && a.Val == c.id:
					inputID = true
				}
			}
		}
		if !field || !hidden || !inputID {
			t.Errorf("id=%q name=%q: data-selector-field=%v hidden name=%v input id=%v", c.id, c.name, field, hidden, inputID)
		}
	}
}

// An id or field name HTML or forms cannot carry is dropped rather than
// rendered: whitespace in an id, a control character in
// either. Non-ASCII whitespace is not HTML whitespace and is kept.
func TestAutocompleterDropsUnusableIdsAndNames(t *testing.T) {
	tc := SetupTestEnv(t)
	cases := []struct {
		id, name string
		badID    bool
	}{
		{"a b", "e", true},
		{"a\tb", "e", true},
		{"a\x01b", "e", true},
		{"i1", "a\x01b", false},
		{"i2", "a\nb", false},
	}
	for _, c := range cases {
		rr := doReq(tc, http.MethodGet, "/partials/autocompleter?profile=single&id="+url.QueryEscape(c.id)+"&elName="+url.QueryEscape(c.name), nil, nil, nil)
		if rr.Code != http.StatusOK {
			t.Errorf("id=%q name=%q: status %d", c.id, c.name, rr.Code)
			continue
		}
		bad, key := c.name, "name"
		if c.badID {
			bad, key = c.id, "id"
		}
		z := html.NewTokenizer(strings.NewReader(rr.Body.String()))
		for tt := z.Next(); tt != html.ErrorToken; tt = z.Next() {
			if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
				continue
			}
			for _, a := range z.Token().Attr {
				if a.Key == key && a.Val == bad {
					t.Errorf("id=%q name=%q: unusable value rendered as %s=%q", c.id, c.name, a.Key, a.Val)
				}
			}
		}
	}
}

// sectionConfigFormArg decodes the first argument of the page's
// sectionConfigForm(...) x-data call the way the browser evaluates it: the
// attribute is HTML-decoded, then the argument is a JS string literal.
func sectionConfigFormArg(t *testing.T, body string) string {
	t.Helper()
	for _, e := range alpineExpressions(t, body) {
		rest, ok := strings.CutPrefix(e, "x-data=sectionConfigForm(")
		if !ok {
			continue
		}
		dec := json.NewDecoder(strings.NewReader(rest))
		var got string
		if err := dec.Decode(&got); err != nil {
			t.Fatalf("the sectionConfigForm argument is not a string literal that decodes: %v\n%s", err, e)
		}
		return got
	}
	t.Fatalf("no sectionConfigForm x-data in the page")
	return ""
}

// R4-1: pongo2's escapejs rewrites a backslash followed by n into a real
// newline, so a stored extension value holding the two characters \n reached
// the browser as a line break inside the JSON string, JSON.parse failed and the
// form fell back to defaults. The argument must decode to the exact stored text.
func TestSectionConfigFormReceivesTheStoredJSONExactly(t *testing.T) {
	stored := []string{
		`{"future":"a\nb","tags":false}`,
		`{"future":"x\ry\\n","note":"quote \" and 'single' </script> &amp; \u2028"}`,
		`{"tags":false,"ownEntities":false}`,
	}
	for _, raw := range stored {
		tc := SetupTestEnv(t)
		cat := models.Category{Name: "sc-render-cat", SectionConfig: []byte(raw)}
		rc := models.ResourceCategory{Name: "sc-render-rc", SectionConfig: []byte(raw)}
		nt := models.NoteType{Name: "sc-render-nt", SectionConfig: []byte(raw)}
		for _, row := range []any{&cat, &rc, &nt} {
			if err := tc.DB.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}
		pages := map[string]string{
			"category":         "/category/edit?id=" + strconv.FormatUint(uint64(cat.ID), 10),
			"resourceCategory": "/resourceCategory/edit?id=" + strconv.FormatUint(uint64(rc.ID), 10),
			"noteType":         "/noteType/edit?id=" + strconv.FormatUint(uint64(nt.ID), 10),
		}
		for name, path := range pages {
			code, body := tc.getHTML(t, path)
			if code != http.StatusOK {
				t.Fatalf("%s: status %d", name, code)
			}
			if got := sectionConfigFormArg(t, body); got != raw {
				t.Errorf("%s: sectionConfigForm received %q, want the stored %q", name, got, raw)
			}
		}
	}
}

// R4-1: the hidden SectionConfig input submits nothing until the layout is
// edited, so a save of another field keeps the stored column.
func TestSectionConfigHiddenInputStartsEmpty(t *testing.T) {
	tc := SetupTestEnv(t)
	code, body := tc.getHTML(t, "/category/new")
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	z := html.NewTokenizer(strings.NewReader(body))
	for tt := z.Next(); tt != html.ErrorToken; tt = z.Next() {
		if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
			continue
		}
		attrs := map[string]string{}
		for _, a := range z.Token().Attr {
			attrs[a.Key] = a.Val
		}
		if attrs["name"] == "SectionConfig" {
			if attrs["value"] != "" || attrs[":value"] != "serialized()" {
				t.Errorf("SectionConfig input: value=%q :value=%q, want empty value and :value=serialized()", attrs["value"], attrs[":value"])
			}
			return
		}
	}
	t.Errorf("no SectionConfig input on /category/new")
}

// R7-7: the vitest event-order test installs its own listener, so it cannot
// notice the fieldset losing its window-capture submit guard. Assert the
// rendered attribute and the discard button for every carrier.
func TestSectionConfigFieldsetKeepsSubmitGuardAndDiscard(t *testing.T) {
	tc := SetupTestEnv(t)
	for _, path := range []string{"/category/new", "/resourceCategory/new", "/noteType/new"} {
		code, body := tc.getHTML(t, path)
		if code != http.StatusOK {
			t.Fatalf("%s: status %d", path, code)
		}
		z := html.NewTokenizer(strings.NewReader(body))
		found, discard := false, false
		for tt := z.Next(); tt != html.ErrorToken; tt = z.Next() {
			if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
				continue
			}
			tok := z.Token()
			attrs := map[string]string{}
			for _, a := range tok.Attr {
				attrs[a.Key] = a.Val
			}
			if tok.Data == "fieldset" && strings.HasPrefix(attrs["x-data"], "sectionConfigForm(") {
				found = true
				if got := attrs["@submit.window.capture"]; got != "blockSubmit($event, $el)" {
					t.Errorf("%s: @submit.window.capture = %q, want blockSubmit($event, $el)", path, got)
				}
			}
			if tok.Data == "button" && attrs["@click"] == "discardLayoutChanges()" {
				discard = true
				if attrs["type"] != "button" {
					t.Errorf("%s: discard button type = %q, want button", path, attrs["type"])
				}
			}
		}
		if !found {
			t.Errorf("%s: no sectionConfigForm fieldset", path)
		}
		if !discard {
			t.Errorf("%s: no discard layout button", path)
		}
	}
}

// The client parsed min and max with parseInt, which accepts surrounding
// whitespace. A padded value must still make the field required and cap the
// selection, and the template gets the trimmed number.
func TestAutocompleterKeepsPaddedMinAndMax(t *testing.T) {
	tc := SetupTestEnv(t)
	rr := doReq(tc, http.MethodGet, "/partials/autocompleter?profile=tag&usage=group&id=pad1&elName=f&min="+url.QueryEscape(" 1 ")+"&max="+url.QueryEscape(" 3 "), nil, nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("code %d", rr.Code)
	}
	exprs := strings.Join(alpineExpressions(t, rr.Body.String()), "\n")
	for _, want := range []string{`minimum: parseInt("1")`, `maximum: parseInt("3")`} {
		if !strings.Contains(exprs, want) {
			t.Errorf("missing %q in:\n%s", want, exprs)
		}
	}
	if !strings.Contains(rr.Body.String(), `id="pad1-required"`) {
		t.Errorf("a padded min=1 did not mark the field required")
	}
	for _, bad := range []string{"1x", "1 2", "", "  "} {
		rr := doReq(tc, http.MethodGet, "/partials/autocompleter?profile=tag&usage=group&id=pad2&elName=f&min="+url.QueryEscape(bad)+"&max="+url.QueryEscape(bad), nil, nil, nil)
		if strings.Contains(rr.Body.String(), `id="pad2-required"`) || strings.Contains(rr.Body.String(), "maximum:") {
			t.Errorf("min/max %q was accepted", bad)
		}
	}
}

// R6-10: with no id (or one the context provider dropped as invalid) the static
// markup and the Alpine bindings must still agree on one id, so aria-describedby
// points at the rendered error element.
func TestAutocompleterWithoutIdKeepsStaticAndBoundIdsInStep(t *testing.T) {
	tc := SetupTestEnv(t)
	for name, path := range map[string]string{
		"missing id":  "/partials/autocompleter?profile=single&elName=e",
		"dropped id":  "/partials/autocompleter?profile=single&elName=e&id=" + url.QueryEscape("a b"),
		"missing+min": "/partials/autocompleter?profile=single&elName=e&min=1",
	} {
		rr := doReq(tc, http.MethodGet, path, nil, nil, nil)
		if rr.Code != http.StatusOK {
			t.Fatalf("%s: status %d", name, rr.Code)
		}
		body := rr.Body.String()
		errorID, inputID := "", ""
		z := html.NewTokenizer(strings.NewReader(body))
		for tt := z.Next(); tt != html.ErrorToken; tt = z.Next() {
			if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
				continue
			}
			tok := z.Token()
			attrs := map[string]string{}
			for _, a := range tok.Attr {
				attrs[a.Key] = a.Val
			}
			if attrs["role"] == "alert" && strings.HasSuffix(attrs["id"], "-error") {
				errorID = attrs["id"]
			}
			if attrs["role"] == "combobox" {
				inputID = attrs["id"]
			}
		}
		if errorID == "" || errorID == "-error" || inputID == "" {
			t.Errorf("%s: error id %q, input id %q: want one non-empty fallback id", name, errorID, inputID)
			continue
		}
		if errorID != inputID+"-error" {
			t.Errorf("%s: error element id %q does not extend the input id %q", name, errorID, inputID)
		}
		found := false
		for _, e := range alpineExpressions(t, body) {
			if !strings.HasPrefix(e, ":aria-describedby=") {
				continue
			}
			found = true
			if !strings.Contains(e, jsonLit(t, inputID)+" + '-error'") {
				t.Errorf("%s: bound aria-describedby %q does not name %q", name, e, errorID)
			}
		}
		if !found {
			t.Errorf("%s: no bound aria-describedby", name)
		}
	}
}

// The display pages put an entity's GUID into an onclick handler that copies it
// to the clipboard. A GUID can arrive from an imported archive, so it is
// untrusted. The browser decodes the attribute once before running it; the GUID
// must still be a single JSON string literal argument at that point.
func TestDisplayPageGUIDCopyHandlerKeepsGUIDInsideItsString(t *testing.T) {
	tc := SetupTestEnv(t)
	hostile := []string{
		`x');alert(1);('`,
		`</script><svg onload=alert(1)>"`,
		`a\'b"c` + "`${1}`",
	}
	copyHandler := regexp.MustCompile(`^navigator\.clipboard\.writeText\(("(?:[^"\\]|\\.)*")\)$`)

	onclicks := func(body string) []string {
		var out []string
		z := html.NewTokenizer(strings.NewReader(body))
		for tt := z.Next(); tt != html.ErrorToken; tt = z.Next() {
			if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
				continue
			}
			for _, a := range z.Token().Attr {
				if a.Key == "onclick" && strings.Contains(a.Val, "writeText") && strings.Contains(a.Val, "clipboard") {
					out = append(out, a.Val)
				}
			}
		}
		return out
	}

	for i, guid := range hostile {
		group := tc.CreateDummyGroup("guid-group")
		note := tc.CreateDummyNote("guid-note")
		res := tc.CreateDummyResource(t, "guid-resource")
		for _, tbl := range []struct {
			table string
			id    uint
		}{{"groups", group.ID}, {"notes", note.ID}, {"resources", res.ID}} {
			if err := tc.DB.Table(tbl.table).Where("id = ?", tbl.id).Update("guid", guid).Error; err != nil {
				t.Fatalf("set %s guid: %v", tbl.table, err)
			}
		}
		pages := map[string]string{
			"group":    fmt.Sprintf("/group?id=%d", group.ID),
			"note":     fmt.Sprintf("/note?id=%d", note.ID),
			"resource": fmt.Sprintf("/resource?id=%d", res.ID),
		}
		for name, path := range pages {
			t.Run(fmt.Sprintf("%s/%d", name, i), func(t *testing.T) {
				code, body := tc.getHTML(t, path)
				if code != http.StatusOK {
					t.Fatalf("status %d", code)
				}
				handlers := onclicks(body)
				if len(handlers) != 1 {
					t.Fatalf("want exactly one GUID copy handler, got %q", handlers)
				}
				m := copyHandler.FindStringSubmatch(handlers[0])
				if m == nil {
					t.Fatalf("the GUID is not a single string literal argument: %s", handlers[0])
				}
				var got string
				if err := json.Unmarshal([]byte(m[1]), &got); err != nil || got != guid {
					t.Errorf("literal decodes to %q (err %v), want the GUID %q", got, err, guid)
				}
			})
		}
	}
}
