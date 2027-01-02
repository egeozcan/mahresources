package application_context

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"mahresources/models"
	"mahresources/plugin_system"
)

const recipePage = `<!doctype html><html><head><title>Grandma's
 Lasagne</title><style>p{color:red}</style><script>var x = "<p>script</p>"</script></head><body>
<nav><a href="/">Home</a></nav><h1>Lasagne</h1><p>Serves <b>four</b>&nbsp;people.</p>
<ul><li><p>Pasta</p><li><a href="/tomatoes?a=1&amp;b=2">Tomatoes</a></ul>
<img src="/p.jpg" alt="The  dish"><img src="/pixel.gif"><a href="javascript:alert(1)">no link</a>
<table><tr><th>Step</th><th>Minutes</th></tr><tr><td>Cook</td><td>20</td></tr></table></body></html>`

func TestAssistantPageText(t *testing.T) {
	from, _ := url.Parse("https://example.com/r/1")
	title, text := assistantPageText(from, recipePage, 10_000)
	want := `Home <https://example.com/>
# Lasagne
Serves four people.
- Pasta
- Tomatoes <https://example.com/tomatoes?a=1&b=2>
[picture: The dish <https://example.com/p.jpg>] no link
Step | Minutes |
Cook | 20 |`
	if title != "Grandma's Lasagne" || text != want {
		t.Errorf("title %q, text:\n%s", title, text)
	}
	if _, text := assistantPageText(from, strings.Repeat("<div>", 300_000)+strings.Repeat("word ", 5000), 1000); len(text) > 1000 || !strings.HasSuffix(text, "left out.)") {
		t.Errorf("a long page gives %d bytes: %.300s", len(text), text)
	}
}

func TestAssistantAddresses(t *testing.T) {
	for raw, want := range map[string]string{
		"https://Example.com/a?b=c#d":     "https://example.com/a?b=c in example.com",
		" http://a.b.example.co.uk:8080/": "http://a.b.example.co.uk:8080/ in example.co.uk",
		"https://me.github.io/":           "https://me.github.io/ in me.github.io",
		"https://ex\u0430mple.com/":       "https://xn--exmple-4nf.com/ in xn--exmple-4nf.com", // a Cyrillic letter
		"http://192.0.2.7/x":              "http://192.0.2.7/x in 192.0.2.7",
		"http://[2001:db8::1]:81/x":       "http://[2001:db8::1]:81/x in 2001:db8::1",
		"https://example.com./":           "https://example.com/ in example.com",
		"file:///etc/passwd":              "",
		"javascript:alert(1)":             "",
		"https://user:pass@example.com/":  "",
		"https://good.com@evil.com/":      "",
		"example.com":                     "",
		"https:///x":                      "",
		"https://example.com/" + strings.Repeat("x", assistantMaxLink): "",
	} {
		address, domain, err := assistantAddressOf(raw)
		got := ""
		if err == nil {
			got = address + " in " + domain
		}
		if got != want {
			t.Errorf("%.60s: %q", raw, got)
		}
	}
}

// web is a small internet: one server under two names, which are two domains here.
func (e *assistantTest) web() (here, there string, asked *[]string) {
	e.Helper()
	asked = &[]string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*asked = append(*asked, r.Host+r.URL.String())
		_, port, _ := strings.Cut(r.Host, ":")
		switch r.URL.Path {
		case "/recipe":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(recipePage))
		case "/latin":
			w.Header().Set("Content-Type", "text/html; charset=iso-8859-1")
			_, _ = w.Write([]byte("<p>Cr\xeape</p>"))
		case "/picture":
			_, _ = w.Write(testPicture(e.T))
		case "/near":
			http.Redirect(w, r, "/recipe", http.StatusFound)
		case "/far":
			http.Redirect(w, r, "http://localhost:"+port+"/recipe", http.StatusFound)
		case "/binary":
			_, _ = w.Write([]byte{0, 1, 2, 3, 4, 5})
		case "/empty":
			_, _ = w.Write([]byte("<html><script>1</script></html>"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	e.Cleanup(server.Close)
	policy, err := plugin_system.HostFetchPolicy([]string{"127.0.0.1", "::1"})
	if err != nil {
		e.Fatal(err)
	}
	e.ctx.hostFetchPolicy, e.person.hostFetchPolicy = policy, policy
	u, _ := url.Parse(server.URL)
	return server.URL, "http://localhost:" + u.Port(), asked
}

func TestAssistantLoadsALink(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	here, there, asked := e.web()
	id, card := e.propose(AssistantSend{}, "load_url", AssistantLink{URL: here + "/near", Reason: "The recipe"})
	if card.Domain != "127.0.0.1" || !strings.Contains(card.Payload, here+"/near") || len(*asked) != 0 {
		t.Fatalf("the card: %+v, asked already: %v", card, *asked)
	}
	if err := e.decide(id, card.ID, AssistantDecision{Action: AssistantAllow, GoOn: true}); err != nil {
		t.Fatal(err)
	}
	got := e.transcript(id)
	result := got.Messages[2].Content.Results[0]
	if len(result.Files) != 1 || len(got.Files) != 1 || got.Files[0].URL != here+"/near" || got.Files[0].Name != "Grandma's Lasagne" {
		t.Fatalf("result: %+v, files %+v", result, got.Files)
	}
	sent := e.model.requests()
	if last := sent[len(sent)-1].last("user"); !strings.Contains(last, "Serves four") || !strings.Contains(last, here+"/near") || !strings.Contains(last, "BEGIN") || strings.Contains(last, "the person attached") {
		t.Errorf("the assistant reads %s", last)
	}

	// Once is once: the next address of the same domain needs a card of its own.
	_, card = e.propose(AssistantSend{ChatID: id}, "load_url", AssistantLink{URL: here + "/picture"})
	if err := e.decide(id, card.ID, AssistantDecision{Action: AssistantAllow, Domain: true}); err != nil {
		t.Fatal(err)
	}
	// Now the whole domain is allowed: no card, and the page comes in the same turn.
	calls := func(text string, addresses ...string) []AssistantToolResult {
		t.Helper()
		before := len(e.model.requests())
		e.model.steps = func(n int, sent scriptedRequest) modelStep {
			if n != before+1 {
				return modelStep{text: "Good."}
			}
			var calls []ToolCall
			for i, address := range addresses {
				calls = append(calls, toolCall(fmt.Sprintf("%s%d", text, i), "load_url", AssistantLink{URL: address}))
			}
			return modelStep{calls: calls}
		}
		e.send(AssistantSend{ChatID: id, Text: text})
		got = e.transcript(id)
		for i := len(got.Messages) - 1; i >= 0; i-- {
			if got.Messages[i].Role == models.AssistantRoleTool {
				return got.Messages[i].Content.Results
			}
		}
		return nil
	}
	results := calls("all", here+"/latin", here+"/far", here+"/missing", here+"/binary", here+"/empty")
	for i, want := range []string{"", there + "/recipe", "status 404", "neither a picture", "no text"} {
		if i > 0 && (!results[i].IsError || !strings.Contains(results[i].Text, want)) {
			t.Errorf("answer %d: %+v", i, results[i])
		}
	}
	latin := got.Files[len(got.Files)-1]
	text, err := e.person.ReadAssistantFile(latin.Prepared)
	if len(got.Requests) != 2 || results[0].IsError || latin.URL != here+"/latin" || string(text) != "Crêpe" || err != nil {
		t.Errorf("requests %d, first answer %+v, file %+v: %s %v", len(got.Requests), results[0], latin, text, err)
	}
	for _, address := range *asked {
		if strings.HasPrefix(address, "localhost") {
			t.Errorf("it followed to another domain: %s", address)
		}
	}

	// Taken back, it asks again.
	if err := e.person.ForgetAssistantDomain(id, "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if _, card = e.propose(AssistantSend{ChatID: id}, "load_url", AssistantLink{URL: here + "/recipe"}); card.Kind != models.AssistantRequestURL {
		t.Errorf("no card: %+v", card)
	}
	if err := e.decide(id, card.ID, AssistantDecision{Action: AssistantDeny, Domain: true}); err != nil {
		t.Fatal(err)
	}
	n := len(*asked)
	results = calls("denied", here+"/recipe", "http://10.1.2.3/")
	if r := results[0]; !r.IsError || !strings.Contains(r.Text, "allows no links to 127.0.0.1") || len(*asked) != n {
		t.Errorf("after the domain was denied: %+v", r)
	}

	// The server's own network stays out of reach, whoever allows it, and why is not told.
	card = got.Requests[len(got.Requests)-1]
	if err := e.decide(id, card.ID, AssistantDecision{Action: AssistantAllow}); err != nil {
		t.Fatal(err)
	}
	if r := e.transcript(id).Requests[len(got.Requests)-1]; r.Status != models.AssistantRequestAllowed || !strings.Contains(r.Outcome, "may not load") || !strings.Contains(r.Result, "may not load") || strings.Contains(r.Outcome, "private") {
		t.Errorf("a private address: %+v", r)
	}
	if err := e.as(e.addUser("eve", models.RoleAdmin, nil)).ForgetAssistantDomain(id, "127.0.0.1"); err != ErrAssistantChatGone {
		t.Errorf("somebody else takes the rule back: %v", err)
	}
}

// Two cards of one domain: what the person decided last holds, whichever card came first.
func TestAssistantLastWordAboutADomain(t *testing.T) {
	for _, last := range []string{AssistantAllow, AssistantDeny} {
		e := newAssistantTest(t, newAuthTestContext)
		here, _, _ := e.web()
		id, cards := e.cards(nil, toolCall("a", "load_url", AssistantLink{URL: here + "/recipe"}), toolCall("b", "load_url", AssistantLink{URL: here + "/picture"}))
		first := map[string]string{AssistantAllow: AssistantDeny, AssistantDeny: AssistantAllow}[last]
		for i, action := range []string{first, last} {
			if err := e.decide(id, cards[1-i].ID, AssistantDecision{Action: action, Domain: true}); err != nil {
				t.Fatal(err)
			}
		}
		if allowed, decided := assistantDomainRules(e.transcript(id).Requests)["127.0.0.1"]; !decided || allowed != (last == AssistantAllow) {
			t.Errorf("after %s and then %s the domain is allowed: %v, decided: %v", first, last, allowed, decided)
		}
	}
}
