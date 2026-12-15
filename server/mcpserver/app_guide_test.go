package mcpserver

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"mahresources/application_context"
)

// grantKeyDocs describes exactly the keys the validator's table accepts, so the
// guide's schema section and the tool descriptions cannot fall behind it.
func TestGrantKeyDocsCoverTheKeyTable(t *testing.T) {
	for table, keys := range application_context.AppGrantKeyTable {
		docs := grantKeyDocs[table]
		for _, k := range keys {
			if strings.TrimSpace(docs[k]) == "" {
				t.Errorf("%s.%s is accepted by the validator but not documented", table, k)
			}
		}
		for k := range docs {
			found := false
			for _, x := range keys {
				found = found || x == k
			}
			if !found {
				t.Errorf("%s.%s is documented but the validator does not accept it", table, k)
			}
		}
	}
	for table := range grantKeyDocs {
		if _, ok := application_context.AppGrantKeyTable[table]; !ok {
			t.Errorf("table %q is documented but not in the key table", table)
		}
	}
	listed := map[string]bool{}
	for _, tt := range grantTableOrder {
		listed[tt.key] = true
	}
	for table := range application_context.AppGrantKeyTable {
		if !listed[table] {
			t.Errorf("table %q is missing from the guide's section order", table)
		}
	}
}

// The tools that take grants carry the grant schema in their description, so an
// agent that never calls app_guide still knows every key.
func TestToolDescriptionsNameEveryValidatorKey(t *testing.T) {
	desc := map[string]string{}
	for _, s := range appToolSpecs() {
		desc[s.name] = s.description
	}
	for _, tool := range []string{"create_app", "propose_app_grants"} {
		for table, keys := range application_context.AppGrantKeyTable {
			for _, k := range keys {
				if !regexp.MustCompile(`\b` + regexp.QuoteMeta(k) + `\b`).MatchString(desc[tool]) {
					t.Errorf("%s does not name %s.%s", tool, table, k)
				}
			}
		}
	}
}

func TestGuideDocumentsEveryKeyAndHasNoPlaceholders(t *testing.T) {
	guide := AppGuide()
	for _, ph := range []string{"GRANT_SCHEMA", "EXAMPLE_RSVP", "EXAMPLE_DASHBOARD"} {
		if strings.Contains(guide, ph) {
			t.Errorf("the guide still holds the placeholder %s", ph)
		}
	}
	for table, keys := range application_context.AppGrantKeyTable {
		for _, k := range keys {
			if !strings.Contains(guide, "- `"+k+"`:") {
				t.Errorf("the guide does not document %s.%s", table, k)
			}
		}
	}
}

// Every method the shim puts on mah is in the guide, so a new bridge method
// cannot ship undocumented.
func TestGuideDocumentsEveryShimMethod(t *testing.T) {
	src, err := os.ReadFile("../note_app_frame_shim.js")
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(string(src), "var api = {")
	if start < 0 {
		t.Fatal("the shim has no `var api = {` block")
	}
	block := string(src)[start:]
	end := strings.Index(block, "\n  };")
	if end < 0 {
		t.Fatal("cannot find the end of the api block")
	}
	methods := regexp.MustCompile(`(?m)^    (\w+): function`).FindAllStringSubmatch(block[:end], -1)
	if len(methods) < 8 {
		t.Fatalf("found only %d bridge methods in the shim", len(methods))
	}
	var missing []string
	guide := AppGuide()
	for _, m := range methods {
		if !strings.Contains(guide, "mah."+m[1]+"(") {
			missing = append(missing, m[1])
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("the guide does not document mah.%s", strings.Join(missing, ", mah."))
	}
	// remove maps to the delete operation, which the tools talk about.
	if !strings.Contains(guide, "mah.remove(") {
		t.Fatal("remove")
	}
}

func TestShareLinksFollowTheRuntimeSetting(t *testing.T) {
	cases := []struct {
		name  string
		facts ShareFacts
		host  string
		link  string
		guess string
		note  string
	}{
		{"public url set", ShareFacts{PublicURL: "https://share.example.com/", Port: "8282", Running: true}, "app.example:8181",
			"https://share.example.com/s/tok", "", ""},
		{"no url, share port", ShareFacts{Port: "8282", Running: true}, "myhost:8181",
			"/s/tok", "http://myhost:8282/s/tok", "port 8282"},
		{"no url, colon port", ShareFacts{Port: ":8282", Running: true}, "10.0.0.5",
			"/s/tok", "http://10.0.0.5:8282/s/tok", "ask the admin to set the share URL in Admin settings"},
		{"ipv6 host", ShareFacts{Port: "8282", Running: true}, "[::1]:8181",
			"/s/tok", "http://[::1]:8282/s/tok", "port 8282"},
		{"sharing off", ShareFacts{}, "myhost:8181", "/s/tok", "", "Sharing is off on this server: ask the admin to set -share-port"},
		{"configured but down", ShareFacts{Port: "8282"}, "myhost:8181", "/s/tok", "", "did not start"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cl := testCaller(c.host, c.facts)
			link, guess, note := cl.shareLinks("/s/tok")
			if link != c.link || guess != c.guess || !strings.Contains(note, c.note) {
				t.Fatalf("link %q guess %q note %q; want %q %q %q", link, guess, note, c.link, c.guess, c.note)
			}
		})
	}
}

func TestOrderedResultPutsTheNamedKeysFirst(t *testing.T) {
	res := orderedResult(map[string]any{"zeta": 1, "alpha": 2, "nextSteps": []string{"x"}, "takenOffline": []string{"a"}}, "takenOffline", "nextSteps")
	text := resultTextOf(res)
	if !strings.HasPrefix(text, `{"takenOffline":["a"],"nextSteps":["x"],"alpha":2`) {
		t.Fatalf("order: %s", text)
	}
}
