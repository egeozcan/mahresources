package api_tests

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/html"

	"mahresources/application_context"
	"mahresources/models"
)

// agentPluginLua asks with everything a task can send.
const agentPluginLua = `plugin = { name = "ag", version = "1.0", api_version = 1, capabilities = { "db:read", "actions" }, optional_capabilities = { "agent" } }
function init()
	if not mah.agent then return end
	mah.agent.task({ id = "ask", label = "Read it", purpose = "to see what it says", files = { accept = { "image", "pdf", "text" }, max = 5 },
		prepare = function(ctx)
			if ctx.previous then return { content = { "Once more: ", ctx.params.q } } end
			return { instructions = "Say what the material\nholds. " .. ctx.params.q,
				content = { "The person writes: " .. ctx.params.q, { text = "Name; Age\nAnn; 7", name = "list.csv" }, { attached = true } },
				reply = { type = "object", required = { "name" }, properties = { name = { type = "string", description = "Who & <what>" } } } }
		end })
	mah.agent.task({ id = "seen", label = "About it", files = { accept = { "text" } },
		prepare = function(ctx) return { instructions = "i", content = { ctx.entity.type .. " " .. ctx.entity.id .. " " .. tostring(ctx.params.tone), { attached = true } } } end })
	mah.action({ id = "about", label = "Ask about it", entity = "resource", agent = "seen", filters = { content_types = { "text/plain" } },
		params = { { name = "tone", type = "text", label = "Tone", required = true } } })
end`

type agentRoutes struct {
	*testing.T
	tc *TestContext

	mu     sync.Mutex
	sent   []agentSent
	answer func(n int) string
}

type agentSent struct {
	host string
	body []byte
}

// RoundTrip answers as the provider the request went to.
func (a *agentRoutes) RoundTrip(r *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(r.Body)
	a.mu.Lock()
	a.sent = append(a.sent, agentSent{r.URL.Host, body})
	n := len(a.sent)
	a.mu.Unlock()
	text := `{"name":"Ann"}`
	if a.answer != nil {
		text = a.answer(n)
	}
	encoded, _ := json.Marshal(text)
	reply := `{"choices":[{"message":{"content":` + string(encoded) + `},"finish_reason":"stop"}]}`
	switch r.URL.Host {
	case "api.openai.com":
		reply = `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":` + string(encoded) + `}]}]}`
	case "api.anthropic.com":
		reply = `{"stop_reason":"end_turn","content":[{"type":"text","text":` + string(encoded) + `}]}`
	}
	return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(reply))}, nil
}

func (a *agentRoutes) calls() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.sent)
}

func newAgentRoutes(t *testing.T, auth bool) *agentRoutes {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "ag"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "ag", "plugin.lua"), []byte(agentPluginLua), 0o644); err != nil {
		t.Fatal(err)
	}
	tc := setupTestEnvWithConfig(t, func(c *application_context.MahresourcesConfig) {
		c.PluginPath, c.AuthEnabled, c.SessionTTL = root, auth, time.Hour
	})
	if db, err := tc.DB.DB(); err == nil {
		db.SetMaxOpenConns(1)
	}
	if _, err := tc.AppCtx.EnsureAdminUser("admin", "adminpw1"); auth && err != nil {
		t.Fatal(err)
	}
	if _, err := tc.AppCtx.EnsurePluginStates(); err != nil {
		t.Fatal(err)
	}
	if err := tc.AppCtx.SetPluginEnabledWithOptions("ag", true, application_context.PluginEnableOptions{DecideOptional: true, Optional: []string{"agent"}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tc.AppCtx.PluginAgents().Close)
	a := &agentRoutes{T: t, tc: tc}
	tc.AppCtx.InstallAIGeneration(application_context.TemplateGenerationConfig{}, &http.Client{Transport: a})
	a.set(map[string]string{
		"ai_custom_base_url": "http://nas.example.org:8080/v1", "ai_openai_api_key": "ok", "ai_anthropic_api_key": "ak",
		"ai_plugin_custom_model": "home", "ai_plugin_custom_input": "images_pdf", "ai_plugin_openai_model": "gpt", "ai_plugin_anthropic_model": "claude",
		"ai_plugin_provider": "custom", "ai_plugin_also_offer": "openai,anthropic",
	})
	return a
}

func (a *agentRoutes) set(values map[string]string) {
	a.Helper()
	if err := a.tc.AppCtx.Settings().Apply(values, nil, "test", ""); err != nil {
		a.Fatal(err)
	}
}

// agentSession is a browser somebody signed in with, or one without sign-in.
type agentSession struct {
	*agentRoutes
	cookie *http.Cookie
	csrf   string
}

func (a *agentRoutes) signIn(name string) *agentSession {
	a.Helper()
	login := doReq(a.tc, http.MethodPost, "/v1/auth/login", map[string]string{"Content-Type": "application/json"}, nil,
		strings.NewReader(`{"username":"`+name+`","password":"`+map[bool]string{true: "adminpw1", false: "password1"}[name == "admin"]+`"}`))
	if login.Code != http.StatusOK {
		a.Fatalf("login of %s: %d", name, login.Code)
	}
	cookie := sessionCookie(a.T, login)
	return &agentSession{a, cookie, csrfFor(a.T, a.tc, cookie)}
}

func (a *agentRoutes) account(name string, role models.Role, scope *uint) *agentSession {
	a.Helper()
	if _, err := a.tc.AppCtx.CreateUser(&application_context.UserInput{Username: name, Password: "password1", Role: role, ScopeGroupId: scope}); err != nil {
		a.Fatal(err)
	}
	return a.signIn(name)
}

var (
	fromPage  = map[string]string{"Sec-Fetch-Site": "same-origin", "Sec-Fetch-Mode": "cors", "Sec-Fetch-Dest": "empty"}
	fromFrame = map[string]string{"Sec-Fetch-Site": "same-origin", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "iframe"}
)

func (s *agentSession) do(method, path string, headers map[string]string, contentType string, body io.Reader) *httptest.ResponseRecorder {
	h := map[string]string{"Accept": "application/json"}
	for k, v := range headers {
		h[k] = v
	}
	if contentType != "" {
		h["Content-Type"] = contentType
	}
	var cookies []*http.Cookie
	if s.cookie != nil {
		cookies = []*http.Cookie{s.cookie}
		if method == http.MethodPost {
			h["X-CSRF-Token"] = s.csrf
		}
	}
	return doReq(s.tc, method, "/v1/plugins/ag/agent/"+path, h, cookies, body)
}

func (s *agentSession) post(path, id, token string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(map[string]string{"id": id, "token": token})
	return s.do(http.MethodPost, path, fromPage, "application/json", bytes.NewReader(body))
}

type agentFile struct {
	name string
	data []byte
}

func agentForm(fields map[string]string, files ...agentFile) (string, io.Reader) {
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	for k, v := range fields {
		_ = w.WriteField(k, v)
	}
	for _, f := range files {
		part, _ := w.CreateFormFile("file", f.name)
		_, _ = part.Write(f.data)
	}
	_ = w.Close()
	return w.FormDataContentType(), &b
}

func (s *agentSession) tryPrepare(fields map[string]string, files ...agentFile) *httptest.ResponseRecorder {
	contentType, body := agentForm(fields, files...)
	return s.do(http.MethodPost, "prepare", fromPage, contentType, body)
}

func (s *agentSession) prepare(fields map[string]string, files ...agentFile) string {
	s.Helper()
	rr := s.tryPrepare(fields, files...)
	var out struct{ ID string }
	if rr.Code != http.StatusOK || json.Unmarshal(rr.Body.Bytes(), &out) != nil || out.ID == "" {
		s.Fatalf("prepare: %d %s", rr.Code, rr.Body)
	}
	return out.ID
}

func (s *agentSession) review(id string) string {
	s.Helper()
	rr := s.do(http.MethodGet, "review?id="+id, fromFrame, "", nil)
	if rr.Code != http.StatusOK {
		s.Fatalf("review: %d %s", rr.Code, rr.Body)
	}
	return rr.Body.String()
}

func agentTokenIn(frame, provider string) string {
	m := regexp.MustCompile(`value="` + provider + `" data-token="([0-9a-f]+)"`).FindStringSubmatch(frame)
	if m == nil {
		return ""
	}
	return m[1]
}

func (s *agentSession) state(id string) string {
	s.Helper()
	var out struct{ State string }
	rr := s.do(http.MethodGet, "state?id="+id, fromPage, "", nil)
	if rr.Code != http.StatusOK || json.Unmarshal(rr.Body.Bytes(), &out) != nil {
		s.Fatalf("state: %d %s", rr.Code, rr.Body)
	}
	return out.State
}

func (s *agentSession) wait(id string) string {
	s.Helper()
	for range 500 {
		if state := s.state(id); state != "sending" {
			return state
		}
		time.Sleep(5 * time.Millisecond)
	}
	s.Fatal("the call does not end")
	return ""
}

func question(text string) map[string]string {
	params, _ := json.Marshal(map[string]string{"q": text})
	return map[string]string{"task": "ask", "params": string(params)}
}

func agentCode(rr *httptest.ResponseRecorder) string {
	var out struct{ Code string }
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	return fmt.Sprintf("%d %s", rr.Code, out.Code)
}

func agentPicture() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 40, 30))
	for i := range 40 {
		img.Set(i, i%30, color.RGBA{R: 200, A: 255})
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

var agentPDF = []byte("%PDF-1.4\n1 0 obj<</Type/Page>>endobj\ntrailer<<>>\n%%EOF\n")

func TestPluginAgentRoutes_FromPrepareToFinish(t *testing.T) {
	for _, auth := range []bool{true, false} {
		t.Run(fmt.Sprintf("sign-in %v", auth), func(t *testing.T) {
			a := newAgentRoutes(t, auth)
			s := &agentSession{agentRoutes: a}
			if auth {
				s = a.signIn("admin")
			}
			var answers []*httptest.ResponseRecorder
			keep := func(rr *httptest.ResponseRecorder) *httptest.ResponseRecorder {
				answers = append(answers, rr)
				return rr
			}
			id := s.prepare(question("Who?"))
			keep(s.do(http.MethodGet, "state?id="+id, fromPage, "", nil))
			frame := s.review(id)
			token := agentTokenIn(frame, "openai")
			if a.calls() != 0 || token == "" {
				t.Fatalf("%d calls before Send, token %q", a.calls(), token)
			}
			if rr := keep(s.post("send", id, "0000")); strings.TrimSpace(rr.Body.String()) != `{"state":"ready"}` || a.calls() != 0 {
				t.Errorf("a made-up token: %s", rr.Body)
			}
			if rr := keep(s.post("send", id, token)); strings.TrimSpace(rr.Body.String()) != `{"state":"sending"}` {
				t.Fatalf("send: %d %s", rr.Code, rr.Body)
			}
			if state := s.wait(id); state != "answered" {
				t.Fatalf("state %s: %s", state, s.review(id))
			}
			if a.calls() != 1 || a.sent[0].host != "api.openai.com" {
				t.Errorf("%d calls, first to %s", a.calls(), a.sent[0].host)
			}
			rr := keep(s.post("finish", id, ""))
			var done struct {
				Result       struct{ Fields, Reply map[string]string }
				Conversation string
			}
			if json.Unmarshal(rr.Body.Bytes(), &done) != nil || done.Result.Reply["name"] != "Ann" || done.Conversation == "" {
				t.Errorf("finish: %d %s", rr.Code, rr.Body)
			}
			keep(s.post("stop", id, ""))
			keep(s.post("discard", id, ""))
			if state := s.state(id); state != "gone" {
				t.Errorf("after discard: %s", state)
			}
			if !strings.Contains(s.review(id), "This request is no longer kept") {
				t.Error("the frame of a discarded request says something else")
			}
			for _, rr := range answers {
				if strings.Contains(rr.Body.String(), token) || rr.Header().Get("Cache-Control") != "no-store" {
					t.Errorf("an answer holds a token, or may be kept: %s", rr.Body)
				}
			}
		})
	}
}

func TestPluginAgentRoutes_TheFrameGoesToAFrameOnly(t *testing.T) {
	a := newAgentRoutes(t, true)
	s := a.signIn("admin")
	id := s.prepare(question("Who?"))
	with := func(key, value string) map[string]string {
		h := map[string]string{"Sec-Fetch-Site": "same-origin", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "iframe"}
		h[key] = value
		return h
	}
	for name, headers := range map[string]map[string]string{
		"a script":     fromPage,
		"a tab":        with("Sec-Fetch-Dest", "document"),
		"an object":    with("Sec-Fetch-Dest", "object"),
		"an embed":     with("Sec-Fetch-Dest", "embed"),
		"an old frame": with("Sec-Fetch-Dest", "frame"),
		"another site": with("Sec-Fetch-Site", "cross-site"),
		"a sibling":    with("Sec-Fetch-Site", "same-site"),
		"typed":        with("Sec-Fetch-Site", "none"),
		"one header":   {"Sec-Fetch-Dest": "iframe"},
		"preload":      with("Service-Worker-Navigation-Preload", "true"),
		"none":         {},
	} {
		if rr := s.do(http.MethodGet, "review?id="+id, headers, "", nil); rr.Code != http.StatusForbidden || strings.Contains(rr.Body.String(), "data-token") {
			t.Errorf("%s got %d", name, rr.Code)
		}
	}
	rr := s.do(http.MethodGet, "review?id="+id, fromFrame, "", nil)
	csp := rr.Header().Get("Content-Security-Policy")
	for _, want := range []string{"sandbox allow-scripts allow-popups", "default-src 'none'", "frame-ancestors 'self'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("the policy lacks %q: %s", want, csp)
		}
	}
	if strings.Contains(csp, "allow-same-origin") || rr.Header().Get("X-Frame-Options") != "" {
		t.Errorf("headers = %v", rr.Header())
	}
	other := a.signIn("admin")
	if !strings.Contains(other.review(id), "no longer kept") {
		t.Error("another session of the same account sees the request")
	}
	raw, _, err := a.tc.AppCtx.CreateApiToken(userIDByName(t, a.tc, "admin"), "t", nil)
	if err != nil {
		t.Fatal(err)
	}
	bearer := &agentSession{agentRoutes: a}
	withBearer := func(h map[string]string) map[string]string {
		out := map[string]string{"Authorization": "Bearer " + raw}
		for k, v := range h {
			out[k] = v
		}
		return out
	}
	contentType, body := agentForm(question("Who?"))
	for name, rr := range map[string]*httptest.ResponseRecorder{
		"review":  bearer.do(http.MethodGet, "review?id="+id, withBearer(fromFrame), "", nil),
		"state":   bearer.do(http.MethodGet, "state?id="+id, withBearer(fromPage), "", nil),
		"prepare": bearer.do(http.MethodPost, "prepare", withBearer(fromPage), contentType, body),
		"send":    bearer.do(http.MethodPost, "send", withBearer(fromPage), "application/json", strings.NewReader(`{"id":"`+id+`"}`)),
		"stop":    bearer.do(http.MethodPost, "stop", withBearer(fromPage), "application/json", strings.NewReader(`{"id":"`+id+`"}`)),
		"finish":  bearer.do(http.MethodPost, "finish", withBearer(fromPage), "application/json", strings.NewReader(`{"id":"`+id+`"}`)),
		"discard": bearer.do(http.MethodPost, "discard", withBearer(fromPage), "application/json", strings.NewReader(`{"id":"`+id+`"}`)),
	} {
		if got := agentCode(rr); got != "403 not_allowed" {
			t.Errorf("%s with an API token: %s", name, got)
		}
	}
	cross := map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "cors", "Sec-Fetch-Dest": "empty"}
	for _, path := range []string{"send", "stop", "finish", "discard"} {
		if got := agentCode(s.do(http.MethodPost, path, cross, "application/json", strings.NewReader(`{"id":"`+id+`"}`))); got != "403 not_allowed" {
			t.Errorf("%s from another site: %s", path, got)
		}
	}
	withoutCSRF := &agentSession{a, s.cookie, ""}
	if rr := withoutCSRF.post("discard", id, ""); rr.Code != http.StatusForbidden {
		t.Errorf("without the CSRF token: %d", rr.Code)
	}
	if s.state(id) != "ready" || a.calls() != 0 {
		t.Errorf("state %s, %d calls", s.state(id), a.calls())
	}
	worker := doReq(a.tc, http.MethodGet, "/v1/plugins/ag/worker.js", map[string]string{"Service-Worker": "script"}, []*http.Cookie{s.cookie}, nil)
	if worker.Code != http.StatusForbidden {
		t.Errorf("a service worker's script: %d", worker.Code)
	}
}

func TestPluginAgentRoutes_PlainHTTP(t *testing.T) {
	a := newAgentRoutes(t, true)
	s := a.signIn("admin")
	contentType, body := agentForm(question("Who?"))
	if got := agentCode(s.do(http.MethodPost, "prepare", nil, contentType, body)); got != "403 plain_http" {
		t.Fatalf("prepare = %s", got)
	}
	a.set(map[string]string{"ai_plugin_allow_plain_http": "1"})
	contentType, body = agentForm(question("Who?"))
	rr := s.do(http.MethodPost, "prepare", nil, contentType, body)
	var out struct{ ID string }
	if json.Unmarshal(rr.Body.Bytes(), &out) != nil || out.ID == "" {
		t.Fatalf("prepare = %d %s", rr.Code, rr.Body)
	}
	const warning = "cannot keep the plugin from pressing Send itself"
	if frame := s.do(http.MethodGet, "review?id="+out.ID, nil, "", nil).Body.String(); !strings.Contains(frame, warning) || agentTokenIn(frame, "custom") == "" {
		t.Error("the frame does not warn, or cannot be used")
	}
	// Where the browser does say what asks, it is still held to it.
	if rr := s.do(http.MethodGet, "review?id="+out.ID, fromPage, "", nil); rr.Code != http.StatusForbidden {
		t.Errorf("a script gets the frame: %d", rr.Code)
	}
	if strings.Contains(s.review(out.ID), warning) {
		t.Error("the frame warns on a secure connection")
	}
}

func TestPluginAgentRoutes_WhoMayAsk(t *testing.T) {
	a := newAgentRoutes(t, true)
	groups := []*models.Group{{Name: "inside"}, {Name: "outside"}}
	for _, g := range groups {
		if err := a.tc.DB.Create(g).Error; err != nil {
			t.Fatal(err)
		}
	}
	guest := a.account("a-guest", models.RoleGuest, &groups[0].ID)
	limited := a.account("a-limited", models.RoleUser, &groups[0].ID)
	if rr := limited.tryPrepare(question("Who?")); rr.Code != http.StatusForbidden {
		t.Errorf("a limited account at a plugin that is closed to it: %d", rr.Code)
	}
	if err := a.tc.AppCtx.SetPluginScopedAccess("ag", true); err != nil {
		t.Fatal(err)
	}
	if rr := guest.tryPrepare(question("Who?")); rr.Code != http.StatusForbidden {
		t.Errorf("a guest: %d", rr.Code)
	}
	id := limited.prepare(question("Who?"))
	if state := a.signIn("admin").state(id); state != "gone" {
		t.Errorf("another account sees the request: %s", state)
	}
	for i, want := range []int{http.StatusOK, http.StatusUnprocessableEntity} {
		resource := agentResource(t, a.tc, groups[i].ID, "text/plain", "It says so.")
		fields := question("Who?")
		fields["resources"] = fmt.Sprint(resource)
		if rr := limited.tryPrepare(fields); rr.Code != want || strings.Contains(rr.Body.String(), "outside") {
			t.Errorf("a file of group %d: %d %s, want %d", i, rr.Code, rr.Body, want)
		}
		action := map[string]string{"action": "about", "entity": fmt.Sprintf("resource:%d", resource), "params": `{"tone":"kind"}`}
		if rr := limited.tryPrepare(action); rr.Code != want {
			t.Errorf("the action on a file of group %d: %d %s, want %d", i, rr.Code, rr.Body, want)
		}
	}
	// What an account may see is part of its session.
	if err := a.tc.DB.Model(&models.User{}).Where("username = ?", "a-limited").Update("scope_group_id", groups[1].ID).Error; err != nil {
		t.Fatal(err)
	}
	if state := limited.state(id); state != "gone" {
		t.Errorf("the request is still there for an account that was moved: %s", state)
	}
	if a.calls() != 0 {
		t.Errorf("%d calls", a.calls())
	}
}

// agentResource stores a file in a group.
func agentResource(t *testing.T, tc *TestContext, owner uint, contentType, content string) uint {
	t.Helper()
	location := fmt.Sprintf("/agent-%d.txt", time.Now().UnixNano())
	f, err := tc.Fs.Create(location)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(content)
	_ = f.Close()
	r := &models.Resource{Name: "note.txt", Location: location, ContentType: contentType, FileSize: int64(len(content)), OwnerId: &owner, ResourceCategoryId: 1}
	if err := tc.DB.Create(r).Error; err != nil {
		t.Fatal(err)
	}
	return r.ID
}

func TestPluginAgentRoutes_Actions(t *testing.T) {
	a := newAgentRoutes(t, true)
	s := a.signIn("admin")
	group := &models.Group{Name: "g"}
	if err := a.tc.DB.Create(group).Error; err != nil {
		t.Fatal(err)
	}
	text, picture := agentResource(t, a.tc, group.ID, "text/plain", "What the note says"), agentResource(t, a.tc, group.ID, "image/png", "x")
	on := func(id uint, params string) map[string]string {
		return map[string]string{"action": "about", "entity": fmt.Sprintf("resource:%d", id), "params": params}
	}
	id := s.prepare(on(text, `{"tone":"kind"}`))
	if frame := s.review(id); !strings.Contains(frame, fmt.Sprintf("resource %d kind", text)) {
		t.Error("the task did not get the entity and the values of the form")
	} else if !strings.Contains(frame, "What the note says") {
		t.Error("the resource the action is on is not attached")
	}
	for name, fields := range map[string]map[string]string{
		"a required value missing": on(text, `{}`),
		"another kind of file":     on(picture, `{"tone":"kind"}`),
		"a resource that is gone":  on(9999, `{"tone":"kind"}`),
		"another entity":           {"action": "about", "entity": fmt.Sprintf("note:%d", text), "params": `{"tone":"kind"}`},
		"no entity":                {"action": "about", "params": `{"tone":"kind"}`},
		"no such action":           {"action": "nothing", "entity": fmt.Sprintf("resource:%d", text)},
		"a task beside it":         {"action": "about", "task": "ask", "entity": fmt.Sprintf("resource:%d", text), "params": `{"tone":"kind"}`},
		"an entity without action": {"task": "seen", "entity": fmt.Sprintf("resource:%d", text)},
		"params that are no JSON":  {"task": "ask", "params": "q=1"},
		"params that are a list":   {"task": "ask", "params": "[1]"},
	} {
		if rr := s.tryPrepare(fields); rr.Code < 400 || rr.Code >= 500 || !strings.Contains(rr.Body.String(), `"error":"`) {
			t.Errorf("%s: %d %s", name, rr.Code, rr.Body)
		}
	}
	rr := doReq(a.tc, http.MethodPost, "/v1/jobs/action/run", map[string]string{"Content-Type": "application/json", "Accept": "application/json", "X-CSRF-Token": s.csrf},
		[]*http.Cookie{s.cookie}, strings.NewReader(fmt.Sprintf(`{"plugin":"ag","action":"about","entity_ids":[%d],"params":{"tone":"kind"}}`, text)))
	if rr.Code < 400 {
		t.Errorf("the ordinary route runs an action that asks an AI: %d %s", rr.Code, rr.Body)
	}
	if a.calls() != 0 {
		t.Errorf("%d calls", a.calls())
	}
}

func TestPluginAgentRoutes_SizeAndMethod(t *testing.T) {
	a := newAgentRoutes(t, false)
	s := &agentSession{agentRoutes: a}
	big := agentFile{"big.txt", bytes.Repeat([]byte("a"), 26<<20)}
	if got := agentCode(s.tryPrepare(question("Who?"), big)); got != "413 too_large" {
		t.Errorf("26 MB: %s", got)
	}
	if rr := s.do(http.MethodPost, "send", fromPage, "application/json", strings.NewReader(`{"id":"x","token":"`+strings.Repeat("a", 5000)+`"}`)); rr.Code != http.StatusBadRequest {
		t.Errorf("a long body for send: %d", rr.Code)
	}
	for name, params := range map[string]string{"a long text": `{"q":"` + strings.Repeat("a", 1<<20) + `"}`, "many lists": `{"q":[[]` + strings.Repeat(",[]", 10000) + `]}`} {
		if got := agentCode(s.tryPrepare(map[string]string{"task": "ask", "params": params})); got != "413 too_large" {
			t.Errorf("%s: %s", name, got)
		}
	}
	for _, path := range []string{"prepare", "send", "stop", "finish", "discard"} {
		if rr := s.do(http.MethodGet, path, fromPage, "", nil); rr.Code != http.StatusMethodNotAllowed {
			t.Errorf("GET %s: %d", path, rr.Code)
		}
	}
	if rr := s.do(http.MethodPost, "review", fromFrame, "application/json", strings.NewReader("{}")); rr.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST review: %d", rr.Code)
	}
}

// agentShown is what a person can read in the frame, on one line, and the pictures it shows.
func agentShown(t *testing.T, frame string) (text string, pictures []string) {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(frame))
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && (n.Data == "script" || n.Data == "style") {
			return
		}
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
			b.WriteString(" ")
		}
		for _, attr := range n.Attr {
			if n.Data == "img" && attr.Key == "src" {
				pictures = append(pictures, attr.Val)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return oneLine(b.String()), pictures
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// agentProtocol are the words of the providers' own formats.
var agentProtocol = []string{"system", "user", "assistant", "text", "image", "image_url", "file", "document", "base64", "input_text", "input_image", "input_file",
	"output_text", "message", "function", "auto", "ephemeral", "disabled", "image/jpeg", "image/png", "application/pdf"}

// The rule the window stands for: everything that goes to a provider was in it. Each
// string of the real request is looked for in what the frame shows.
func TestPluginAgentRoutes_TheFrameShowsAllThatIsSent(t *testing.T) {
	for provider, host := range map[string]string{"custom": "nas.example.org:8080", "openai": "api.openai.com", "anthropic": "api.anthropic.com"} {
		t.Run(provider, func(t *testing.T) {
			a := newAgentRoutes(t, true)
			s := a.signIn("admin")
			var given []string // what may be there beside what the frame shows
			check := func(frame string, body []byte) {
				t.Helper()
				text, pictures := agentShown(t, frame)
				var visit func(key string, v any)
				visit = func(key string, v any) {
					switch v := v.(type) {
					case map[string]any:
						if key == "parameters" || key == "input_schema" {
							schema, _ := json.Marshal(v)
							if !strings.Contains(strings.ReplaceAll(text, " ", ""), unescaped(string(schema))) {
								t.Errorf("the frame lacks the schema %s", schema)
							}
							return
						}
						for k, item := range v {
							visit(k, item)
						}
					case []any:
						for _, item := range v {
							visit(key, item)
						}
					case string:
						data := v
						if _, after, ok := strings.Cut(v, ";base64,"); ok {
							data = after
						}
						if raw, err := base64.StdEncoding.DecodeString(data); err == nil && len(raw) > 20 {
							if !bytes.Equal(raw, agentPDF) && !slices.ContainsFunc(pictures, func(src string) bool { return strings.HasSuffix(src, ","+data) }) {
								t.Errorf("%d bytes under %q were not shown", len(raw), key)
							}
							return
						}
						if slices.Contains(agentProtocol, v) || slices.Contains(given, v) {
							return
						}
						for line := range strings.Lines(v) {
							if line = oneLine(line); line != "" && !strings.Contains(text, line) {
								t.Errorf("under %q goes out what the frame does not show:\n%s\nshown: %s", key, line, text)
							}
						}
					}
				}
				var request map[string]any
				if err := json.Unmarshal(body, &request); err != nil {
					t.Fatal(err)
				}
				visit("", request)
			}
			send := func(id string) (frame string) {
				t.Helper()
				frame = s.review(id)
				if rr := s.post("send", id, agentTokenIn(frame, provider)); !strings.Contains(rr.Body.String(), "sending") {
					t.Fatalf("send: %s", rr.Body)
				}
				if state := s.wait(id); state != "answered" {
					t.Fatalf("%s: %s", state, s.review(id))
				}
				return frame
			}
			a.answer = func(n int) string {
				return []string{"", `{"nome": "Wrong"}`, `{"name": "Ann"}`, `{"name": "Bob"}`}[n]
			}
			id := s.prepare(question(`Who is "this" <b>& why</b>?`), agentFile{"a photo.png", agentPicture()}, agentFile{"letter.pdf", agentPDF}, agentFile{"a.txt", []byte("One line.\nAnother line.\n")})
			frame := send(id)
			if a.calls() != 2 {
				t.Fatalf("%d calls, want the first and its repeat", a.calls())
			}
			if !strings.Contains(frame, "it is asked for once more, with the same content") {
				t.Error("the frame does not announce the repeat")
			}
			if a.sent[0].host != host {
				t.Errorf("sent to %s", a.sent[0].host)
			}
			check(frame, a.sent[0].body)
			// The repeat carries the model's own words back, and what was wrong with them.
			given = []string{`{"nome": "Wrong"}`}
			frame += "<p>This answer does not have the form that was asked for: Give the whole answer once more, in the right form.</p>"
			var repeat map[string]any
			_ = json.Unmarshal(a.sent[1].body, &repeat)
			wrong := regexp.MustCompile(`- [^\\"]*(name|nome)[^\\"]*`).FindAllString(string(a.sent[1].body), -1)
			check(frame+"<p>"+strings.Join(wrong, "</p><p>")+"</p>", a.sent[1].body)

			var done struct{ Conversation string }
			_ = json.Unmarshal(s.post("finish", id, "").Body.Bytes(), &done)
			fields := question("And now?")
			fields["conversation"] = done.Conversation
			frame = send(s.prepare(fields))
			given = nil
			if !strings.Contains(frame, "Sent before in this conversation") {
				t.Error("the follow-up does not say that the first message goes out again")
			}
			check(frame, a.sent[2].body)
			if !bytes.Contains(a.sent[2].body, []byte(base64.StdEncoding.EncodeToString(agentPDF))) {
				t.Error("the follow-up lacks the files of the first message")
			}
		})
	}
}

func unescaped(s string) string {
	return strings.ReplaceAll(strings.NewReplacer(`\u003c`, "<", `\u003e`, ">", `\u0026`, "&").Replace(s), " ", "")
}
