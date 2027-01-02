package application_context

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"path"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"mahresources/models"
	"mahresources/plugin_system"
)

// PluginAgents carries requests of plugins to an AI provider. A plugin's Lua only
// describes a request; Send is the one place that calls a provider, and it wants a
// token that nothing but the review window hands out
// (docs/plans/2026-12-30-plugin-agent.md).
type PluginAgents struct {
	base  *MahresourcesContext
	store *pluginAgentStore

	prepares, sends *MRQLGenerationRateLimiter

	lifetime context.Context
	end      context.CancelCauseFunc
	calls    sync.WaitGroup

	// silence is how long a call goes on while its page does not ask about it, and
	// slotWait how long it waits for one of the process-wide provider slots.
	silence, slotWait time.Duration
}

const (
	pluginAgentMaxTextRunes   = 200_000
	pluginAgentMaxResultBytes = 1 << 20
	pluginAgentMaxNameRunes   = 200
	pluginAgentAnswerTool     = "answer"
	pluginAgentProtocolError  = "The request is not in a state for this."
)

func newPluginAgents(base *MahresourcesContext) *PluginAgents {
	lifetime, end := context.WithCancelCause(context.Background())
	return &PluginAgents{
		base: base, store: newPluginAgentStore(),
		prepares: NewMRQLGenerationRateLimiter(30, time.Minute), sends: NewMRQLGenerationRateLimiter(10, time.Minute),
		lifetime: lifetime, end: end, silence: 2 * time.Minute, slotWait: time.Minute,
	}
}

// Close ends every running call and waits until they are gone.
func (s *PluginAgents) Close() {
	s.store.mu.Lock()
	s.end(errPluginAgentShutdown)
	if s.store.sweeper != nil {
		s.store.sweeper.Stop()
	}
	s.store.mu.Unlock()
	s.calls.Wait()
}

func (s *PluginAgents) destinations() []aiDestination {
	if s.base.settings == nil {
		return nil
	}
	return s.base.aiGeneration().destinations(aiPluginFeature)
}

func (s *PluginAgents) logLimit(logger *Logger, plugin, task, limit string) {
	logger.Warning(models.LogActionPlugin, "plugin", nil, plugin, "A request to an AI was refused by a limit",
		map[string]any{"task": task, "limit": limit})
}

// PluginAgentUpload is one uploaded file.
type PluginAgentUpload struct {
	Field, Name string
	Data        []byte
}

// PluginAgentPrepare is what the page asks for.
type PluginAgentPrepare struct {
	Owner        PluginAgentOwner
	Plugin, Task string
	Params       map[string]any
	ParamsSize   int64 // as JSON
	Uploads      []PluginAgentUpload
	Resources    []uint
	Entity       *plugin_system.AgentEntity
	Conversation string
	Principal    map[string]any
	PlainHTTP    bool
	Log          *Logger
}

var errPluginAgentConversationGone = &PluginAgentProblem{Code: PluginAgentExpired,
	Message: "This conversation is no longer kept. Start again from the beginning."}

func pluginAgentUnavailable() error {
	return &PluginAgentProblem{Code: PluginAgentNotAvailable, Message: "This plugin cannot ask an AI at the moment. Reload the page."}
}

// Prepare runs the task's prepare function and keeps the request it describes. It
// calls no provider. ctx is the request's, scoped the person's own view of the
// library.
func (s *PluginAgents) Prepare(ctx context.Context, scoped *MahresourcesContext, in PluginAgentPrepare) (string, error) {
	if !s.prepares.Allow(in.Owner.Account, s.store.now()) {
		s.logLimit(in.Log, in.Plugin, in.Task, "requests per minute")
		return "", &PluginAgentProblem{Code: PluginAgentLimited, Message: "That was too many requests in a minute. Wait a moment and try again."}
	}
	pm := s.base.PluginManager()
	if pm == nil {
		return "", pluginAgentUnavailable()
	}
	info, ok := pm.AgentTask(in.Plugin, in.Task)
	if !ok {
		log.Printf("plugin agent: a page asked for the task %q of plugin %q, which no running plugin has registered", in.Task, in.Plugin)
		return "", pluginAgentUnavailable()
	}
	all := s.destinations()
	if len(all) == 0 {
		return "", &PluginAgentProblem{Code: PluginAgentNotAvailable, Message: "No AI is set up for plugins. An administrator can choose a provider in the settings."}
	}

	r := &pluginAgentRequest{
		id: newPluginAgentID(), owner: in.Owner, info: info, pluginName: s.pluginName(in.Plugin),
		params: in.Params, paramsSize: in.ParamsSize, entity: in.Entity, plainHTTP: in.PlainHTTP, conversationID: newPluginAgentID(),
	}
	call := plugin_system.AgentCall{
		Plugin: in.Plugin, Task: in.Task, Generation: info.Generation, Params: in.Params,
		Entity: in.Entity, Principal: in.Principal,
	}
	if in.Conversation != "" {
		s.store.mu.Lock()
		c := s.store.conversationLocked(in.Owner, in.Plugin, in.Task, in.Conversation)
		if c == nil || c.generation != info.Generation || len(c.turns) >= pluginAgentMaxAnswers {
			s.store.mu.Unlock()
			return "", errPluginAgentConversationGone
		}
		c.lastUsed = s.store.now()
		r.conversation, r.conversationID, r.turnsBefore, r.entity = c, c.id, len(c.turns), c.entity
		call.FollowUp, call.Previous, call.State, call.Entity = true, c.previous, c.state, c.entity
		s.store.mu.Unlock()
	}
	call.Conversation = r.conversationID

	if err := s.readAttachments(ctx, scoped, info, in, r); err != nil {
		return "", err
	}
	call.Files, call.Resources = r.luaFiles()

	asked, err := pm.PrepareAgentTask(ctx, call)
	if err != nil {
		return "", s.taskProblem(ctx, r, err, "prepare")
	}
	if err := r.take(asked); err != nil {
		return "", err
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	s.store.mu.Lock()
	// Under the lock, since another request may add to the conversation meanwhile.
	if fitting, _ := r.fitting(all); len(fitting) == 0 {
		defer s.store.mu.Unlock()
		return "", r.noneFits(all)
	}
	r.set(pluginAgentReady, s.store.now())
	err = s.store.addLocked(r)
	s.store.mu.Unlock()
	if err != nil {
		s.logLimit(in.Log, in.Plugin, in.Task, "memory or open requests")
		return "", err
	}
	return r.id, nil
}

func (s *PluginAgents) pluginName(name string) string {
	if label := s.base.PluginManager().PluginLabel(name); label != "" {
		return label
	}
	return name
}

// taskProblem turns a failure of the plugin's Lua into what the person is told. The
// author reads the rest in the log, where plugin_system wrote it.
func (s *PluginAgents) taskProblem(ctx context.Context, r *pluginAgentRequest, err error, stage string) error {
	var refusal *plugin_system.AgentRefusal
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.As(err, &refusal):
		return &PluginAgentProblem{Code: PluginAgentRefused, Message: refusal.Message}
	case errors.Is(err, plugin_system.ErrAgentTaskGone):
		return &PluginAgentProblem{Code: PluginAgentNotAvailable, Message: fmt.Sprintf("%s was updated or switched off in the meantime. Start again.", r.pluginName)}
	case stage == "prepare":
		return &PluginAgentProblem{Code: PluginAgentAuthorError, Message: fmt.Sprintf("%s could not prepare this. The server's log says why.", r.pluginName)}
	}
	return &PluginAgentProblem{Code: PluginAgentAuthorError, Message: fmt.Sprintf("%s could not use the answer. The server's log says why.", r.pluginName)}
}

var pluginAgentKindNames = map[string][2]string{
	PluginAgentImage: {"a picture", "pictures"}, PluginAgentPDF: {"a PDF", "PDFs"}, PluginAgentText: {"a text", "texts"},
}

func (s *PluginAgents) readAttachments(ctx context.Context, scoped *MahresourcesContext, info plugin_system.AgentTaskInfo, in PluginAgentPrepare, r *pluginAgentRequest) error {
	count := len(in.Uploads) + len(in.Resources)
	most := min(info.MaxFiles, pluginAgentMaxFiles)
	switch {
	case count > 0 && most == 0:
		return pluginAgentRefusal("This takes no files.")
	case count > most && most == 1:
		return pluginAgentRefusal("This takes one file, and there are %d.", count)
	case count > most:
		return pluginAgentRefusal("This takes at most %d files, and there are %d.", most, count)
	}
	var total int64
	accept := func(file *PluginAgentFile, err error) error {
		if err != nil {
			return err
		}
		if !slices.Contains(info.Accept, file.Kind) {
			var kinds []string
			for _, kind := range info.Accept {
				kinds = append(kinds, pluginAgentKindNames[kind][1])
			}
			return pluginAgentRefusal("%q is %s. This takes %s only.", file.Name, pluginAgentKindNames[file.Kind][0], strings.Join(kinds, " and "))
		}
		total += int64(len(file.Data) + len(file.Text))
		if total > pluginAgentMaxUploadBytes {
			return &PluginAgentProblem{Code: PluginAgentTooLarge, Message: fmt.Sprintf("Together the files are larger than %d MB.", pluginAgentMaxUploadBytes>>20)}
		}
		return nil
	}
	for _, upload := range in.Uploads {
		file, err := PreparePluginAgentFile(ctx, upload.Field, pluginAgentFileName(upload.Name), upload.Data)
		if err := accept(file, err); err != nil {
			return err
		}
		r.files = append(r.files, file)
	}
	seen := map[uint]bool{}
	for _, id := range in.Resources {
		if seen[id] {
			continue
		}
		seen[id] = true
		file, err := s.readResource(ctx, scoped, info, id)
		if err := accept(file, err); err != nil {
			return err
		}
		r.resources = append(r.resources, file)
	}
	return nil
}

// readResource reads one resource as the person who asked.
func (s *PluginAgents) readResource(ctx context.Context, scoped *MahresourcesContext, info plugin_system.AgentTaskInfo, id uint) (*PluginAgentFile, error) {
	if !info.HasDBRead {
		log.Printf("plugin agent: %s/%s was given a resource and has no db:read", info.Plugin, info.ID)
		return nil, &PluginAgentProblem{Code: PluginAgentAuthorError, Message: "This plugin may not read the library, so it cannot take a file from there."}
	}
	return scoped.prepareResourceFile(ctx, id)
}

// prepareResourceFile reads what ctx sees of a resource's file into what may go to a
// provider, and never a file of the server's private storage.
func (ctx *MahresourcesContext) prepareResourceFile(parent context.Context, id uint) (*PluginAgentFile, error) {
	missing := pluginAgentRefusal("There is no such file in the library, or you may not see it.")
	resource, err := ctx.GetResourceByID(id)
	if err != nil || ctx.StoredLocationIsPrivate(resource.StorageLocation, resource.Location) {
		return nil, missing
	}
	name := pluginAgentName(resource.Name)
	fs, err := ctx.GetFsForStorageLocation(resource.StorageLocation)
	if err != nil {
		return nil, pluginAgentRefusal("The storage that holds %q cannot be reached.", name)
	}
	f, err := fs.Open(resource.GetCleanLocation())
	if err != nil {
		return nil, pluginAgentRefusal("The file of %q cannot be read.", name)
	}
	defer f.Close()
	tooLarge := &PluginAgentProblem{Code: PluginAgentTooLarge, Message: fmt.Sprintf("%q is larger than %d MB.", name, pluginAgentMaxUploadBytes>>20)}
	if stat, err := f.Stat(); err != nil || stat.Size() > pluginAgentMaxUploadBytes {
		return nil, tooLarge
	}
	data, err := io.ReadAll(io.LimitReader(f, pluginAgentMaxUploadBytes+1))
	if err != nil {
		return nil, pluginAgentRefusal("The file of %q cannot be read.", name)
	}
	if len(data) > pluginAgentMaxUploadBytes {
		return nil, tooLarge
	}
	file, err := PreparePluginAgentFile(parent, "", name, data)
	if err != nil {
		return nil, err
	}
	file.ResourceID, file.ContentType = id, resource.ContentType
	if resource.OwnerId != nil {
		var owner models.Group
		if ctx.db.Select("id", "name").Where("id = ?", *resource.OwnerId).Limit(1).Find(&owner).Error == nil {
			file.Owner = owner.Name
		}
	}
	return file, nil
}

// pluginAgentFileName is pluginAgentName for a file, of which some browsers send the path.
func pluginAgentFileName(name string) string {
	return pluginAgentName(path.Base(strings.ReplaceAll(name, `\`, "/")))
}

// pluginAgentName makes a name fit for one line. What cannot be seen stays in it, and
// the window shows it as codes.
func pluginAgentName(name string) string {
	name = strings.TrimSpace(strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || c == '\u2028' || c == '\u2029' {
			return ' '
		}
		return c
	}, strings.ToValidUTF8(name, "")))
	if runes := []rune(name); len(runes) > pluginAgentMaxNameRunes {
		name = string(runes[:pluginAgentMaxNameRunes]) + "…"
	}
	if name == "" || name == "." || name == "/" {
		return "file"
	}
	return name
}

func (r *pluginAgentRequest) luaFiles() ([]plugin_system.AgentFile, []plugin_system.AgentResource) {
	files := make([]plugin_system.AgentFile, 0, len(r.files))
	for _, f := range r.files {
		files = append(files, plugin_system.AgentFile{Field: f.Field, Name: f.Name, Kind: f.Kind, Size: f.Size, Width: f.Width, Height: f.Height, Text: f.Text})
	}
	resources := make([]plugin_system.AgentResource, 0, len(r.resources))
	for _, f := range r.resources {
		resources = append(resources, plugin_system.AgentResource{ID: f.ResourceID, Name: f.Name, ContentType: f.ContentType})
	}
	return files, resources
}

// take makes the request's next message of what the plugin described.
func (r *pluginAgentRequest) take(asked *plugin_system.AgentRequest) error {
	if r.conversation == nil {
		r.instructions, r.schema = asked.Instructions, asked.Schema
	} else {
		r.instructions, r.schema = r.conversation.instructions, r.conversation.schema
	}
	attached := slices.Concat(r.files, r.resources)
	used := map[*PluginAgentFile]bool{}
	var message []pluginAgentPart
	runes, says := 0, false
	add := func(number int) {
		file := attached[number]
		used[file], says = true, true
		runes += utf8.RuneCountInString(file.Text)
		message = append(message, pluginAgentPart{file: file, number: number + 1})
	}
	for _, part := range asked.Parts {
		switch part.Kind {
		case "text", "material":
			if part.Text == "" {
				continue
			}
			runes += utf8.RuneCountInString(part.Text)
			says = says || strings.TrimSpace(part.Text) != ""
			message = append(message, pluginAgentPart{text: strings.ToValidUTF8(part.Text, "\ufffd"), material: part.Kind == "material", name: pluginAgentName(part.Name)})
		case "attached":
			for i := range attached {
				add(i)
			}
		case "file":
			if part.File < 1 || part.File > len(r.files) {
				return r.missingPart(fmt.Sprintf("file %d", part.File))
			}
			add(part.File - 1)
		case "resource":
			at := slices.IndexFunc(r.resources, func(f *PluginAgentFile) bool { return f.ResourceID == part.Resource })
			if at < 0 {
				return r.missingPart(fmt.Sprintf("resource %d", part.Resource))
			}
			add(len(r.files) + at)
		default:
			return r.missingPart(part.Kind)
		}
	}
	if !says {
		return pluginAgentRefusal("There is nothing to send yet. Add a file or some text.")
	}
	if runes > pluginAgentMaxTextRunes {
		return &PluginAgentProblem{Code: PluginAgentTooLarge, Message: fmt.Sprintf("This is %d characters of text; at most %d can be sent at once.", runes, pluginAgentMaxTextRunes)}
	}
	r.message, r.luaState, r.notSent = message, asked.State, nil
	for _, file := range attached {
		if !used[file] {
			r.notSent = append(r.notSent, file.Name)
		}
	}
	r.code = r.newCode()
	r.size = partsSize(message) + r.paramsSize
	for _, file := range attached {
		if !used[file] {
			r.size += int64(len(file.Data) + len(file.Text))
		}
	}
	return nil
}

func (r *pluginAgentRequest) missingPart(what string) error {
	log.Printf("plugin agent: %s/%s names %s, which is not there", r.info.Plugin, r.info.ID, what)
	return &PluginAgentProblem{Code: PluginAgentAuthorError, Message: fmt.Sprintf("%s could not prepare this. The server's log says why.", r.pluginName)}
}

// newCode is the mark of this message's own lines, which its material does not hold.
func (r *pluginAgentRequest) newCode() string {
	for {
		code := newPluginAgentID()[:10]
		if !slices.ContainsFunc(r.message, func(p pluginAgentPart) bool {
			return strings.Contains(p.text, code) || p.file != nil && strings.Contains(p.file.Text, code)
		}) {
			return code
		}
	}
}

// fitting are the destinations that read everything this request sends, and the
// names of the others with the reason. A follow-up has the one of its conversation.
func (r *pluginAgentRequest) fitting(all []aiDestination) (fitting []aiDestination, others []string) {
	images, pdfs := r.sends(PluginAgentImage), r.sends(PluginAgentPDF)
	for _, d := range all {
		if r.conversation != nil && d.Provider != r.conversation.provider {
			continue
		}
		switch {
		case images && !d.Images:
			others = append(others, d.Label+", which reads no pictures")
		case pdfs && !d.PDF:
			others = append(others, d.Label+", which reads no PDF")
		default:
			fitting = append(fitting, d)
		}
	}
	return fitting, others
}

func (r *pluginAgentRequest) sends(kind string) bool {
	has := func(parts []pluginAgentPart) bool {
		return slices.ContainsFunc(parts, func(p pluginAgentPart) bool { return p.file != nil && p.file.Kind == kind })
	}
	if has(r.message) {
		return true
	}
	return r.conversation != nil && slices.ContainsFunc(r.conversation.turns, func(t pluginAgentTurn) bool { return has(t.message) })
}

func (r *pluginAgentRequest) noneFits(all []aiDestination) error {
	if r.conversation != nil && !slices.ContainsFunc(all, func(d aiDestination) bool { return d.Provider == r.conversation.provider }) {
		return errPluginAgentConversationGone
	}
	what := "PDFs"
	if r.sends(PluginAgentImage) && !slices.ContainsFunc(all, func(d aiDestination) bool { return d.Images }) {
		what = "pictures"
	}
	return &PluginAgentProblem{Code: PluginAgentRefused, Message: fmt.Sprintf("No model that is set up for plugins reads %s. An administrator can change that in the settings.", what)}
}

// State answers how a request stands, and counts as the page asking about it.
func (s *PluginAgents) State(owner PluginAgentOwner, plugin, id string) (state string, seconds int) {
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	r := s.store.findLocked(owner, plugin, id)
	if r == nil {
		return "gone", 0
	}
	return s.stateLocked(r)
}

func (s *PluginAgents) stateLocked(r *pluginAgentRequest) (string, int) {
	if r.call == nil {
		return string(r.state), 0
	}
	now := s.store.now()
	r.call.asked = now
	return string(r.state), int(now.Sub(r.call.started) / time.Second)
}

// Stop ends a running call; the request is ready again.
func (s *PluginAgents) Stop(owner PluginAgentOwner, plugin, id string) string {
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	r := s.store.findLocked(owner, plugin, id)
	if r == nil {
		return "gone"
	}
	s.endCallLocked(r, errPluginAgentStopped)
	return string(r.state)
}

// Discard forgets a request and ends its call. Its conversation stays.
func (s *PluginAgents) Discard(owner PluginAgentOwner, plugin, id string) {
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	if r := s.store.findLocked(owner, plugin, id); r != nil {
		s.endCallLocked(r, errPluginAgentDiscarded)
		delete(s.store.requests, id)
	}
}

// endCallLocked ends a call from outside. The call's own goroutine finds that the
// request is no longer its and leaves it alone.
func (s *PluginAgents) endCallLocked(r *pluginAgentRequest, cause error) {
	if r.call == nil {
		return
	}
	r.call.cancel(cause)
	got := r.call.destination.name() + " may have got it already. Nothing was saved."
	r.call = nil
	r.set(pluginAgentReady, s.store.now())
	switch cause {
	case errPluginAgentNobody:
		r.outcome = "Nobody was here for two minutes, so this was stopped. " + got
	default:
		r.outcome = "This was stopped. " + got
	}
}

// Send takes a token of the review window and starts the call it stands for. It
// answers the state after it: "sending", or "ready" with an outcome in the window.
func (s *PluginAgents) Send(logger *Logger, owner PluginAgentOwner, plugin, id, token string) (string, error) {
	all := s.destinations()
	limited := "" // the task whose limit is to be logged, after the lock is free
	defer func() {
		if limited != "" {
			s.logLimit(logger, plugin, limited, "sends per minute")
		}
	}()
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	r := s.store.findLocked(owner, plugin, id)
	if r == nil {
		return "gone", nil
	}
	if r.state != pluginAgentReady {
		state, _ := s.stateLocked(r)
		return state, nil
	}
	provider := r.consumeLocked(token)
	if provider == "" {
		return string(r.state), nil
	}
	shown := slices.IndexFunc(r.destinations, func(d aiDestination) bool { return d.Provider == provider })
	if shown >= 0 {
		r.chosen = r.destinations[shown]
	}
	now := s.store.now()
	again := func(outcome string) (string, error) {
		r.outcome = outcome
		r.set(pluginAgentReady, now)
		return string(r.state), nil
	}
	if info, ok := s.base.PluginManager().AgentTask(plugin, r.info.ID); !ok || info.Generation != r.info.Generation {
		delete(s.store.requests, id)
		return "", &PluginAgentProblem{Code: PluginAgentNotAvailable, Message: fmt.Sprintf("%s was updated or switched off in the meantime. Start again.", r.pluginName)}
	}
	if r.conversation != nil && len(r.conversation.turns) != r.turnsBefore {
		delete(s.store.requests, id)
		return "", &PluginAgentProblem{Code: PluginAgentExpired, Message: "This conversation went on somewhere else. Start again."}
	}
	current, _ := r.fitting(all)
	at := slices.IndexFunc(current, func(d aiDestination) bool { return d.Provider == provider })
	if at < 0 && r.conversation != nil {
		delete(s.store.requests, id)
		return "", errPluginAgentConversationGone
	}
	if len(current) == 0 {
		return again("The settings changed since this was shown.")
	}
	if at < 0 || shown < 0 || !current[at].same(r.destinations[shown]) {
		return again("The settings changed since this was shown. Look again, then send.")
	}
	if other := s.store.runningLocked(owner.Account); other != nil {
		if !r.stopOther {
			r.stopOther = true
			return again(fmt.Sprintf("Another request of yours is still running: %s, %s, for %d seconds.",
				other.pluginName, other.info.Label, int(now.Sub(other.call.started)/time.Second)))
		}
		s.endCallLocked(other, errPluginAgentStopped)
	}
	if !s.sends.Allow(owner.Account, now) {
		limited = r.info.ID
		return again("That was too many requests in a minute. Wait a moment and send again.")
	}
	if s.lifetime.Err() != nil {
		return again("The server is about to restart. Try again in a minute.")
	}
	conversation, err := s.base.aiGeneration().conversationTo(current[at])
	if err != nil {
		log.Printf("plugin agent: provider %s: %v", provider, err)
		return again("The settings changed since this was shown. Look again, then send.")
	}
	ctx, cancel := context.WithCancelCause(s.lifetime)
	call := &pluginAgentCall{cancel: cancel, started: now, asked: now, destination: current[at]}
	r.call, r.outcome, r.stopOther = call, "", false
	r.set(pluginAgentSending, now)
	job := &pluginAgentJob{
		plugin: plugin, task: r.info.ID, destination: call.destination, provider: conversation,
		request: r.wire(call.destination), schema: r.schema, documents: r.sends(PluginAgentPDF), pictures: r.sends(PluginAgentImage), log: logger,
	}
	s.calls.Add(1)
	go func() {
		defer s.calls.Done()
		defer cancel(nil)
		stopWatch := s.watch(r, call)
		answer, reply, err := s.ask(ctx, job)
		stopWatch()
		s.answered(r, call, answer, reply, err)
	}()
	return string(r.state), nil
}

// watch ends a call whose page has not asked about it for a while, or whose plugin was
// updated or switched off.
func (s *PluginAgents) watch(r *pluginAgentRequest, call *pluginAgentCall) (stop func()) {
	done, silence := make(chan struct{}), s.silence
	go func() {
		tick := time.NewTicker(max(silence/40, time.Millisecond))
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				s.store.mu.Lock()
				info, there := s.base.PluginManager().AgentTask(r.info.Plugin, r.info.ID)
				switch {
				case r.call != call:
				case s.store.now().Sub(call.asked) > silence:
					s.endCallLocked(r, errPluginAgentNobody)
				case !there || info.Generation != r.info.Generation:
					s.endCallLocked(r, errPluginAgentStopped)
				}
				s.store.mu.Unlock()
			}
		}
	}()
	return func() { close(done) }
}

// answered puts the end of a call into its request, unless somebody ended it first.
func (s *PluginAgents) answered(r *pluginAgentRequest, call *pluginAgentCall, answer string, reply any, err error) {
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	if r.call != call {
		return
	}
	now := s.store.now()
	r.call = nil
	if err != nil {
		r.outcome = err.Error()
		r.set(pluginAgentReady, now)
		return
	}
	c := r.conversation
	if c == nil {
		c = &pluginAgentConversation{
			id: r.conversationID, owner: r.owner, plugin: r.info.Plugin, task: r.info.ID, generation: r.info.Generation,
			provider: call.destination.Provider, instructions: r.instructions, schema: r.schema, entity: r.entity,
		}
		r.conversation = c
		s.store.conversations[c.id] = c
	}
	c.turns = append(c.turns, pluginAgentTurn{message: r.message, code: r.code, answer: answer})
	c.previous, c.state, c.lastUsed = reply, r.luaState, now
	c.size += partsSize(r.message) + int64(len(answer))
	r.size = max(0, r.size-partsSize(r.message)) // its message is the conversation's now
	r.reply, r.doneFailed, r.outcome = reply, false, ""
	r.set(pluginAgentAnswered, now)
	s.store.sweepLocked()
}

// PluginAgentFinished is the answer to Finish: a result, or one of the flags.
type PluginAgentFinished struct {
	Result       json.RawMessage
	Conversation string
	Next         bool
	Failed       bool
	Gone         bool
	// Message says why it is gone.
	Message string
}

// Finish runs the task's done function on the answer that is kept, as the person who
// asked. It calls no provider, and once it has worked it only repeats the result.
func (s *PluginAgents) Finish(ctx context.Context, owner PluginAgentOwner, plugin, id string, principal map[string]any) (*PluginAgentFinished, error) {
	for {
		s.store.mu.Lock()
		r := s.store.findLocked(owner, plugin, id)
		if r == nil {
			s.store.mu.Unlock()
			return &PluginAgentFinished{Gone: true}, nil
		}
		switch {
		case r.state == pluginAgentFinished:
			defer s.store.mu.Unlock()
			return &PluginAgentFinished{Result: r.result, Conversation: r.conversationID}, nil
		case r.state != pluginAgentAnswered && r.hasNext:
			s.store.mu.Unlock()
			return &PluginAgentFinished{Next: true}, nil
		case r.state != pluginAgentAnswered:
			s.store.mu.Unlock()
			return nil, &PluginAgentProblem{Code: PluginAgentRefused, Message: pluginAgentProtocolError}
		case r.finishing != nil:
			running := r.finishing
			s.store.mu.Unlock()
			select {
			case <-running:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		r.finishing = make(chan struct{})
		call := plugin_system.AgentCall{
			Plugin: plugin, Task: r.info.ID, Generation: r.info.Generation, Params: r.params, Entity: r.entity,
			Principal: principal, Conversation: r.conversationID, State: r.luaState, Reply: r.reply,
		}
		call.Files, call.Resources = r.luaFiles()
		s.store.mu.Unlock()

		outcome, err := s.base.PluginManager().FinishAgentTask(ctx, call)

		s.store.mu.Lock()
		defer s.store.mu.Unlock()
		close(r.finishing)
		r.finishing = nil
		return s.finishedLocked(ctx, r, outcome, err)
	}
}

func (s *PluginAgents) finishedLocked(ctx context.Context, r *pluginAgentRequest, outcome *plugin_system.AgentOutcome, err error) (*PluginAgentFinished, error) {
	now := s.store.now()
	failed := func(err error) (*PluginAgentFinished, error) {
		r.doneFailed, r.outcome = true, err.Error()
		r.set(pluginAgentAnswered, now)
		return &PluginAgentFinished{Failed: true}, nil
	}
	if errors.Is(err, plugin_system.ErrAgentTaskGone) {
		delete(s.store.requests, r.id)
		return &PluginAgentFinished{Gone: true, Message: s.taskProblem(ctx, r, err, "done").Error()}, nil
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err() // the page went away; it may ask again
		}
		return failed(s.taskProblem(ctx, r, err, "done"))
	}
	if outcome.Ask == nil {
		result, err := json.Marshal(outcome.Result)
		if err != nil || len(result) > pluginAgentMaxResultBytes {
			log.Printf("plugin agent: %s/%s: the result of done is over 1 MB or not JSON", r.info.Plugin, r.info.ID)
			return failed(s.taskProblem(ctx, r, errors.New("result"), "done"))
		}
		r.result, r.files, r.resources, r.message, r.size = result, nil, nil, nil, int64(len(result))
		r.set(pluginAgentFinished, now)
		return &PluginAgentFinished{Result: result, Conversation: r.conversationID}, nil
	}
	if len(r.conversation.turns) >= pluginAgentMaxAnswers {
		return failed(fmt.Errorf("%s wants to ask once more, and this conversation has had its %d messages", r.pluginName, pluginAgentMaxAnswers))
	}
	if err := r.take(outcome.Ask); err != nil {
		return failed(err)
	}
	if fitting, _ := r.fitting(s.destinations()); len(fitting) == 0 {
		delete(s.store.requests, r.id)
		return &PluginAgentFinished{Gone: true, Message: errPluginAgentConversationGone.Message}, nil
	}
	r.turnsBefore, r.hasNext = len(r.conversation.turns), true
	r.reply, r.doneFailed, r.outcome, r.tokens = nil, false, "", nil
	r.set(pluginAgentReady, now)
	return &PluginAgentFinished{Next: true}, nil
}
