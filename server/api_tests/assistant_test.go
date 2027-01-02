package api_tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"mahresources/application_context"
	"mahresources/models"
	"mahresources/models/query_models"
	"mahresources/shortcodes"
)

// assistantRoutes is the application with an assistant whose model does what a test says.
type assistantRoutes struct {
	*testing.T
	tc *TestContext

	mu   sync.Mutex
	sent []string
	// steps answers what the model does when it is asked for the nth time.
	steps func(n int) assistantStep
}

type assistantStep struct {
	text  string
	calls []map[string]any // {name: arguments}, one each
}

func newAssistantRoutes(t *testing.T, tc *TestContext) *assistantRoutes {
	t.Helper()
	if db, err := tc.DB.DB(); err == nil && tc.DB.Dialector.Name() == "sqlite" {
		db.SetMaxOpenConns(1)
	}
	if _, err := tc.AppCtx.EnsureAdminUser("admin", "adminpw1"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tc.AppCtx.Assistants().Close)
	a := &assistantRoutes{T: t, tc: tc}
	tc.AppCtx.InstallAIGeneration(application_context.TemplateGenerationConfig{}, &http.Client{Transport: a})
	a.set(map[string]string{"ai_custom_base_url": "http://nas.example.org:8080/v1", "ai_assistant_custom_model": "home", "ai_assistant_custom_input": "images_pdf", "ai_assistant_provider": "custom"})
	return a
}

func (a *assistantRoutes) set(values map[string]string) {
	a.Helper()
	if err := a.tc.AppCtx.Settings().Apply(values, nil, "test", ""); err != nil {
		a.Fatal(err)
	}
}

func (a *assistantRoutes) RoundTrip(r *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(r.Body)
	a.mu.Lock()
	a.sent = append(a.sent, string(body))
	n, steps := len(a.sent), a.steps
	a.mu.Unlock()
	step := assistantStep{text: "An **answer**."}
	if steps != nil {
		step = steps(n)
	}
	message, finish := map[string]any{"role": "assistant", "content": step.text}, "stop"
	if len(step.calls) > 0 {
		var calls []any
		for i, call := range step.calls {
			for name, arguments := range call {
				encoded, _ := json.Marshal(arguments)
				calls = append(calls, map[string]any{"id": fmt.Sprintf("c%d_%d", n, i), "type": "function", "function": map[string]any{"name": name, "arguments": string(encoded)}})
			}
		}
		message["tool_calls"], finish = calls, "tool_calls"
	}
	encoded, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": message, "finish_reason": finish}}})
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Request: r, Body: io.NopCloser(bytes.NewReader(encoded))}, nil
}

// assistantPage is a browser. cookie is nil where there are no accounts.
type assistantPage struct {
	*assistantRoutes
	cookie *http.Cookie
	csrf   string
}

func (a *assistantRoutes) signIn(name string, role models.Role, scope *uint) *assistantPage {
	a.Helper()
	password := "adminpw1"
	if name != "admin" {
		password = "password1"
		if _, err := a.tc.AppCtx.CreateUser(&application_context.UserInput{Username: name, Password: password, Role: role, ScopeGroupId: scope}); err != nil {
			a.Fatal(err)
		}
	}
	login := doReq(a.tc, http.MethodPost, "/v1/auth/login", map[string]string{"Content-Type": "application/json"}, nil, strings.NewReader(`{"username":"`+name+`","password":"`+password+`"}`))
	if login.Code != http.StatusOK {
		a.Fatalf("login of %s: %d", name, login.Code)
	}
	cookie := sessionCookie(a.T, login)
	return &assistantPage{a, cookie, csrfFor(a.T, a.tc, cookie)}
}

func (p *assistantPage) do(method, path, contentType string, body io.Reader) *httptest.ResponseRecorder {
	headers := map[string]string{"Accept": "application/json", "Content-Type": contentType, "Sec-Fetch-Site": "same-origin"}
	var cookies []*http.Cookie
	if p.cookie != nil {
		cookies, headers["X-CSRF-Token"] = []*http.Cookie{p.cookie}, p.csrf
	}
	return doReq(p.tc, method, "/v1/assistant"+path, headers, cookies, body)
}

// ask makes a request that must succeed and reads its answer into out.
func (p *assistantPage) ask(method, path string, in, out any) {
	p.Helper()
	rr := p.try(method, path, in)
	if rr.Code != http.StatusOK {
		p.Fatalf("%s %s: %d %s", method, path, rr.Code, rr.Body)
	}
	if out != nil {
		if err := json.Unmarshal(rr.Body.Bytes(), out); err != nil {
			p.Fatal(err)
		}
	}
}

func (p *assistantPage) try(method, path string, in any) *httptest.ResponseRecorder {
	p.Helper()
	encoded, err := json.Marshal(in)
	if err != nil {
		p.Fatal(err)
	}
	return p.do(method, path, "application/json", bytes.NewReader(encoded))
}

func (p *assistantPage) refused(rr *httptest.ResponseRecorder, status int, code string) {
	p.Helper()
	if rr.Code != status || !strings.Contains(rr.Body.String(), `"code":"`+code+`"`) {
		p.Errorf("answered %d %s, want %d %s", rr.Code, rr.Body, status, code)
	}
}

type access = application_context.AssistantAccessItem

// send sends a message and waits for the end of the answer.
func (p *assistantPage) send(chat uint, text string, items ...access) uint {
	p.Helper()
	var status struct {
		Destinations []application_context.AssistantDestination
	}
	p.ask(http.MethodGet, "", nil, &status)
	var sent struct{ ChatID uint }
	p.ask(http.MethodPost, "/messages", map[string]any{"chatId": chat, "text": text, "access": items, "target": status.Destinations[0].AssistantTarget}, &sent)
	p.settle(sent.ChatID)
	return sent.ChatID
}

func (p *assistantPage) settle(chat uint) {
	p.Helper()
	for deadline, after := time.Now().Add(time.Minute), uint64(0); time.Now().Before(deadline); {
		var news struct {
			Revision uint64
			Running  bool
		}
		p.ask(http.MethodGet, fmt.Sprintf("/chats/%d/updates?after=%d", chat, after), nil, &news)
		if !news.Running {
			return
		}
		after = news.Revision
	}
	p.Fatal("the answer does not end")
}

func (p *assistantPage) chat(id uint) application_context.AssistantView {
	p.Helper()
	var view application_context.AssistantView
	p.ask(http.MethodGet, fmt.Sprintf("/chats/%d", id), nil, &view)
	return view
}

// asked is what the model got since the nth request.
func (a *assistantRoutes) asked(since int) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return strings.Join(a.sent[since:], "\n")
}

func (a *assistantRoutes) count() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.sent)
}

func setupAssistantAuth(t *testing.T) *TestContext {
	return setupTestEnvWithConfig(t, func(c *application_context.MahresourcesConfig) { c.AuthEnabled, c.SessionTTL = true, time.Hour })
}

func TestAssistantIsForPeopleWhoMayWrite(t *testing.T) {
	a := newAssistantRoutes(t, setupAssistantAuth(t))
	ann := a.signIn("ann", models.RoleUser, nil)
	chat := ann.send(0, "Hello")

	group, err := a.tc.AppCtx.CreateGroup(&query_models.GroupCreator{Name: "Guests"})
	if err != nil {
		t.Fatal(err)
	}
	guest := a.signIn("guest", models.RoleGuest, &group.ID)
	eve := a.signIn("eve", models.RoleAdmin, nil)
	_, token := userWithBearer(t, a.tc, "robot", models.RoleAdmin)
	var file application_context.AssistantFileView
	if err := json.Unmarshal(ann.upload("a.txt", []byte("text")).Body.Bytes(), &file); err != nil || file.Kind != "text" {
		t.Fatal(file, err)
	}
	own := fmt.Sprintf("/chats/%d", chat)
	for _, route := range []struct {
		method, path string
		in           any
		private      bool // somebody else gets nothing of it
	}{
		{http.MethodGet, "", nil, false}, {http.MethodGet, "/viewing?kind=group&id=1", nil, false}, {http.MethodGet, "/chats", nil, false},
		{http.MethodPost, "/access/preview", map[string]any{"chatId": chat, "items": []access{}}, true},
		{http.MethodPost, "/messages", map[string]any{"chatId": chat, "text": "x", "target": map[string]any{"provider": "custom", "model": "home", "host": "nas.example.org:8080"}}, true},
		{http.MethodPost, "/files", nil, false},
		{http.MethodGet, fmt.Sprintf("/files/%d", file.ID), nil, true}, {http.MethodDelete, fmt.Sprintf("/files/%d", file.ID), nil, true},
		{http.MethodGet, own, nil, true}, {http.MethodGet, own + "/updates", nil, true}, {http.MethodPost, own + "/stop", nil, true}, {http.MethodPost, own + "/continue", nil, true},
		{http.MethodPost, own + "/save", map[string]any{"messageId": 2}, true}, {http.MethodPost, own + "/requests/1", map[string]any{"action": "deny"}, true},
		{http.MethodDelete, own + "/access/1", nil, true}, {http.MethodDelete, own + "/domains/example.com", nil, true}, {http.MethodDelete, own, nil, true},
	} {
		if rr := guest.try(route.method, route.path, route.in); rr.Code != http.StatusForbidden {
			t.Errorf("a guest's %s %s: %d %s", route.method, route.path, rr.Code, rr.Body)
		}
		rr := doReq(a.tc, route.method, "/v1/assistant"+route.path, map[string]string{"Accept": "application/json", "Authorization": token}, nil, strings.NewReader("{}"))
		if rr.Code != http.StatusForbidden {
			t.Errorf("a token's %s %s: %d %s", route.method, route.path, rr.Code, rr.Body)
		}
		if rr := doReq(a.tc, route.method, "/v1/assistant"+route.path, map[string]string{"Accept": "application/json"}, nil, strings.NewReader("{}")); rr.Code != http.StatusUnauthorized && rr.Code != http.StatusForbidden {
			t.Errorf("nobody's %s %s: %d", route.method, route.path, rr.Code)
		}
		if route.private {
			if rr := eve.try(route.method, route.path, route.in); rr.Code != http.StatusNotFound {
				t.Errorf("another person's %s %s: %d %s", route.method, route.path, rr.Code, rr.Body)
			}
		}
	}
	// Another site's page cannot ask either.
	if rr := doReq(a.tc, http.MethodGet, "/v1/assistant", map[string]string{"Accept": "application/json", "Sec-Fetch-Site": "cross-site"}, []*http.Cookie{ann.cookie}, nil); rr.Code != http.StatusForbidden {
		t.Errorf("another site: %d", rr.Code)
	}

	view := ann.chat(chat)
	if view.Title != "Hello" || len(view.Entries) != 2 || view.Entries[1].Parts[0].HTML != "<p>An <strong>answer</strong>.</p>\n" || view.Revision == 0 {
		t.Errorf("the chat after all that: %+v", view)
	}
	var chats []struct{ ID uint }
	if ann.ask(http.MethodGet, "/chats", nil, &chats); len(chats) != 1 {
		t.Errorf("chats: %+v", chats)
	}
	ann.ask(http.MethodDelete, own, nil, nil)
	ann.refused(ann.try(http.MethodGet, own, nil), http.StatusNotFound, "gone")
}

func (p *assistantPage) upload(name string, data []byte) *httptest.ResponseRecorder {
	p.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", name)
	if err != nil {
		p.Fatal(err)
	}
	_, _ = part.Write(data)
	_ = form.Close()
	return p.do(http.MethodPost, "/files", form.FormDataContentType(), &body)
}

func TestAssistantFiles(t *testing.T) {
	a := newAssistantRoutes(t, SetupTestEnv(t))
	page := &assistantPage{assistantRoutes: a}
	var file application_context.AssistantFileView
	if err := json.Unmarshal(page.upload("p.html", []byte("<script>alert(1)</script>")).Body.Bytes(), &file); err != nil || file.ID == 0 {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/files/%d", file.ID)
	rr := page.try(http.MethodGet, path, nil)
	if h := rr.Header(); rr.Code != 200 || !strings.HasPrefix(h.Get("Content-Type"), "text/plain") || !strings.HasPrefix(h.Get("Content-Disposition"), "attachment") || h.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("a page somebody attached: %d %v", rr.Code, h)
	}
	page.refused(page.upload("x.bin", []byte{0, 1, 2}), http.StatusUnprocessableEntity, "refused")
	page.refused(page.upload("big.txt", bytes.Repeat([]byte("x"), 25<<20)), http.StatusRequestEntityTooLarge, "too_large")
	page.ask(http.MethodDelete, path, nil, nil)
	page.refused(page.try(http.MethodGet, path, nil), http.StatusNotFound, "gone")
}

// A card from the model's call to the saved item, and what the page is told on the way.
func TestAssistantCardsOverHTTP(t *testing.T) {
	a := newAssistantRoutes(t, setupAssistantAuth(t))
	ann := a.signIn("ann", models.RoleUser, nil)
	group, err := a.tc.AppCtx.CreateGroup(&query_models.GroupCreator{Name: "Kitchen"})
	if err != nil {
		t.Fatal(err)
	}
	a.steps = func(n int) assistantStep {
		if n == 1 {
			return assistantStep{calls: []map[string]any{{"propose_create": map[string]any{"type": "note", "name": "Lasagne", "description": "# Hi\n![x](https://evil.example/p)", "owner_id": group.ID}}}}
		}
		return assistantStep{text: "Saved."}
	}
	var seen struct {
		Name     string
		Readable bool
	}
	ann.ask(http.MethodGet, fmt.Sprintf("/viewing?kind=group&id=%d", group.ID), nil, &seen)
	if seen.Name != "Kitchen" || seen.Readable {
		t.Errorf("viewing: %+v", seen)
	}
	var preview struct {
		Items []application_context.AssistantAccessPreview
		Added application_context.AssistantReachCounts
	}
	item := access{Kind: "group", ID: group.ID}
	ann.ask(http.MethodPost, "/access/preview", map[string]any{"items": []access{item}}, &preview)
	if preview.Items[0].Name != "Kitchen" || preview.Added.Groups != 1 {
		t.Errorf("preview: %+v", preview)
	}
	ann.refused(ann.try(http.MethodPost, "/access/preview", map[string]any{"items": []access{{Kind: "user", ID: 1}}}), http.StatusBadRequest, "bad_request")
	ann.refused(ann.try(http.MethodPost, "/access/preview", map[string]any{"items": []access{{Kind: "note", ID: 999}}}), http.StatusNotFound, "gone")

	chat := ann.send(0, "Save this", item)
	ann.ask(http.MethodGet, fmt.Sprintf("/viewing?chat=%d&kind=group&id=%d", chat, group.ID), nil, &seen)
	if !seen.Readable {
		t.Error("what was added is suggested again")
	}
	card := ann.chat(chat).Entries[1].Parts[0].Card
	if card == nil || card.Owner.Name != "Kitchen" || !strings.Contains(card.Fields[0].HTML, "<h5>Hi</h5>") || strings.Contains(card.Fields[0].HTML, "<img") || !strings.Contains(strings.Join(card.Warnings, ""), "evil.example") {
		t.Fatalf("the card: %+v", card)
	}
	decide := fmt.Sprintf("/chats/%d/requests/%d", chat, card.ID)
	ann.ask(http.MethodPost, decide, map[string]any{"action": "allow", "goOn": true}, nil)
	ann.settle(chat)
	ann.refused(ann.try(http.MethodPost, decide, map[string]any{"action": "deny"}), http.StatusConflict, "decided")
	view := ann.chat(chat)
	if parts := view.Entries[1].Parts; len(parts) != 2 || parts[0].Card.Item.Name != "Lasagne" || parts[1].HTML != "<p>Saved.</p>\n" {
		t.Errorf("after Allow: %+v", parts)
	}
	ann.ask(http.MethodDelete, fmt.Sprintf("/chats/%d/access/%d", chat, view.Access[0].AccessID), nil, nil)
	if got := ann.chat(chat); len(got.Access) != 0 || got.Revision == view.Revision {
		t.Errorf("after the group was taken out: %+v, revision %d before %d", got.Access, got.Revision, view.Revision)
	}

	// Switched off, it says so, and the chats stay readable.
	a.set(map[string]string{"ai_assistant_provider": "off"})
	ann.refused(ann.try(http.MethodPost, "/messages", map[string]any{"chatId": chat, "text": "x"}), http.StatusConflict, "not_available")
	if got := ann.chat(chat); len(got.Entries) != 2 {
		t.Errorf("entries after it was switched off: %d", len(got.Entries))
	}
}

// assistantLibrary has a group with a tree, and things around it. Every name, and every
// text with it, says zq-<key>.
type assistantLibrary struct {
	ids  map[string]access
	keys []string
	// types are ids of a category, a resource category and a note type.
	types map[string]uint
}

func newAssistantLibrary(t *testing.T, tc *TestContext) *assistantLibrary {
	t.Helper()
	l := &assistantLibrary{ids: map[string]access{}}
	name := func(key string) string { return "zq-" + key + "-qz" }
	add := func(key, kind string, id uint) uint {
		l.ids[key] = access{Kind: kind, ID: id}
		l.keys = append(l.keys, key)
		return id
	}
	must := func(err error) {
		if err != nil {
			t.Helper()
			t.Fatal(err)
		}
	}
	meta := func(key string) string { return `{"note":"` + name(key) + `"}` }
	group := func(key string, owner uint) uint {
		g, err := tc.AppCtx.CreateGroup(&query_models.GroupCreator{Name: name(key), Description: "About " + name(key), OwnerId: owner, Meta: meta(key)})
		must(err)
		return add(key, "group", g.ID)
	}
	note := func(key string, owner uint, links query_models.NoteCreator) uint {
		links.Name, links.Description, links.OwnerId, links.Meta, links.NoteTypeId = name(key), "About "+name(key), owner, meta(key), l.types["note_type"]
		n, err := tc.AppCtx.CreateOrUpdateNote(&query_models.NoteEditor{NoteCreator: links})
		must(err)
		return add(key, "note", n.ID)
	}
	file := func(key string, owner uint, links query_models.ResourceQueryBase) uint {
		links.Name, links.Description, links.OwnerId, links.Meta = name(key), "About "+name(key), owner, meta(key)
		r, err := tc.AppCtx.AddResource(memoryFile{bytes.NewReader([]byte("Text of " + name(key)))}, name(key)+".txt", &query_models.ResourceCreator{ResourceQueryBase: links})
		must(err)
		return add(key, "resource", r.ID)
	}
	noteType, err := tc.AppCtx.CreateOrUpdateNoteType(&query_models.NoteTypeEditor{Name: "Recipe"})
	must(err)
	l.types = map[string]uint{"category": 1, "resource_category": 1, "note_type": noteType.ID}
	tag, err := tc.AppCtx.CreateTag(&query_models.TagCreator{Name: "zqtag-nature"})
	must(err)
	l.ids["nature"] = access{Kind: "tag", ID: tag.ID}
	_, err = tc.AppCtx.CreateTag(&query_models.TagCreator{Name: "zqtag-secret"})
	must(err)

	outside := group("outside", 0)
	linked := group("linkedGroup", outside)
	note("ofLinked", linked, query_models.NoteCreator{})
	root := group("root", outside)
	child := group("child", root)
	note("rootNote", root, query_models.NoteCreator{})
	note("linkedNote", outside, query_models.NoteCreator{Groups: []uint{child}})
	linkedFile := file("linkedFile", outside, query_models.ResourceQueryBase{})
	childNote := note("childNote", child, query_models.NoteCreator{Resources: []uint{linkedFile}})
	file("childFile", child, query_models.ResourceQueryBase{})
	note("secondStep", outside, query_models.NoteCreator{Resources: []uint{linkedFile}})
	note("outsideNote", outside, query_models.NoteCreator{})
	file("outsideFile", outside, query_models.ResourceQueryBase{})
	_, err = tc.AppCtx.CreateBlock(&query_models.NoteBlockEditor{NoteID: childNote, Type: "references", Position: "z", Content: json.RawMessage(fmt.Sprintf(`{"groupIds":[%d]}`, outside))})
	must(err)
	must(tc.DB.Exec("INSERT INTO group_related_groups (group_id, related_group_id) VALUES (?, ?)", child, linked).Error)
	tagged := group("taggedGroup", outside)
	note("ofTagged", tagged, query_models.NoteCreator{})
	must(tc.DB.Exec("INSERT INTO group_tags (group_id, tag_id) VALUES (?, ?)", tagged, tag.ID).Error)
	note("taggedNote", outside, query_models.NoteCreator{Tags: []uint{tag.ID}})
	return l
}

type memoryFile struct{ *bytes.Reader }

func (memoryFile) Close() error { return nil }

var zq = regexp.MustCompile(`zq-(\w+)-qz`)

// probes is every way the model has to read, tried on everything there is.
func (l *assistantLibrary) probes() [][]map[string]any {
	var calls []map[string]any
	add := func(name string, arguments map[string]any) { calls = append(calls, map[string]any{name: arguments}) }
	for _, kind := range []string{"group", "note", "resource"} {
		add("list_entities", map[string]any{"type": kind})
		add("list_entities", map[string]any{"type": kind, "text": "zq"})
		add("list_entities", map[string]any{"type": kind, "text": "About"})
		add("list_entities", map[string]any{"type": kind, "tag": "zqtag-nature"})
	}
	var all []map[string]any
	for _, key := range l.keys {
		item := l.ids[key]
		add("get_entity", map[string]any{"type": item.Kind, "id": item.ID})
		for _, direction := range []string{"up", "down", "across"} {
			add("list_related", map[string]any{"type": item.Kind, "id": item.ID, "direction": direction})
		}
		add("show_entities", map[string]any{"items": []any{map[string]any{"type": item.Kind, "id": item.ID}}})
		add("propose_edit", map[string]any{"type": item.Kind, "id": item.ID, "links": []any{map[string]any{"type": "group", "id": l.ids["outside"].ID}}})
		if item.Kind == "resource" {
			add("view_resource", map[string]any{"id": item.ID})
		}
		if item.Kind == "group" {
			add("list_entities", map[string]any{"type": "note", "owner_id": item.ID})
			for _, query := range []string{"type = note", "type = group", "type = resource", `text ~ "zq"`, "type = note GROUP BY name COUNT()", "type = group AND parent.name ~ \"zq*\"", fmt.Sprintf("type = note AND owner = %d", l.ids["outside"].ID)} {
				add("query", map[string]any{"group_id": item.ID, "query": query})
			}
		}
		all = append(all, map[string]any{"type": item.Kind, "id": item.ID})
	}
	add("show_entities", map[string]any{"items": all})
	add("list_tags", map[string]any{})
	for _, kind := range []string{"category", "resource_category", "note_type"} {
		add("list_types", map[string]any{"kind": kind})
		for part := 1; part <= 4; part++ {
			add("template_guide", map[string]any{"kind": kind, "part": part})
		}
		// Every shortcode, in the forms its documentation shows and aimed at what is outside.
		templates := []string{
			fmt.Sprintf(`[mrql query="id = %d" scope="global"]`, l.ids["outside"].ID), `[mrql query="type = note" scope="global"]`, `[property path="Owner.Name"] [property path="Owner.Description"] [property path="Meta"]`,
			`[relations]`, `[relations direction="both" depth="3"]`, `[excerpt]`, `[each path="RelatedNotes"][property path="Name"][/each]`, `[each path="RelatedGroups" as="g"][item path="Name"][/each]`, `[each path="Resources"][thumbnail][property path="Name"][/each]`,
			fmt.Sprintf(`[using type="group" id="%d"][property path="Name"][excerpt][/using]`, l.ids["outside"].ID), fmt.Sprintf(`[link type="note" id="%d"]`, l.ids["outsideNote"].ID),
			fmt.Sprintf(`[thumbnail id="%d"] [gallery ids="%d"]`, l.ids["outsideFile"].ID, l.ids["outsideFile"].ID), `[similar] [adjacent] [inspect] [comment]`,
		}
		for _, doc := range shortcodes.BuiltinDocs() {
			templates = append(templates, doc.Syntax)
			for _, example := range doc.Examples {
				templates = append(templates, example.Code)
			}
		}
		for i, template := range templates {
			field := []string{"CustomHeader", "CustomListHeader"}[i%2]
			for key, item := range l.ids {
				if map[string]string{"group": "category", "resource": "resource_category", "note": "note_type"}[item.Kind] == kind && (i < 13 || key == "childNote" || key == "root" || key == "childFile") {
					add("preview_template", map[string]any{"kind": kind, "id": l.types[kind], "field": field, "content": template, "item_id": item.ID})
				}
			}
		}
	}
	var steps [][]map[string]any
	for chunk := range slices.Chunk(calls, 120) {
		steps = append(steps, chunk)
	}
	return steps
}

// Nothing of the library reaches a provider but what was added, whichever tool is asked
// for it and whoever asks.
func testAssistantTellsOnlyWhatWasAdded(t *testing.T, tc *TestContext) {
	a := newAssistantRoutes(t, tc)
	l := newAssistantLibrary(t, tc)
	child := l.ids["child"].ID
	people := map[string]*assistantPage{
		"admin": a.signIn("admin", models.RoleAdmin, nil), "editor": a.signIn("ed", models.RoleEditor, nil),
		"user": a.signIn("ann", models.RoleUser, nil), "user of a group": a.signIn("sue", models.RoleUser, &child),
	}
	tree := []string{"child", "childFile", "childNote", "root", "rootNote"}
	related := func(item access) access { item.Related = true; return item }
	for _, test := range []struct {
		name     string
		items    []access
		want     []string
		ofAGroup []string // what the user of the group child gets of it
	}{
		{"nothing", nil, nil, nil},
		{"a group", []access{l.ids["root"]}, tree, nil},
		{"a group and its links", []access{related(l.ids["root"])}, append([]string{"linkedFile", "linkedGroup", "linkedNote"}, tree...), nil},
		{"a note", []access{l.ids["childNote"]}, []string{"childNote"}, []string{"childNote"}},
		{"a note and its links", []access{related(l.ids["childNote"])}, []string{"childNote", "linkedFile"}, []string{"childNote"}},
		{"a resource", []access{l.ids["linkedFile"]}, []string{"linkedFile"}, nil},
		{"a tag", []access{l.ids["nature"]}, []string{"taggedGroup", "taggedNote"}, nil},
	} {
		for who, page := range people {
			if who == "user of a group" && test.ofAGroup == nil && test.items != nil {
				continue // they cannot add it
			}
			t.Run(test.name+" for the "+who, func(t *testing.T) {
				page := &assistantPage{&assistantRoutes{T: t, tc: a.tc}, page.cookie, page.csrf}
				before := a.count()
				steps := l.probes()
				a.steps = func(n int) assistantStep {
					if n -= before + 1; n < len(steps) {
						return assistantStep{calls: steps[n]}
					}
					return assistantStep{text: "Done."}
				}
				chat := page.send(0, "Go", test.items...)
				view := page.chat(chat)
				if view.State == "failed" {
					t.Fatalf("the turn failed: %s", view.Problem)
				}
				// What was sent, and what would be: a long chat leaves old results out.
				var stored []string
				if err := a.tc.DB.Model(&models.AssistantMessage{}).Where("chat_id = ? AND role = ?", chat, models.AssistantRoleTool).Pluck("content", &stored).Error; err != nil {
					t.Fatal(err)
				}
				var files []models.AssistantFile
				if err := a.tc.DB.Where("chat_id = ?", chat).Find(&files).Error; err != nil {
					t.Fatal(err)
				}
				for _, file := range files {
					data, err := a.tc.AppCtx.ReadAssistantFile(file.Prepared)
					if err != nil {
						t.Fatal(err)
					}
					stored = append(stored, file.Name+string(data))
				}
				if len(stored) < len(steps) {
					t.Fatalf("%d steps are stored of %d", len(stored), len(steps))
				}
				sent := a.asked(before) + strings.Join(stored, "\n")
				found := map[string]bool{}
				for _, m := range zq.FindAllStringSubmatch(sent, -1) {
					found[m[1]] = true
				}
				want := test.want
				if who == "user of a group" {
					want = test.ofAGroup
				}
				if answered := strings.Count(sent, "BEGIN tool preview"); strings.HasPrefix(test.name, "a group") && answered < map[string]int{"admin": 200, "editor": 60}[who] {
					t.Errorf("only %d previews came out", answered)
				}
				for _, key := range l.keys {
					if found[key] != slices.Contains(want, key) {
						at := strings.Index(sent, "zq-"+key+"-qz")
						t.Errorf("%s: told %v; %.300s", key, found[key], sent[max(at-150, 0):])
					}
				}
				if strings.Contains(sent, "zqtag-secret") {
					t.Error("the name of a tag that is on nothing came along")
				}
			})
		}
	}
}

func TestAssistantTellsOnlyWhatWasAdded(t *testing.T) {
	testAssistantTellsOnlyWhatWasAdded(t, setupAssistantAuth(t))
}
