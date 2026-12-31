package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/gorilla/mux"

	"mahresources/application_context"
	"mahresources/auth"
	"mahresources/plugin_system"
	"mahresources/server/api_handlers"
)

// The routes behind a plugin's AI request, all under /v1/plugins/{pluginName}/agent/
// (docs/plans/2026-12-30-plugin-agent.md, "Routes"). prepare freezes a request, review
// shows it, send takes review's one-time token and starts the call, state answers how
// it stands, finish runs the plugin's done. Each belongs to the browser session that
// prepared the request.

// pluginAgentPrepareBodyLimit is 24 MB of files and what stands beside them.
const pluginAgentPrepareBodyLimit = 24<<20 + 1<<20

// pluginAgentMaxFormBytes is for what stands beside the files, first of all params: the
// 200,000 characters a request may send, and room.
const pluginAgentMaxFormBytes = 1 << 20

var errPluginAgentFormTooLarge = &application_context.PluginAgentProblem{Code: application_context.PluginAgentTooLarge,
	Message: "This page sent more than fits into one request beside its files."}

const pluginAgentPathPart = "/agent/"

// isPluginAgentPrepare matches the one route whose body may be large.
func isPluginAgentPrepare(path string) bool {
	rest, ok := strings.CutPrefix(path, "/v1/plugins/")
	if !ok {
		return false
	}
	name, ok := strings.CutSuffix(rest, pluginAgentPathPart+"prepare")
	return ok && name != "" && !strings.Contains(name, "/")
}

func registerPluginAgentRoutes(router *mux.Router, appCtx *application_context.MahresourcesContext) {
	h := &pluginAgentHandlers{appCtx: appCtx, agents: appCtx.PluginAgents()}
	const prefix = "/v1/plugins/{pluginName}" + pluginAgentPathPart
	router.Methods(http.MethodPost).Path(prefix + "prepare").HandlerFunc(h.prepare)
	router.Methods(http.MethodGet).Path(prefix + "review").HandlerFunc(h.review)
	router.Methods(http.MethodGet).Path(prefix + "state").HandlerFunc(h.state)
	router.Methods(http.MethodPost).Path(prefix + "send").HandlerFunc(h.send)
	router.Methods(http.MethodPost).Path(prefix + "stop").HandlerFunc(h.stop)
	router.Methods(http.MethodPost).Path(prefix + "finish").HandlerFunc(h.finish)
	router.Methods(http.MethodPost).Path(prefix + "discard").HandlerFunc(h.discard)
	// Any other method of these paths stays theirs, and no plugin endpoint answers it.
	router.Path(prefix + "{route:" + strings.Join(plugin_system.AgentRouteNames, "|") + "}").HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
	})
}

type pluginAgentHandlers struct {
	appCtx *application_context.MahresourcesContext
	agents *application_context.PluginAgents
}

// fetchMetadata says what the browser reports about a request. A script in a page can
// neither set nor remove these headers; a browser sends them on secure connections and
// to localhost only.
func fetchMetadata(r *http.Request) (site, dest, mode string, present bool) {
	site, dest, mode = r.Header.Get("Sec-Fetch-Site"), r.Header.Get("Sec-Fetch-Dest"), r.Header.Get("Sec-Fetch-Mode")
	return site, dest, mode, site != "" || dest != "" || mode != ""
}

// pluginAgentApproval says why the person behind r could not approve a request to an
// AI, or "" where they could: a browser session that may write, on a connection where
// the review window can be protected.
func pluginAgentApproval(appCtx *application_context.MahresourcesContext, r *http.Request) string {
	p := auth.PrincipalFromContext(r.Context())
	if !p.CanWrite() || appCtx.AuthEnabled() && auth.AuthenticationMechanismFromContext(r.Context()) != auth.AuthenticationMechanismCookie {
		return plugin_system.AgentNotAllowed
	}
	if _, _, _, present := fetchMetadata(r); !present && !appCtx.PluginAIAllowPlainHTTP() {
		return plugin_system.AgentPlainHTTP
	}
	return ""
}

// withPluginAgentApproval marks each request that shows somebody a page, or calls an
// endpoint of a plugin, with whether that person could approve a request to an AI.
// mah.agent.status() reads it. Work without the mark has nobody who could.
//
// It also refuses to hand out a service worker: the application has none, and one could
// read the review document as it is loaded.
func withPluginAgentApproval(appCtx *application_context.MahresourcesContext, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Service-Worker") != "" {
			http.Error(w, "this application has no service worker", http.StatusForbidden)
			return
		}
		_, pluginPath := pluginCodePathName(r.URL.Path)
		if pluginPath || r.Method == http.MethodGet {
			r = r.WithContext(plugin_system.WithAgentApproval(r.Context(), pluginAgentApproval(appCtx, r)))
		}
		next.ServeHTTP(w, r)
	})
}

// owner names whose request this is, and answers itself where nobody here may have one.
func (h *pluginAgentHandlers) owner(w http.ResponseWriter, r *http.Request) (application_context.PluginAgentOwner, bool) {
	owner := application_context.PluginAgentOwner{Account: api_handlers.GenerationRateKey(h.appCtx, r)}
	switch pluginAgentApproval(h.appCtx, r) {
	case "":
	case plugin_system.AgentPlainHTTP:
		pluginAgentError(w, http.StatusForbidden, plugin_system.AgentPlainHTTP,
			"Asking an AI needs a secure connection (https). An administrator can set one up or allow it without.")
		return owner, false
	default:
		pluginAgentError(w, http.StatusForbidden, plugin_system.AgentNotAllowed, "Only somebody signed in here who may change things can ask an AI.")
		return owner, false
	}
	if h.appCtx.AuthEnabled() {
		cookie, err := r.Cookie(h.appCtx.SessionCookieName())
		if err != nil {
			pluginAgentError(w, http.StatusForbidden, plugin_system.AgentNotAllowed, "Only somebody signed in here can ask an AI.")
			return owner, false
		}
		// What the account may see is part of it: a request prepared before that
		// changed is nobody's afterwards.
		p := auth.PrincipalFromContext(r.Context())
		owner.Session = auth.HashToken(cookie.Value) + " " + string(p.Role)
		if p.ScopeGroupID != nil {
			owner.Session += " " + strconv.FormatUint(uint64(*p.ScopeGroupID), 10)
		}
	}
	return owner, true
}

// sameSite refuses a request that a browser says another site's page made.
func sameSite(w http.ResponseWriter, r *http.Request) bool {
	if site, _, _, present := fetchMetadata(r); present && site != "same-origin" {
		pluginAgentError(w, http.StatusForbidden, plugin_system.AgentNotAllowed, "This must be asked for from a page of this application.")
		return false
	}
	return true
}

func pluginAgentError(w http.ResponseWriter, status int, code, message string) {
	pluginAgentAnswer(w, status, map[string]string{"error": message, "code": code})
}

func pluginAgentAnswer(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		log.Printf("plugin agent: answer not written: %v", err)
	}
}

// refuse answers an error of the service. Only what it says for people is passed on.
func (h *pluginAgentHandlers) refuse(w http.ResponseWriter, err error) {
	var problem *application_context.PluginAgentProblem
	if !errors.As(err, &problem) {
		if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			log.Printf("plugin agent: %v", err)
		}
		pluginAgentError(w, http.StatusInternalServerError, application_context.PluginAgentAuthorError, "This did not work. The server's log says why.")
		return
	}
	status := http.StatusUnprocessableEntity
	switch problem.Code {
	case application_context.PluginAgentNotAvailable, application_context.PluginAgentExpired:
		status = http.StatusConflict
	case application_context.PluginAgentLimited:
		status = http.StatusTooManyRequests
	case application_context.PluginAgentTooLarge:
		status = http.StatusRequestEntityTooLarge
	case application_context.PluginAgentBusy:
		status = http.StatusServiceUnavailable
	}
	pluginAgentError(w, status, problem.Code, problem.Message)
}

// prepare takes a multipart form: task or action (with entity), conversation, params as
// a JSON object, resources as ids, file_fields as a JSON list with the input's name of
// each file, and the files.
func (h *pluginAgentHandlers) prepare(w http.ResponseWriter, r *http.Request) {
	owner, ok := h.owner(w, r)
	if !ok || !sameSite(w, r) {
		return
	}
	in, err := readPluginAgentForm(r)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			pluginAgentError(w, http.StatusRequestEntityTooLarge, application_context.PluginAgentTooLarge, "Together the files are larger than 24 MB.")
			return
		}
		if err == errPluginAgentFormTooLarge {
			h.refuse(w, err)
			return
		}
		pluginAgentError(w, http.StatusBadRequest, application_context.PluginAgentAuthorError, "The page's request cannot be read: "+err.Error())
		return
	}
	scoped := scopedCtx(h.appCtx, r)
	plugin := mux.Vars(r)["pluginName"]
	if action := r.FormValue("action"); action != "" {
		if err := h.fromAction(scoped, r, plugin, action, in); err != nil {
			h.refuse(w, err)
			return
		}
	} else if r.FormValue("entity") != "" {
		pluginAgentError(w, http.StatusBadRequest, application_context.PluginAgentAuthorError, "The page's request names an entity without an action.")
		return
	}
	in.Owner, in.Plugin, in.Principal = owner, plugin, auth.DescribeContext(r.Context())
	in.Log = h.appCtx.LogFromRequest(r)
	id, err := h.agents.Prepare(plugin_system.WithMRQLCache(r.Context()), scoped, *in)
	if err != nil {
		h.refuse(w, err)
		return
	}
	pluginAgentAnswer(w, http.StatusOK, map[string]string{"id": id})
}

// fromAction makes the request that an action's button asks for: its task, with the
// entity it is on and the values of its form, after every check of an ordinary run.
func (h *pluginAgentHandlers) fromAction(scoped *application_context.MahresourcesContext, r *http.Request, plugin, actionID string, in *application_context.PluginAgentPrepare) error {
	refused := func(code, message string) error {
		return &application_context.PluginAgentProblem{Code: code, Message: message}
	}
	pm := h.appCtx.PluginManager()
	if pm == nil {
		return refused(application_context.PluginAgentNotAvailable, "There are no plugins here.")
	}
	action, _, err := pm.FindAction(plugin, actionID)
	if err != nil || action.Agent == "" {
		return refused(application_context.PluginAgentNotAvailable, "This action is no longer there. Reload the page.")
	}
	entityType, id, _ := strings.Cut(r.FormValue("entity"), ":")
	entityID, err := strconv.ParseUint(id, 10, 64)
	if err != nil || entityID == 0 || entityType != action.Entity {
		return refused(application_context.PluginAgentAuthorError, "The page's request does not say what the action is for.")
	}
	if in.Task != "" || in.Conversation != "" || len(in.Resources) > 0 || len(in.Uploads) > 0 {
		return refused(application_context.PluginAgentAuthorError, "The page's request holds more than an action takes.")
	}
	if refusal := api_handlers.CheckActionRun(scoped, r, action, []uint{uint(entityID)}, in.Params); refusal != nil {
		message := ""
		if refusal.Err != nil {
			message = refusal.Err.Error()
		}
		for _, e := range refusal.Errors {
			message = strings.TrimSpace(message + " " + e.Message)
		}
		return refused(application_context.PluginAgentRefused, message)
	}
	in.Task, in.Entity = action.Agent, &plugin_system.AgentEntity{Type: entityType, ID: uint(entityID)}
	// The resource is what the action is about, so a task that takes files gets it as one.
	if task, ok := pm.AgentTask(plugin, action.Agent); ok && entityType == "resource" && task.MaxFiles > 0 {
		in.Resources = []uint{uint(entityID)}
	}
	return nil
}

func readPluginAgentForm(r *http.Request) (*application_context.PluginAgentPrepare, error) {
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		return nil, err
	}
	defer r.MultipartForm.RemoveAll()
	size := 0
	for _, values := range r.MultipartForm.Value {
		for _, value := range values {
			size += len(value)
		}
	}
	if size > pluginAgentMaxFormBytes {
		return nil, errPluginAgentFormTooLarge
	}
	in := &application_context.PluginAgentPrepare{Task: r.FormValue("task"), Conversation: r.FormValue("conversation"), Params: map[string]any{}}
	if params := r.FormValue("params"); params != "" {
		if err := json.Unmarshal([]byte(params), &in.Params); err != nil {
			return nil, errors.New("params is not a JSON object")
		}
		if !plugin_system.AgentValuesFit(in.Params) {
			return nil, errPluginAgentFormTooLarge
		}
		in.ParamsSize = int64(len(params))
	}
	for _, id := range strings.FieldsFunc(r.FormValue("resources"), func(c rune) bool { return c == ',' || c == ' ' }) {
		n, err := strconv.ParseUint(id, 10, 64)
		if err != nil || n == 0 {
			return nil, errors.New("resources holds something that is no id")
		}
		in.Resources = append(in.Resources, uint(n))
	}
	var fields []string
	if names := r.FormValue("file_fields"); names != "" {
		if err := json.Unmarshal([]byte(names), &fields); err != nil {
			return nil, errors.New("file_fields is not a list of names")
		}
	}
	for i, header := range r.MultipartForm.File["file"] {
		f, err := header.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(f)
		f.Close()
		if err != nil {
			return nil, err
		}
		upload := application_context.PluginAgentUpload{Name: header.Filename, Data: data}
		if i < len(fields) {
			upload.Field = fields[i]
		}
		in.Uploads = append(in.Uploads, upload)
	}
	return in, nil
}

// review answers the frame. It is the one response that carries send tokens, so it goes
// to nothing but a frame of a page of this application, in the session that prepared
// the request. A script can neither fetch it nor set the headers this goes by.
func (h *pluginAgentHandlers) review(w http.ResponseWriter, r *http.Request) {
	owner, ok := h.owner(w, r)
	if !ok {
		return
	}
	site, dest, mode, present := fetchMetadata(r)
	if present && (site != "same-origin" || dest != "iframe" || mode != "navigate") || r.Header.Get("Service-Worker-Navigation-Preload") != "" {
		pluginAgentError(w, http.StatusForbidden, plugin_system.AgentNotAllowed, "This is shown in the review window only.")
		return
	}
	view := h.agents.Review(owner, mux.Vars(r)["pluginName"], r.URL.Query().Get("id"), !present)
	if err := writePluginAgentFrame(w, view); err != nil {
		log.Printf("plugin agent: review not written: %v", err)
	}
}

func (h *pluginAgentHandlers) state(w http.ResponseWriter, r *http.Request) {
	owner, ok := h.owner(w, r)
	if !ok || !sameSite(w, r) {
		return
	}
	state, seconds := h.agents.State(owner, mux.Vars(r)["pluginName"], r.URL.Query().Get("id"))
	pluginAgentAnswer(w, http.StatusOK, map[string]any{"state": state, "seconds": seconds})
}

type pluginAgentBody struct {
	ID    string `json:"id"`
	Token string `json:"token"`
}

// posted reads the small JSON body of send, stop, finish and discard.
func (h *pluginAgentHandlers) posted(w http.ResponseWriter, r *http.Request) (owner application_context.PluginAgentOwner, body pluginAgentBody, ok bool) {
	if owner, ok = h.owner(w, r); !ok || !sameSite(w, r) {
		return owner, body, false
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil || body.ID == "" {
		pluginAgentError(w, http.StatusBadRequest, application_context.PluginAgentAuthorError, "The page's request cannot be read.")
		return owner, body, false
	}
	return owner, body, true
}

func (h *pluginAgentHandlers) send(w http.ResponseWriter, r *http.Request) {
	owner, body, ok := h.posted(w, r)
	if !ok {
		return
	}
	state, err := h.agents.Send(h.appCtx.LogFromRequest(r), owner, mux.Vars(r)["pluginName"], body.ID, body.Token)
	if err != nil {
		h.refuse(w, err)
		return
	}
	pluginAgentAnswer(w, http.StatusOK, map[string]string{"state": state})
}

func (h *pluginAgentHandlers) stop(w http.ResponseWriter, r *http.Request) {
	if owner, body, ok := h.posted(w, r); ok {
		pluginAgentAnswer(w, http.StatusOK, map[string]string{"state": h.agents.Stop(owner, mux.Vars(r)["pluginName"], body.ID)})
	}
}

func (h *pluginAgentHandlers) discard(w http.ResponseWriter, r *http.Request) {
	if owner, body, ok := h.posted(w, r); ok {
		h.agents.Discard(owner, mux.Vars(r)["pluginName"], body.ID)
		pluginAgentAnswer(w, http.StatusOK, map[string]string{"state": "gone"})
	}
}

func (h *pluginAgentHandlers) finish(w http.ResponseWriter, r *http.Request) {
	owner, body, ok := h.posted(w, r)
	if !ok {
		return
	}
	done, err := h.agents.Finish(plugin_system.WithMRQLCache(r.Context()), owner, mux.Vars(r)["pluginName"], body.ID, auth.DescribeContext(r.Context()))
	switch {
	case err != nil:
		h.refuse(w, err)
	case done.Next:
		pluginAgentAnswer(w, http.StatusOK, map[string]bool{"next": true})
	case done.Failed:
		pluginAgentAnswer(w, http.StatusOK, map[string]bool{"failed": true})
	case done.Gone && done.Message != "":
		pluginAgentAnswer(w, http.StatusOK, map[string]any{"gone": true, "error": done.Message})
	case done.Gone:
		pluginAgentAnswer(w, http.StatusOK, map[string]bool{"gone": true})
	default:
		pluginAgentAnswer(w, http.StatusOK, map[string]any{"result": done.Result, "conversation": done.Conversation})
	}
}
