package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/mux"

	"mahresources/application_context"
	"mahresources/auth"
	"mahresources/models"
	"mahresources/server/api_handlers"
)

// The routes of the chat with the assistant (docs/architecture/assistant.md). All of them
// belong to somebody who is signed in in a browser and may write: a person allows here
// what the assistant may read and change, and no token can do that for them.

const (
	assistantPath = "/v1/assistant"
	// assistantBodyLimit is for a message of 100,000 bytes or some long answers, each
	// character of which JSON can write in six.
	assistantBodyLimit = 1 << 20
	// assistantFileBodyLimit is one file of 24 MB and what stands beside it.
	assistantFileBodyLimit = 24<<20 + 64<<10
	// assistantWait is how long a page waits for news at once.
	assistantWait = 25 * time.Second
)

const assistantNotAllowed = "not_allowed"

// assistantOpen reports whether the person behind r can use the assistant at all.
func assistantOpen(appCtx *application_context.MahresourcesContext, r *http.Request) bool {
	return auth.PrincipalFromContext(r.Context()).CanWrite() &&
		(!appCtx.AuthEnabled() || auth.AuthenticationMechanismFromContext(r.Context()) == auth.AuthenticationMechanismCookie)
}

type assistantHandlers struct {
	appCtx     *application_context.MahresourcesContext
	assistants *application_context.Assistants
	access     api_handlers.TemplateRunAccessFactory
}

func registerAssistantRoutes(router *mux.Router, appCtx *application_context.MahresourcesContext) {
	h := &assistantHandlers{appCtx: appCtx, assistants: appCtx.Assistants(), access: templateRunAccessFactory(appCtx)}
	const chat = assistantPath + "/chats/{id:[0-9]+}"
	for _, route := range []struct {
		method, path string
		handle       func(*assistantCall) (any, error)
	}{
		{http.MethodGet, assistantPath, h.status},
		{http.MethodGet, assistantPath + "/viewing", h.viewing},
		{http.MethodPost, assistantPath + "/access/preview", h.previewAccess},
		{http.MethodPost, assistantPath + "/messages", h.send},
		{http.MethodPost, assistantPath + "/files", h.attach},
		{http.MethodGet, assistantPath + "/files/{file:[0-9]+}", h.file},
		{http.MethodDelete, assistantPath + "/files/{file:[0-9]+}", h.detach},
		{http.MethodGet, assistantPath + "/chats", h.chats},
		{http.MethodGet, chat, h.chat},
		{http.MethodDelete, chat, h.deleteChat},
		{http.MethodGet, chat + "/updates", h.updates},
		{http.MethodPost, chat + "/stop", h.stop},
		{http.MethodPost, chat + "/continue", h.goOn},
		{http.MethodPost, chat + "/save", h.save},
		{http.MethodPost, chat + "/requests/{request:[0-9]+}", h.decide},
		{http.MethodDelete, chat + "/access/{access:[0-9]+}", h.removeAccess},
		{http.MethodDelete, chat + "/domains/{domain}", h.forgetDomain},
	} {
		router.Methods(route.method).Path(route.path).HandlerFunc(h.serve(route.handle))
	}
}

// assistantCall is one request. person is bound to whoever made it.
type assistantCall struct {
	w      http.ResponseWriter
	r      *http.Request
	person *application_context.MahresourcesContext
}

// assistantDone is the answer where there is nothing to tell.
type assistantDone struct {
	OK bool `json:"ok"`
}

var errAssistantAnswered = errors.New("the handler answered by itself")

// assistantBadRequest is a request the page does not make.
type assistantBadRequest string

func (e assistantBadRequest) Error() string { return string(e) }

func (h *assistantHandlers) serve(handle func(*assistantCall) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !assistantOpen(h.appCtx, r) {
			pluginAgentError(w, http.StatusForbidden, assistantNotAllowed, "Only somebody signed in here who may change things can use the assistant.")
			return
		}
		if !sameSite(w, r) {
			return
		}
		answer, err := handle(&assistantCall{w: w, r: r, person: scopedCtx(h.appCtx, r)})
		switch {
		case err == errAssistantAnswered:
		case err != nil:
			refuseAssistantCall(w, r, err)
		case answer == nil:
			pluginAgentAnswer(w, http.StatusOK, assistantDone{true})
		default:
			pluginAgentAnswer(w, http.StatusOK, answer)
		}
	}
}

func refuseAssistantCall(w http.ResponseWriter, r *http.Request, err error) {
	var problem *application_context.PluginAgentProblem
	var bad assistantBadRequest
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &problem):
		status := http.StatusUnprocessableEntity
		switch problem.Code {
		case application_context.PluginAgentNotAvailable, application_context.AssistantMoved, application_context.AssistantConfirm,
			application_context.AssistantBusy, application_context.AssistantDecided:
			status = http.StatusConflict
		case application_context.PluginAgentLimited:
			status = http.StatusTooManyRequests
		case application_context.PluginAgentTooLarge:
			status = http.StatusRequestEntityTooLarge
		}
		pluginAgentError(w, status, problem.Code, problem.Message)
	case errors.As(err, &bad):
		pluginAgentError(w, http.StatusBadRequest, "bad_request", bad.Error())
	case errors.As(err, &tooLarge):
		pluginAgentError(w, http.StatusRequestEntityTooLarge, application_context.PluginAgentTooLarge, "That is more than can be sent at once. A file can have 24 MB.")
	case errors.Is(err, application_context.ErrAssistantChatGone), errors.Is(err, application_context.ErrAssistantFileGone),
		errors.Is(err, application_context.ErrAssistantAccessUnavailable):
		pluginAgentError(w, http.StatusNotFound, application_context.AssistantGone, sentence(err))
	case errors.Is(err, application_context.ErrAssistantReachTooLarge):
		pluginAgentError(w, http.StatusUnprocessableEntity, application_context.PluginAgentTooLarge, sentence(err))
	default:
		if r.Context().Err() == nil {
			log.Printf("assistant: %s %s: %v", r.Method, r.URL.Path, err)
		}
		pluginAgentError(w, http.StatusInternalServerError, "failed", "This did not work. The server's log says why.")
	}
}

func sentence(err error) string {
	text := err.Error()
	return strings.ToUpper(text[:1]) + text[1:] + "."
}

// id is a number of the path, which its pattern has checked; one too large is no row.
func (c *assistantCall) id(name string) uint {
	n, _ := strconv.ParseUint(mux.Vars(c.r)[name], 10, 63)
	return uint(n)
}

func (c *assistantCall) read(into any) error {
	decoder := json.NewDecoder(c.r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return err
		}
		return assistantBadRequest("The page's request cannot be read.")
	}
	return nil
}

// session keeps of the request what a turn needs after it: who made it, which is looked up
// again before every step.
func (h *assistantHandlers) session(c *assistantCall) application_context.AssistantSession {
	r := c.r.Clone(context.WithoutCancel(c.r.Context()))
	r.Body = http.NoBody
	return application_context.AssistantSession{Access: h.access(r), Log: h.appCtx.LogFromRequest(r), Templates: api_handlers.AssistantTemplates}
}

type assistantStatus struct {
	// Destinations is who a chat can go to. None: the assistant is switched off.
	Destinations []application_context.AssistantDestination `json:"destinations"`
	LastChat     uint                                       `json:"lastChat"`
}

func (h *assistantHandlers) status(c *assistantCall) (any, error) {
	chats, err := c.person.AssistantChats()
	if err != nil {
		return nil, err
	}
	status := assistantStatus{Destinations: h.assistants.Destinations()}
	if len(chats) > 0 {
		status.LastChat = chats[0].ID
	}
	return status, nil
}

type assistantViewing struct {
	application_context.AssistantNamed
	// Readable says that the chat can read it already.
	Readable bool `json:"readable"`
}

func (h *assistantHandlers) viewing(c *assistantCall) (any, error) {
	query := c.r.URL.Query()
	id, err := strconv.ParseUint(query.Get("id"), 10, 63)
	chat, chatErr := strconv.ParseUint("0"+query.Get("chat"), 10, 63)
	item := application_context.AssistantAccessItem{Kind: query.Get("kind"), ID: uint(id)}
	if err != nil || chatErr != nil || !application_context.KnownAssistantAccess(item.Kind) {
		return nil, assistantBadRequest("The page's request cannot be read.")
	}
	name, readable, err := c.person.AssistantSees(c.r.Context(), uint(chat), item)
	if err != nil {
		return nil, err
	}
	return assistantViewing{application_context.AssistantNamed{Type: item.Kind, ID: item.ID, Name: name}, readable}, nil
}

type assistantAccessBody struct {
	ChatID uint                                      `json:"chatId"`
	Items  []application_context.AssistantAccessItem `json:"items"`
}

type assistantAccessAnswer struct {
	Items []application_context.AssistantAccessPreview `json:"items"`
	// Added is what all of them together add to what the chat can read already.
	Added application_context.AssistantReachCounts `json:"added"`
}

// assistantMaxAdded is how many items are added with one message.
const assistantMaxAdded = 50

func checkAssistantItems(items []application_context.AssistantAccessItem) error {
	if len(items) > assistantMaxAdded {
		return &application_context.PluginAgentProblem{Code: application_context.PluginAgentTooLarge, Message: "Add at most 50 things with one message."}
	}
	for _, item := range items {
		if !application_context.KnownAssistantAccess(item.Kind) {
			return assistantBadRequest("The page's request cannot be read.")
		}
	}
	return nil
}

func (h *assistantHandlers) previewAccess(c *assistantCall) (any, error) {
	var in assistantAccessBody
	if err := c.read(&in); err != nil {
		return nil, err
	}
	if err := checkAssistantItems(in.Items); err != nil {
		return nil, err
	}
	current, err := c.person.AssistantAccess(in.ChatID)
	if err != nil {
		return nil, err
	}
	items, added, err := c.person.PreviewAssistantAccess(c.r.Context(), current, in.Items)
	if err != nil {
		return nil, err
	}
	return assistantAccessAnswer{items, added}, nil
}

type assistantMessageBody struct {
	// ChatID 0 begins a chat.
	ChatID uint   `json:"chatId"`
	Text   string `json:"text"`
	Files  []uint `json:"files"`
	// Access is what the person confirmed in the access window.
	Access    []application_context.AssistantAccessItem `json:"access"`
	Target    application_context.AssistantTarget       `json:"target"`
	NewTarget bool                                      `json:"newTarget"`
}

type assistantSent struct {
	ChatID uint `json:"chatId"`
}

func (h *assistantHandlers) send(c *assistantCall) (any, error) {
	var in assistantMessageBody
	if err := c.read(&in); err != nil {
		return nil, err
	}
	if err := checkAssistantItems(in.Access); err != nil {
		return nil, err
	}
	id, err := h.assistants.Send(c.person, h.session(c), application_context.AssistantSend{
		ChatID: in.ChatID, Text: in.Text, Files: in.Files, Access: in.Access, Target: in.Target, NewTarget: in.NewTarget,
	})
	if err != nil {
		return nil, err
	}
	return assistantSent{id}, nil
}

func (h *assistantHandlers) attach(c *assistantCall) (any, error) {
	if err := c.r.ParseMultipartForm(8 << 20); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return nil, err
		}
		return nil, assistantBadRequest("The page's request cannot be read.")
	}
	defer c.r.MultipartForm.RemoveAll()
	f, header, err := c.r.FormFile("file")
	if err != nil {
		return nil, assistantBadRequest("The page sent no file.")
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	file, err := c.person.AttachAssistantFile(c.r.Context(), header.Filename, data)
	if err != nil {
		return nil, err
	}
	return application_context.NewAssistantFileView(*file), nil
}

// file answers a file as the assistant gets it. Somebody gave it or a site did, so only
// pictures, which the server encoded, are shown in place.
func (h *assistantHandlers) file(c *assistantCall) (any, error) {
	file, err := c.person.AssistantFile(c.id("file"))
	if err != nil {
		return nil, err
	}
	data, err := c.person.ReadAssistantFile(file.Prepared)
	if err != nil {
		return nil, err
	}
	header := c.w.Header()
	header.Set("Content-Type", file.MediaType)
	header.Set("Content-Length", strconv.Itoa(len(data)))
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	header.Set("Cache-Control", "private, max-age=86400")
	header.Set("Vary", "Cookie")
	if file.Kind != application_context.PluginAgentImage {
		name := file.Name
		if file.Kind == application_context.PluginAgentText && !strings.Contains(name, ".") {
			name += ".txt"
		}
		header.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	}
	_, _ = c.w.Write(data)
	return nil, errAssistantAnswered
}

func (h *assistantHandlers) detach(c *assistantCall) (any, error) {
	return nil, c.person.DetachAssistantFile(c.id("file"))
}

type assistantChatRow struct {
	ID         uint      `json:"id"`
	Title      string    `json:"title"`
	LastUsedAt time.Time `json:"lastUsedAt"`
	Running    bool      `json:"running"`
}

func (h *assistantHandlers) chats(c *assistantCall) (any, error) {
	chats, err := c.person.AssistantChats()
	if err != nil {
		return nil, err
	}
	rows := make([]assistantChatRow, len(chats))
	for i, chat := range chats {
		rows[i] = assistantChatRow{chat.ID, chat.Title, chat.LastUsedAt, chat.TurnState == models.AssistantTurnRunning}
	}
	return rows, nil
}

// chat answers a whole chat. Its revision is taken first: what changes while it is read
// makes the page read it again.
func (h *assistantHandlers) chat(c *assistantCall) (any, error) {
	id := c.id("id")
	if _, err := c.person.AssistantChat(id); err != nil {
		return nil, err
	}
	revision := h.assistants.Progress(c.r.Context(), id, 0, 0).Stored
	view, err := c.person.AssistantView(id, assistantHTML)
	if err != nil {
		return nil, err
	}
	view.Revision = revision
	return view, nil
}

func (h *assistantHandlers) deleteChat(c *assistantCall) (any, error) {
	return nil, h.assistants.Delete(c.person, c.id("id"))
}

type assistantUpdate struct {
	Revision uint64 `json:"revision"`
	// Stored is the revision of the chat. When it is another one than the page has, the
	// page reads the chat again.
	Stored  uint64 `json:"stored"`
	Running bool   `json:"running"`
	// HTML is the answer that is being written, Steps what was done for it.
	HTML  string   `json:"html,omitempty"`
	Steps []string `json:"steps,omitempty"`
}

func (h *assistantHandlers) updates(c *assistantCall) (any, error) {
	id := c.id("id")
	after, err := strconv.ParseUint("0"+c.r.URL.Query().Get("after"), 10, 64)
	if err != nil {
		return nil, assistantBadRequest("The page's request cannot be read.")
	}
	if _, err := c.person.AssistantChat(id); err != nil {
		return nil, err
	}
	p := h.assistants.Progress(c.r.Context(), id, after, assistantWait)
	update := assistantUpdate{Revision: p.Revision, Stored: p.Stored, Running: p.Running, Steps: p.Steps}
	if p.Text != "" {
		update.HTML = assistantHTML(p.Text)
	}
	return update, nil
}

func (h *assistantHandlers) stop(c *assistantCall) (any, error) {
	if _, err := c.person.AssistantChat(c.id("id")); err != nil {
		return nil, err
	}
	h.assistants.Stop(c.id("id"))
	return nil, nil
}

func (h *assistantHandlers) goOn(c *assistantCall) (any, error) {
	return nil, h.assistants.Continue(c.person, h.session(c), c.id("id"))
}

func (h *assistantHandlers) save(c *assistantCall) (any, error) {
	var in application_context.AssistantSave
	if err := c.read(&in); err != nil {
		return nil, err
	}
	item, err := c.person.SaveAssistantAnswer(c.id("id"), in)
	if err != nil {
		return nil, err
	}
	return item, nil
}

func (h *assistantHandlers) decide(c *assistantCall) (any, error) {
	var in application_context.AssistantDecision
	if err := c.read(&in); err != nil {
		return nil, err
	}
	return nil, h.assistants.Decide(c.person, h.session(c), c.id("id"), c.id("request"), in)
}

func (h *assistantHandlers) removeAccess(c *assistantCall) (any, error) {
	err := c.person.RemoveAssistantAccess(c.id("id"), c.id("access"))
	if err == nil {
		h.assistants.Changed(c.id("id"))
	}
	return nil, err
}

func (h *assistantHandlers) forgetDomain(c *assistantCall) (any, error) {
	err := c.person.ForgetAssistantDomain(c.id("id"), mux.Vars(c.r)["domain"])
	if err == nil {
		h.assistants.Changed(c.id("id"))
	}
	return nil, err
}
