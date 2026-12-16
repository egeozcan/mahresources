package application_context

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"mahresources/auth"
	"mahresources/download_queue"
	"mahresources/jobs"
	"mahresources/models"
	"mahresources/plugin_system"
)

// This file is the plugin-action Kind adapter: the durable Job every
// user-visible piece of plugin background work becomes.
//
// One Kind covers three subtypes, because they share everything that matters to
// the control plane — one executor (a Lua callback in this process), one
// ownership rule, one reason they can never be redispatched — and differ only in
// what started them and what a reader is shown. The subtype is a sanitized field
// of the summary, deliberately not a second Kind: three Kinds would be three
// registrations, three visibility rules and three reconciliations for one
// executor, and a reviewer reading any of them would have to read all three to
// know what happens to a plugin job.
//
//	 registered-action   an async mah.action a person ran, through the API or the page
//	 scheduled-occurrence  one occurrence of a mah.schedule, materialized when its row was claimed
//	 closure-start-job   a closure-backed mah.start_job, whose Lua function died with its process
//
// Two properties separate this Kind from the queue-backed ones:
//
//   - **Its work is not restorable, and it says so.** A closure's *lua.LFunction
//     belongs to one *lua.LState in one process, and a registered action is
//     arbitrary Lua the host cannot claim is idempotent. Nothing here may be
//     redispatched after its runtime is gone: the Kind declares itself
//     non-restorable, and its reconciliation interrupts a Job only when the
//     process that owned the callback is *proved* gone. An expired lease proves
//     nothing, so work whose runtime cannot be inspected stays blocked — visible
//     and resolved by a person — rather than being run a second time by a
//     process that cannot know what the first one did.
//
//   - **Its lifecycle is owned here, not by plugin_system.** The plugin manager
//     keeps its per-plugin lanes, its job slots, its VM lock and its in-memory
//     ActionJob projection for the compatibility window; identity, state,
//     progress, outcomes and fencing are the control plane's, and the manager
//     asks for the claim and reports through the HostAdmission and HostJobSink
//     seams in plugin_system.
//
// The commands are deliberately narrow. A Retry of an unsuccessful registered
// action is offered because the design's matrix offers it and because the input
// is replayable — the plugin, the action, the entity and the params are all
// re-validated against *current* policy before a successor Job exists, which is
// what makes a Retry an authorization decision rather than a replay of one. A
// Cancel is offered for every Job whose handler has not started, because none of
// it has run; for a running handler only where its registration declares that it
// may be stopped partway (cancel = true), because stopping it ends the Lua call
// between two instructions and whatever it did before stays done. A closure-backed
// Job offers no Retry: its input cannot be replayed at all.

const (
	// JobKindPluginAction is every plugin background execution a person can see:
	// a registered async action, one scheduled occurrence, and a closure-backed
	// mah.start_job.
	JobKindPluginAction = "plugin-action"
	// jobPluginActionKindVersion is the version of this Kind's input semantics.
	jobPluginActionKindVersion = 1

	// PluginActionHandleNamespace is the legacy id space these Jobs answer in:
	// the short id the jobs panel renders and GET /v1/jobs/action/job resolves.
	// One namespace for all three subtypes, because it is one id space — the ids
	// are all minted by this Kind and a handle from it must never resolve as one
	// of another Kind's.
	PluginActionHandleNamespace = "plugin-action"
)

// Subtypes. They are stored in the input and copied into the sanitized summary,
// and they are what tells the adapter which executor to reach for.
const (
	pluginActionSubtypeRegistered = "registered-action"
	pluginActionSubtypeScheduled  = "scheduled-occurrence"
	pluginActionSubtypeClosure    = "closure-start-job"
)

// pluginActionPhasePartial is the Job phase a plugin action's successful
// completion records when its handler's result carries `continue = true`: the
// handler did its budgeted share and left the rest for another run. It is what
// the continuation advertisement reads — a Job is offered Continue only when its
// Kind (this adapter) says the work was left unfinished, never from state alone,
// because a succeeded plugin action is the normal outcome and only the plugin
// knows whether it exhausted its work. It is the host's jobs.PhasePartial, so
// the list's "partially completed" filter and label read it too.
const pluginActionPhasePartial = jobs.PhasePartial

// pluginActionResultContinueKey is the reserved result-table key a handler sets
// to true to have its successful completion recorded as partial. It is read from
// the raw result before redaction (a boolean could otherwise collide with a
// boolean parameter value) and is not itself a substitute for the declaration:
// the action must still declare retry = true, since a continuation re-runs the
// same handler with the same input.
const pluginActionResultContinueKey = "continue"

// Bounds on what a plugin's own reports may write. Progress and failure text
// arrive from Lua, so they are truncated here rather than refused: refusing would
// turn a chatty plugin into a failing Job, and the control plane's own ceilings
// are what the truncation respects.
const (
	// maxPluginActionResultBytes bounds the result table published as an output.
	// A plugin that returns a document is offering it to whoever opens the Job;
	// one that returns something larger than this is not, and the Job still
	// succeeds — the output is optional by construction, so a result nobody can
	// store must not fail the work that produced it.
	maxPluginActionResultBytes = 6 << 10
	// pluginActionFailureCode is the failure a plugin reported itself, through
	// mah.job_fail or mah.abort; pluginActionErrorCode a handler that raised a Lua
	// error; pluginActionTimeoutCode a handler that ran out of time. The code is
	// what a reader groups on and the class says whose failure it was. The message
	// is the plugin's own reason (see pluginActionFailure).
	pluginActionFailureCode = "plugin-action-failed"
	pluginActionErrorCode   = "plugin-handler-error"
	pluginActionTimeoutCode = "plugin-handler-timeout"
	// pluginActionFailureMessage stands in for a reason the plugin left empty.
	pluginActionFailureMessage = "the plugin's handler failed"
	// pluginActionRedactionMarker replaces any value of the Job's own parameters
	// that a plugin puts into a message the host persists.
	pluginActionRedactionMarker = "[redacted]"
	// pluginActionWaitPollInterval is how often a dispatched execution looks at its
	// Job while waiting for the plugin manager's report.
	pluginActionWaitPollInterval = 25 * time.Millisecond
	// pluginActionNotStartedEvent is the terminal event of a Job withdrawn before
	// its handler was entered.
	pluginActionNotStartedEvent = "not-started"
)

// pluginActionJobInput is what a plugin-action Job is accepted with.
//
// It is the encrypted envelope's payload, so params travel in it — they are the
// plugin's own values, they may be sensitive, and the design is explicit that
// replay input is never returned by an ordinary Job API. The sanitized *summary*
// carries none of them.
type pluginActionJobInput struct {
	Subtype    string         `json:"subtype"`
	Plugin     string         `json:"plugin"`
	Action     string         `json:"action,omitempty"`
	ScheduleID string         `json:"scheduleId,omitempty"`
	Label      string         `json:"label,omitempty"`
	EntityID   uint           `json:"entityId,omitempty"`
	EntityType string         `json:"entityType,omitempty"`
	Params     map[string]any `json:"params,omitempty"`
	// Fingerprint is the registration fingerprint the submitter validated
	// against. Dispatch re-derives it and refuses when it differs, which is what
	// stops a disable/edit/re-enable between the request and the run from
	// executing a handler whose filters the caller's entities were never checked
	// against.
	Fingerprint string `json:"fingerprint,omitempty"`
	// Overlap is the schedule row's overlap policy for a scheduled occurrence.
	// It rides in the input because it is a property of *this dispatch*: "skip"
	// means the occurrence holds its row for the whole run, "allow" means the row
	// was advanced before it started.
	Overlap string `json:"overlap,omitempty"`
	// Runtime names the process that owns the callback, when the subtype is one
	// whose work cannot be restored. It is what reconciliation reads instead of
	// guessing from a lease, from the Job's OriginRuntime, where acceptance copies
	// it: a closure's input is never sealed, and the identity names the host, its
	// boot session and a pid, which no summary a viewer reads may carry.
	Runtime string `json:"runtime,omitempty"`
	// Cancellable records that the registration this Job was accepted against
	// declares that its handler may be stopped partway (cancel = true). It is the
	// one answer every process gives to "may a person stop this running
	// handler": the advertisement, the selector and the executor all read it, so
	// a process running a different plugin.lua cannot authorize stopping a
	// handler whose own registration never allowed it.
	Cancellable bool `json:"cancellable,omitempty"`
	// NoTerminalHook marks a Job whose outcome is not announced to the plugin hook
	// feed, because the work itself came from that feed: an after_job_* handler
	// that starts work must not be handed the completion of the work it started,
	// or every completion would start another Job. It is recorded durably rather
	// than held in memory because the Job outlives the call chain that decided it,
	// and it is inherited down a lineage so the suppression covers descendants
	// too.
	NoTerminalHook bool `json:"noTerminalHook,omitempty"`
}

// pluginActionSummary is the bounded, sanitized, *searchable* view. It carries
// where the work came from and what it acts on — never a param, never a value the
// plugin supplied, and never the runtime identity, which is the deployment's own.
type pluginActionSummary struct {
	Subtype    string `json:"subtype"`
	Plugin     string `json:"plugin"`
	Action     string `json:"action,omitempty"`
	ScheduleID string `json:"scheduleId,omitempty"`
	EntityID   uint   `json:"entityId,omitempty"`
	EntityType string `json:"entityType,omitempty"`
	// Cancellable is the input's own, carried where a Cancel advertisement can
	// read it without opening the sealed envelope.
	Cancellable bool `json:"cancellable,omitempty"`
	// NoTerminalHook is the causal-suppression flag, carried in the readable
	// summary so a child Job can inherit it from its parent without anybody having
	// to open a sealed envelope to find out.
	NoTerminalHook bool `json:"noTerminalHook,omitempty"`
}

// pluginActionJobCodec is this Kind's replay codec: it validates the shape on the
// way in, sanitizes the summary, and refuses a version it does not understand.
func pluginActionJobCodec() jobs.ReplayCodec {
	return jobs.ReplayCodec{
		Sanitize: func(input json.RawMessage) (json.RawMessage, error) {
			decoded, err := pluginActionInputOf(input)
			if err != nil {
				return nil, err
			}
			return json.Marshal(pluginActionSummary{
				Subtype:        decoded.Subtype,
				Plugin:         decoded.Plugin,
				Action:         decoded.Action,
				ScheduleID:     decoded.ScheduleID,
				EntityID:       decoded.EntityID,
				EntityType:     decoded.EntityType,
				Cancellable:    decoded.Cancellable,
				NoTerminalHook: decoded.NoTerminalHook,
			})
		},
		Encode: func(input json.RawMessage) (json.RawMessage, error) {
			if _, err := pluginActionInputOf(input); err != nil {
				return nil, err
			}
			return input, nil
		},
		Decode: func(payload json.RawMessage, version uint) (json.RawMessage, error) {
			if version != jobPluginActionKindVersion {
				return nil, fmt.Errorf("%w: plugin-action v%d input", jobs.ErrReplayCodecUnregistered, version)
			}
			if _, err := pluginActionInputOf(payload); err != nil {
				return nil, err
			}
			return payload, nil
		},
		Migrate: func(payload json.RawMessage, fromVersion, toVersion uint) (json.RawMessage, error) {
			if fromVersion != toVersion {
				return nil, fmt.Errorf("jobs: no plugin-action input migration from v%d to v%d", fromVersion, toVersion)
			}
			return payload, nil
		},
	}
}

// pluginActionInputOf reads and validates one input. Every wrong shape is refused
// by name: an input this release cannot run is a Job nobody may dispatch, and
// letting it through to a zero value would run the wrong executor.
func pluginActionInputOf(input json.RawMessage) (*pluginActionJobInput, error) {
	if len(input) == 0 || !json.Valid(input) {
		return nil, errors.New("a plugin-action Job's input is not valid JSON")
	}
	var decoded pluginActionJobInput
	if err := json.Unmarshal(input, &decoded); err != nil {
		return nil, fmt.Errorf("a plugin-action Job's input is not readable: %w", err)
	}
	switch decoded.Subtype {
	case pluginActionSubtypeRegistered:
		if decoded.Plugin == "" || decoded.Action == "" {
			return nil, errors.New("a registered plugin action names no plugin or action")
		}
	case pluginActionSubtypeScheduled:
		if decoded.Plugin == "" || decoded.ScheduleID == "" {
			return nil, errors.New("a scheduled occurrence names no plugin or schedule")
		}
		if decoded.Overlap != plugin_system.ScheduleOverlapSkip && decoded.Overlap != plugin_system.ScheduleOverlapAllow {
			return nil, fmt.Errorf("a scheduled occurrence carries no overlap policy this release knows: %q", decoded.Overlap)
		}
	case pluginActionSubtypeClosure:
		if decoded.Plugin == "" {
			return nil, errors.New("a closure-backed job names no plugin")
		}
		if _, ok := plugin_system.ParseRuntimeIdentity(decoded.Runtime); !ok {
			return nil, errors.New("a closure-backed job records no originating runtime")
		}
	default:
		return nil, fmt.Errorf("this release runs no plugin-action subtype named %q", decoded.Subtype)
	}
	return &decoded, nil
}

// pluginActionAdapter runs one plugin-action Job.
type pluginActionAdapter struct {
	ctx *MahresourcesContext

	// adoptMu guards adoptAfter, the position AdoptWaiting continues from, so one
	// pass reads a bounded page and a long queue is walked over several ticks.
	adoptMu    sync.Mutex
	adoptAfter jobs.Cursor
}

// Definition declares the Kind non-restorable, and it is the *Kind* that decides
// that rather than the caller: a plugin's Lua callback dies with the process that
// held it, whether it was an action a person ran or a closure a plugin started,
// and no lease expiry can prove otherwise.
func (a *pluginActionAdapter) Definition() jobs.Definition {
	return jobs.Definition{
		Kind:        JobKindPluginAction,
		KindVersion: jobPluginActionKindVersion,
		Restorable:  false,
		Visibility:  jobs.VisibilityOwner,
	}
}

// RuntimeClaimEnabled is false: a plugin-action Job is claimed by the head of its
// plugin's lane in the process that holds it, never by a loop that takes the
// oldest waiting Job whatever its plugin. See job_plugin_action_admission.go.
func (a *pluginActionAdapter) RuntimeClaimEnabled() bool { return false }

// AdoptWaiting hands this process the waiting plugin-action Jobs no execution in
// it holds, on the dispatch loop's cadence. See adoptWaitingPluginActions.
func (a *pluginActionAdapter) AdoptWaiting(runCtx context.Context) {
	if a == nil || a.ctx == nil {
		return
	}
	a.adoptMu.Lock()
	defer a.adoptMu.Unlock()
	a.adoptAfter = a.ctx.adoptWaitingPluginActions(runCtx, a.adoptAfter)
}

// A signature that drifted from the interface would never be called.
var _ jobs.HostTransitionCompletion = (*pluginActionAdapter)(nil)

// AfterHostTransition implements jobs.HostTransitionCompletion. A command the
// host applied to a Job nothing was running (a person's Cancel of queued work)
// ended it without any execution to report the end, so the end is announced
// here, once the transition has committed, from the Job as it was stored.
func (a *pluginActionAdapter) AfterHostTransition(_ context.Context, job jobs.Snapshot, _ string, to jobs.State) {
	if a == nil || a.ctx == nil || !to.Terminal() {
		return
	}
	ended, err := a.ctx.JobService().Get(a.ctx.jobDeps(), jobs.Access{Administrator: true}, job.ID)
	if err != nil {
		log.Printf("warning: could not read plugin job %s to announce its end: %v", job.ID, err)
		return
	}
	a.ctx.announcePluginActionEnd(ended)
}

// Dispatch runs one claimed plugin-action execution.
//
// It does not own the Job's lifecycle: it re-validates the execution against
// current policy and then hands it to the executor, whose reports go through the
// execution's own sink. A refusal here blocks the Job — visible, with a bounded
// reason, on the timeline — rather than failing it, because a disabled plugin or
// a target that has left the caller's subtree is a decision for a person, not an
// error the work produced.
func (a *pluginActionAdapter) Dispatch(ctx context.Context, execution jobs.Execution) error {
	if a.ctx == nil {
		return errors.New("the application context is not available")
	}
	input, err := pluginActionInputOf(execution.Input)
	if err != nil {
		return err
	}
	run, err := a.ctx.runPluginActionExecution(ctx, execution, input)
	if err != nil {
		return err
	}
	if !run.Started {
		// Nothing was entered, so there is nothing to wait for: the Job was
		// blocked, failed or withdrawn by the executor and owns no running state.
		return nil
	}
	if _, err := a.ctx.awaitPluginActionRun(ctx, execution); err != nil {
		return err
	}
	return nil
}

// RunPluginActionAsync is the one door an async plugin action is submitted
// through: the HTTP layer hands it the plugin, the action, the entity and the
// params, and it answers the ids the client and the Job Center use.
//
// The durable Job is accepted before the handler's goroutine exists, so the work
// is durable before anything runs, and it is accepted `queued`: it is claimed only
// when it reaches the head of its plugin's lane (job_plugin_action_admission.go),
// so a plugin with a backlog holds one slot of the deployment's budget rather than
// one per waiting action. Re-validation happens at that claim rather than here, so
// a request and a Retry are checked the same way, and checked when they run.
//
// It returns as soon as the work is queued — an async action exists precisely so a
// person is not held to the VM's schedule — and answers (legacy id, canonical job
// id, error): the legacy id is what the panel and GET /v1/jobs/action/job resolve,
// the canonical id is what the Job Center lists.
func (ctx *MahresourcesContext) RunPluginActionAsync(owner *uint, pluginName, actionID string, entityID uint, params map[string]any, expectFilters string) (string, string, error) {
	pm := ctx.PluginManager()
	if pm == nil {
		return "", "", errors.New("the plugin system is not available")
	}
	service := ctx.JobService()
	if service == nil {
		// No control plane: the in-memory record is the whole lifecycle, exactly
		// as it was before this Kind existed.
		jobID, err := pm.RunActionAsyncForOwner(owner, pluginName, actionID, entityID, params, expectFilters)
		return jobID, "", err
	}

	action, _, err := pm.FindAction(pluginName, actionID)
	if err != nil {
		return "", "", err
	}

	handle := download_queue.NewJobID()
	runtime := plugin_system.CurrentRuntimeIdentity().String()
	// The label is the Job's title, which its owner and every listing read.
	label := pm.RedactPluginSecrets(pluginName, action.Label)
	input, err := json.Marshal(pluginActionJobInput{
		Subtype:     pluginActionSubtypeRegistered,
		Plugin:      pluginName,
		Action:      actionID,
		Label:       truncateTo(label, jobs.MaxTitleBytes),
		EntityID:    entityID,
		EntityType:  action.Entity,
		Params:      params,
		Fingerprint: expectFilters,
		Runtime:     runtime,
		Cancellable: action.Cancellable,
	})
	if err != nil {
		return "", "", err
	}

	title := label
	if title == "" {
		title = pluginName + ": " + actionID
	}
	accepted, err := service.Accept(ctx.jobDeps(), jobs.Acceptance{
		Kind:          JobKindPluginAction,
		KindVersion:   jobPluginActionKindVersion,
		State:         jobs.StateQueued,
		OwnerUserID:   owner,
		ActorUserID:   owner,
		Origin:        "plugin",
		Title:         truncateTo(title, jobs.MaxTitleBytes),
		Replay:        jobs.ReplayInput{Input: input},
		LegacyRefs:    []jobs.LegacyRef{{Namespace: PluginActionHandleNamespace, Handle: handle}},
		OriginRuntime: runtime,
	})
	if err != nil {
		return "", "", err
	}

	decoded, err := pluginActionInputOf(input)
	if err != nil {
		return "", "", err
	}
	if err := ctx.queueRegisteredPluginAction(pm, accepted.ID, handle, owner, decoded); err != nil {
		return "", "", err
	}
	return handle, accepted.ID, nil
}

// queueRegisteredPluginAction hands one waiting registered-action Job to its
// plugin's lane in this process.
//
// A registration that no longer matches what the Job was accepted with is refused
// here, before the Job waits for anything, with the reason the claim would have
// recorded: the Job is blocked, visibly, for a person to decide about. A plugin
// that is merely not loaded in this process is not such a refusal — another
// process may have it — so the Job stays queued unless the deployment has the
// plugin disabled. What the acting principal may do is asked at the claim
// instead, because that is the moment the work runs as it.
func (ctx *MahresourcesContext) queueRegisteredPluginAction(pm *plugin_system.PluginManager, jobID, handle string, owner *uint, input *pluginActionJobInput) error {
	if refusal := ctx.pluginActionRegistrationRefusal(pm, input); refusal != "" {
		if !pm.IsEnabled(input.Plugin) && !ctx.pluginDisabledEverywhere(input.Plugin) {
			log.Printf("warning: plugin job %s stays queued: %s is not loaded in this process", jobID, input.Plugin)
			return nil
		}
		ctx.settlePluginActionWhile(jobID, jobs.StateQueued, func() error {
			return ctx.blockPluginActionJob(jobs.Execution{JobID: jobID}, refusal)
		})
		return nil
	}
	admission := ctx.newPluginActionAdmission(jobID, input, ctx.registeredActionRefusal)
	if _, err := pm.RunActionAsyncForHost(admission.hostJobRef(handle, ""), owner, input.Plugin, input.Action,
		input.EntityID, input.Params, input.Fingerprint); err != nil {
		// This process could not take the Job — its plugin stopped, or the
		// manager is closing, in the instant since the check above. That is a
		// fact about this process, so the Job stays queued: adoption hands it to
		// a process that can run it, or blocks it once the deployment has the
		// plugin disabled.
		log.Printf("warning: plugin job %s stays queued: this process cannot run it now: %v", jobID, err)
	}
	return nil
}

// registeredActionRefusal is a registered action's re-check: the registration,
// and what the acting principal may do, asked again now.
func (ctx *MahresourcesContext) registeredActionRefusal(bounded context.Context, execution jobs.Execution, claimed *pluginActionJobInput) (string, error) {
	current := ctx.PluginManager()
	if current == nil {
		return "plugins-unavailable", nil
	}
	return ctx.pluginActionRefusalWithin(bounded, current, execution, claimed)
}

// pluginActionRun is what running one execution produced, for callers that need
// the outcome rather than only the Job's state — the plugin scheduler, which
// records the schedule row's own history from it.
type pluginActionRun struct {
	// JobID is the durable Job this execution published into.
	JobID string
	// Started reports whether the handler was entered at all. False means the
	// execution gave up before entering it (a busy VM, a full job budget), which
	// is "not this time" rather than a failed run.
	Started bool
	// Failed reports that the handler was entered and ended unsuccessfully.
	Failed bool
	// Cancelled reports that the handler was entered and a person cancelled the
	// run: it neither completed nor failed.
	Cancelled bool
	// Refused is the reason the run's checks refused it before its Job was
	// accepted: the account it runs as may not run it. No Job records it.
	Refused string
	// Message is the bounded message the run produced.
	Message string
}

// runPluginActionExecution is the one executor path for all three subtypes: it
// re-validates, hands the work to the plugin manager, and reports back what the
// manager did with it.
func (ctx *MahresourcesContext) runPluginActionExecution(runCtx context.Context, execution jobs.Execution, input *pluginActionJobInput) (pluginActionRun, error) {
	pm := ctx.PluginManager()
	if pm == nil {
		return pluginActionRun{JobID: execution.JobID}, ctx.blockPluginActionJob(execution, "plugins-unavailable")
	}

	switch input.Subtype {
	case pluginActionSubtypeRegistered:
		return ctx.runRegisteredPluginAction(pm, execution, input)
	case pluginActionSubtypeScheduled:
		return ctx.runScheduledPluginOccurrence(pm, execution, input, ScheduleDispatchWait)
	default:
		// A closure-backed Job reaching dispatch is usually one whose callback is
		// gone: start_job claims its Job before it runs, so a claimed-but-
		// undispatched closure has no Lua function behind it any more. What to do
		// about that is the reconciliation question, and answering it here — by
		// running the work — is exactly the replacement dispatch §3 forbids.
		//
		// One case is not loss: the callback *is* running here, in this process,
		// reporting through the sink start_job handed it. That happens when the
		// dispatch loop claimed the Job in the window between its acceptance and
		// the host's own claim — the work is in flight, so this waits for it
		// instead of blocking a Job that is about to succeed.
		if handle := ctx.pluginActionHandleFor(execution.JobID); handle != "" {
			if running := pm.GetActionJob(handle); running != nil && !actionJobTerminal(running.Status) {
				return ctx.awaitPluginActionRun(runCtx, execution)
			}
		}
		if err := ctx.blockPluginActionJob(execution, "closure-callback-gone"); err != nil {
			return pluginActionRun{JobID: execution.JobID}, err
		}
		return pluginActionRun{JobID: execution.JobID}, nil
	}
}

// runRegisteredPluginAction runs one async action for one entity.
//
// The re-validation is the whole point of this function. Between the request that
// accepted the Job and the moment it runs, a plugin may have been disabled or
// edited, an account's scope may have narrowed, and a role may have been
// revoked — so plugin availability, the registration fingerprint, the params, the
// acting principal's write role, its access to the plugin and its reach over the
// target entity are all asked again, now, for the principal the Job acts as.
func (ctx *MahresourcesContext) runRegisteredPluginAction(pm *plugin_system.PluginManager, execution jobs.Execution, input *pluginActionJobInput) (pluginActionRun, error) {
	refusal := ctx.pluginActionRefusal(pm, execution, input)
	if refusal != "" {
		if err := ctx.blockPluginActionJob(execution, refusal); err != nil {
			return pluginActionRun{JobID: execution.JobID}, err
		}
		return pluginActionRun{JobID: execution.JobID}, nil
	}

	ref := &plugin_system.HostJobRef{
		JobID:  execution.JobID,
		Handle: ctx.pluginActionHandleFor(execution.JobID),
		Sink:   newPluginActionSink(ctx, execution, input),
	}
	if _, err := pm.RunActionAsyncForHost(ref, ctx.pluginActionOwner(execution), input.Plugin, input.Action, input.EntityID, input.Params, input.Fingerprint); err != nil {
		// The manager refused after the Job was already claimed: the registration
		// changed under us, or the plugin stopped. The Job is failed rather than
		// blocked because the executor's own refusal is an initiation failure —
		// nothing ran — and a Retry re-validates.
		return pluginActionRun{JobID: execution.JobID}, ctx.failPluginActionJob(execution, "plugin-action-unavailable",
			"the plugin action could not be started")
	}
	// The handler's goroutine is running and reports through the sink; this does
	// not wait for it. A request must not be held to the VM's schedule, and the
	// runtime that dispatched this execution waits for the outcome itself —
	// see Dispatch.
	return pluginActionRun{JobID: execution.JobID, Started: true}, nil
}

// runScheduledPluginOccurrence runs one materialized occurrence of a schedule that
// a dispatcher claimed as a Job. The dispatcher claimed the Job, not the schedule's
// row, so no row claim bounds its waits (runOccurrenceThrough), and wait bounds
// only the job slot.
func (ctx *MahresourcesContext) runScheduledPluginOccurrence(pm *plugin_system.PluginManager, execution jobs.Execution, input *pluginActionJobInput, wait time.Duration) (pluginActionRun, error) {
	reg, found := ctx.pluginScheduleRegistration(pm, input.Plugin, input.ScheduleID)
	if !found {
		// A row with no live registration is never run, which is what makes a
		// disabled plugin and a renamed schedule id safe without a cleanup pass.
		// The occurrence was already materialized when the row was claimed, so
		// the honest answer is to record that it cannot run rather than to
		// pretend the tick never happened.
		if err := ctx.failPluginActionJob(execution, "schedule-not-declared",
			"the schedule is no longer declared by its plugin"); err != nil {
			return pluginActionRun{JobID: execution.JobID}, err
		}
		return pluginActionRun{JobID: execution.JobID, Failed: true}, nil
	}

	// The operator's authority is rechecked immediately before the handler runs, for
	// the same reason a registered action's is: the row was claimed by a scheduler
	// that carries no request, and the operator who enabled the plugin may have been
	// demoted or may have lost access to it since. A materialized occurrence that may
	// no longer run is blocked rather than failed — a person has to decide about it,
	// and a broken schedule would be the wrong thing to report.
	if refusal := ctx.commandActorRefusal(ctx.jobDeps(), execution.Access, input.Plugin); refusal != "" {
		if err := ctx.blockPluginActionJob(execution, refusal); err != nil {
			return pluginActionRun{JobID: execution.JobID}, err
		}
		return pluginActionRun{JobID: execution.JobID}, nil
	}

	ref := &plugin_system.HostJobRef{
		JobID:  execution.JobID,
		Handle: ctx.pluginActionHandleFor(execution.JobID),
		Sink:   newPluginActionSink(ctx, execution, input),
	}
	actor := accessUserID(execution.Access)
	_, ran, _ := pm.RunScheduleForHost(reg, actor, wait, false, ref)
	if !ran {
		// The handler was never entered. The Job is withdrawn rather than failed:
		// errJobDidNotStart's doctrine is that a full budget or a busy VM is not a
		// plugin's failure, and a Job that ended `failed` here would put a failure
		// on the timeline of work that never began. It ends `cancelled` with a
		// bounded not-started event, which is what tells the scheduler that its
		// row gets its claim back and no outcome is recorded.
		if err := ctx.withdrawPluginActionJob(execution, "not-started", "the plugin's execution budget or VM stayed busy"); err != nil {
			return pluginActionRun{JobID: execution.JobID}, err
		}
		return pluginActionRun{JobID: execution.JobID}, nil
	}
	// RunScheduleForHost blocks until the handler has finished, so the Job's own
	// outcome is already recorded by the time this returns; the wait here is the
	// confirmation of that, and the scheduler holds its own row claim for it.
	return ctx.awaitPluginActionRun(context.Background(), execution)
}

// awaitPluginActionRun waits for the Job's own terminal state and reports it.
//
// There is deliberately no wall-clock bound, because there is no honest one. The
// executor does not report on the dispatcher's schedule: the plugin manager
// accepts the work and runs it when a VM and a job slot are free, which can be
// behind another plugin's five-minute Lua call (plugin_system's own job-slot wait
// is deliberate and unbounded for exactly that reason). A bound here would
// therefore expire while the callback was still queued or running, and the
// runtime would record `dispatch-failed` on a Job whose work was alive — a Job the
// Job Center then offers to Retry while the original handler can still run.
//
// So the wait has exactly two ends: the Job reaching an outcome, and the runtime
// that owns the execution being told to stop. While it waits the claim is held and
// heartbeated, so the work is not handed to anybody else; if the runtime stops,
// the Job keeps its state, its claim and its lease, and the next process
// reconciles it with the proof §3 requires rather than with a guess from a clock.
// It is a poll because the plugin manager's completion is a sink call rather than
// a channel this layer can select on.
func (ctx *MahresourcesContext) awaitPluginActionRun(runCtx context.Context, execution jobs.Execution) (pluginActionRun, error) {
	service := ctx.JobService()
	if service == nil {
		return pluginActionRun{JobID: execution.JobID, Started: true}, nil
	}
	if runCtx == nil {
		runCtx = context.Background()
	}
	for {
		snap, err := service.Get(ctx.jobDeps(), jobs.Access{Administrator: true}, execution.JobID)
		if err != nil {
			// A read that failed is not a Job that failed: the execution is still
			// alive, so the honest thing is to keep waiting for its report rather
			// than to end work somebody is running.
			log.Printf("warning: could not read plugin job %s while waiting for it: %v", execution.JobID, err)
		} else if snap.State.Terminal() {
			neverStarted, err := ctx.pluginActionNeverStarted(snap)
			if err == nil {
				run := pluginActionRun{
					JobID:     execution.JobID,
					Started:   !neverStarted,
					Failed:    snap.State == jobs.StateFailed || snap.State == jobs.StateInterrupted,
					Cancelled: snap.State == jobs.StateCancelled && !neverStarted,
				}
				if snap.Failure != nil {
					run.Message = snap.Failure.Message
				}
				return run, nil
			}
			// Whether it ever started could not be read, which is not "it did":
			// asked again on the next poll.
			log.Printf("warning: could not read the timeline of plugin job %s while waiting for it: %v", execution.JobID, err)
		}
		select {
		case <-runCtx.Done():
			// The runtime is stopping (or the fence released this execution): the Job
			// is left exactly where it is, owned by nobody here, for reconciliation.
			return pluginActionRun{JobID: execution.JobID, Started: true}, nil
		case <-time.After(pluginActionWaitPollInterval):
		}
	}
}

// pluginActionNeverStarted reports whether a terminal Job ended without its
// handler being entered: it was withdrawn, which leaves a not-started event on its
// timeline. Whoever waited for the Job's outcome must not read "it ended" as "it
// ran" — a scheduler would record a tick that never ran as a completed one, and
// advance its row past it. A timeline that could not be read answers neither.
func (ctx *MahresourcesContext) pluginActionNeverStarted(snap jobs.Snapshot) (bool, error) {
	if snap.State != jobs.StateCancelled {
		return false, nil
	}
	events, err := ctx.JobService().Timeline(ctx.jobDeps(), jobs.Access{Administrator: true}, snap.ID, 0, 0)
	if err != nil {
		return false, err
	}
	for _, event := range events {
		if event.Type == pluginActionNotStartedEvent {
			return true, nil
		}
	}
	return false, nil
}

// pluginActionRefusal answers why this execution may not run as the principal it
// acts as, or an empty string.
//
// Every check is asked of the *acting* principal, resolved from the actor id the
// Job recorded: a Retry runs as whoever asked for the retry, and a scheduled
// occurrence runs as the operator who enabled the plugin. An actor whose account
// cannot be read — deleted or disabled — resolves to this tree's deny-all
// identity rather than to an unscoped one, which is what makes the scope question
// below answer "no" instead of "everywhere".
func (ctx *MahresourcesContext) pluginActionRefusal(pm *plugin_system.PluginManager, execution jobs.Execution, input *pluginActionJobInput) string {
	reason, _ := ctx.pluginActionRefusalWithin(context.Background(), pm, execution, input)
	return reason
}

// pluginActionRefusalWithin is pluginActionRefusal with every read bounded by
// bounded, for a caller that can tell a refusal from a question it could not
// answer. A read that failed or ran out answers the refusal pluginActionRefusal
// would record for it, together with the read's error: an admission holding the
// plugin's VM gives its claim back and asks again, rather than blocking a Job
// whose actor was never found wanting.
func (ctx *MahresourcesContext) pluginActionRefusalWithin(bounded context.Context, pm *plugin_system.PluginManager, execution jobs.Execution, input *pluginActionJobInput) (string, error) {
	if refusal := ctx.pluginActionRegistrationRefusal(pm, input); refusal != "" {
		return refusal, nil
	}
	action, _, err := pm.FindAction(input.Plugin, input.Action)
	if err != nil {
		return "action-unavailable", nil
	}

	db := ctx.db.WithContext(bounded)
	principal, err := commandActorLookup(db, accessUserID(execution.Access))
	if err != nil {
		return "role-refused", err
	}
	if principal == nil {
		return "", nil
	}
	// The scoped context is built on bounded rather than given it afterwards: its
	// handle's context carries the scope, and replacing that context would drop
	// the scope along with it.
	scoped, err := ctx.withPrincipalWithin(bounded, principal)
	if err != nil {
		return "target-out-of-scope", err
	}
	if err := scoped.requireWriteRole("run a plugin action"); err != nil {
		return "role-refused", nil
	}
	var readErr error
	allowsScoped := func(name string) bool {
		allowed, err := ctx.pluginScopedAccessOn(db, name)
		if err != nil {
			readErr = err
		}
		return allowed
	}
	if !auth.PluginActionAccessFor(auth.WithPrincipal(context.Background(), principal), allowsScoped)(input.Plugin) {
		return "plugin-refused", readErr
	}
	// The target's scope is checked as the acting principal, not as whoever
	// submitted the Job: an entity that has since moved out of a narrowed
	// subtree must not be acted on by a Job that was accepted while it was
	// inside.
	var target any
	switch action.Entity {
	case "resource":
		target = &models.Resource{}
	case "note":
		target = &models.Note{}
	case "group":
		target = &models.Group{}
	}
	if target != nil && scoped.isScopedPrincipal() {
		reachable, err := scoped.entityVisibleChecked(target, input.EntityID)
		if err != nil {
			return "target-out-of-scope", err
		}
		if !reachable {
			return "target-out-of-scope", nil
		}
	}
	return "", nil
}

// pluginActionRegistrationRefusal answers why the action a Job names cannot run
// as it was accepted — the plugin or action is gone, it now acts on another kind
// of entity, its filters changed, or its params no longer validate — or an empty
// string. The kind is compared with the one sealed in the Job's input: the entity
// id means nothing to a handler for another kind.
func (ctx *MahresourcesContext) pluginActionRegistrationRefusal(pm *plugin_system.PluginManager, input *pluginActionJobInput) string {
	action, _, err := pm.FindAction(input.Plugin, input.Action)
	if err != nil {
		// FindAction refuses for both "no such plugin" and "no such action", and
		// the two are one answer here: neither can be run.
		return "action-unavailable"
	}
	if input.EntityType != "" && action.Entity != input.EntityType {
		return "registration-changed"
	}
	if input.Fingerprint != "" && plugin_system.ActionFiltersFingerprint(action.Filters) != input.Fingerprint {
		return "registration-changed"
	}
	if validationErrs := plugin_system.ValidateActionParams(action, input.Params); len(validationErrs) > 0 {
		return "params-changed"
	}
	if input.Cancellable && !action.Cancellable {
		// The Job was offered to be stopped partway on the word of a registration
		// that no longer gives it; its handler is not run on a promise it cannot
		// keep.
		return "registration-changed"
	}
	return ""
}

// Reconcile answers what should happen to one plugin-action Job whose claim
// expired.
//
// The only question it can answer honestly is whether the process that owned the
// callback is provably gone, and what it asks is the *execution* identity: the
// claimant the claim recorded, which is the runtime that took the Job when it was
// dispatched. Not the submission provenance in the sealed input, which names
// whoever accepted the Job and is immutable — a Retry submitted here and claimed
// there would otherwise be judged by a process that has nothing to do with the
// work, and a live execution would be interrupted because a dead one once held
// the same input.
//
//   - proved gone (this host has rebooted since, or the pid no longer exists):
//     interrupt. The *lua.LFunction cannot run again, and §3's rule for
//     non-restorable work is that a proven loss ends the execution rather than
//     restarting it. The Job keeps its history and offers no Retry when its input
//     cannot be replayed.
//   - anything else (alive, another host, an identity no reconciler can read):
//     blocked-external-work-unproven. The Job keeps its claim and its capacity,
//     no replacement is dispatched, and a person decides.
func (a *pluginActionAdapter) Reconcile(_ context.Context, request jobs.ReconcileRequest) (jobs.ReconcileDecision, error) {
	identity, ok := plugin_system.ParseRuntimeIdentity(request.Claimant)
	if !ok {
		return jobs.ReconcileExternalWorkUnproven, nil
	}
	if identity.Liveness() == plugin_system.RuntimeGone {
		return jobs.ReconcileInterrupt, nil
	}
	return jobs.ReconcileExternalWorkUnproven, nil
}

// CleanupArtifacts accounts for one plugin-action Job's outputs: this Kind
// publishes a result summary at most, and a summary has no bytes of its own to
// establish the absence of.
func (a *pluginActionAdapter) CleanupArtifacts(_ context.Context, _ jobs.ArtifactCleanupRequest) (jobs.ArtifactCleanupResult, error) {
	return jobs.ArtifactCleanupResult{}, nil
}

// Commands reports what one plugin-action Job offers.
//
// Two keys, each where a replay would mean something. **Retry** is for an
// unsuccessful registered action or scheduled occurrence whose registration
// *declares* that re-running the handler with the same input is safe. **Continue**
// is for a successful registered action whose handler declared the work stopped
// short of finished (its completion recorded the partial phase) — the same
// declaration is required, because both re-run the same handler with the same
// input, and Continue moves the same single linear chain Retry does rather than
// branching like Repeat.
//
// Nothing here happens by state alone. The host cannot know whether arbitrary Lua
// is idempotent — the adapter's own contract says it is not — so both are an
// opt-in an author writes (`retry = true`) and the host enforces by advertising
// nothing without it. A closure-backed Job offers nothing either way: its Lua
// function died with its process and no input can bring it back.
//
// **Cancel** is offered while the Job has not ended: whenever its handler has not
// started (cancelCommands), and while it runs only where the registration
// declares `cancel = true`. No Pause: a Lua call has no checkpoint to stop at.
//
// Reading the registration is also what makes this a *current* answer rather
// than a recorded one: a disabled plugin, a replaced generation and an action
// deleted from a newer plugin.lua all take the option away the moment they
// happen, and the command plane re-asks this question inside the transaction
// that would create the successor.
//
// The control plane decides the rest: a terminal Job, a Job whose successor is
// already running, and a Job whose lineage is hidden from this viewer are all
// answered there rather than here.
func (a *pluginActionAdapter) Commands(_ context.Context, commandContext jobs.CommandContext) ([]jobs.Command, error) {
	switch commandContext.Snapshot.State {
	case jobs.StateFailed, jobs.StateCancelled, jobs.StateInterrupted:
		return a.unsuccessfulCommands(commandContext)
	case jobs.StateSucceeded:
		return a.continuationCommands(commandContext)
	default:
		return a.cancelCommands(commandContext)
	}
}

// cancelCommands is the Cancel advertisement for a Job that has not ended.
//
// A Job whose handler has not started — queued, or blocked with no claim held —
// can always be cancelled: nothing of it ran, and the host ends it in the command's
// own transaction. A blocked Job whose claim is still held (a quarantine: nobody
// could prove its work stopped) is not offered one, because there is no execution
// to stop and the host may not end it until one is proved gone. A running Job is
// offered one only where its registration declares that its handler may be stopped
// partway, as the Job records it (pluginActionJobInput.Cancellable) rather than as
// this process's registration says; the execution running it stops it
// (ExecuteCommand, or the intent watch in the process that holds it) and ends the
// Job cancelled. A running Job whose handler has not been entered yet — claimed,
// and still being checked — is offered no more than one whose handler has: the
// window is one admission attempt, and whether the handler entered is not a fact
// the command can read in the same transaction it records the cancellation in.
func (a *pluginActionAdapter) cancelCommands(commandContext jobs.CommandContext) ([]jobs.Command, error) {
	summary, ok := pluginActionSummaryDecoded(commandContext.Snapshot.Summary)
	if !ok || a.ctx == nil {
		return nil, nil
	}
	if a.ctx.commandActorRefusal(commandContext.Deps, commandContext.Access, summary.Plugin) != "" {
		return nil, nil
	}
	switch commandContext.Snapshot.State {
	case jobs.StateQueued, jobs.StateScheduled:
	case jobs.StateBlocked, jobs.StatePaused:
		held, err := pluginActionClaimUnresolved(commandContext.Deps, commandContext.Snapshot.ID)
		if err != nil {
			return nil, err
		}
		if held {
			return nil, nil
		}
	case jobs.StateRunning:
		if !summary.Cancellable {
			return nil, nil
		}
		return []jobs.Command{{Key: jobs.CommandCancel, Label: "Cancel", Destructive: true, Bulk: true,
			Confirmation: "Stop this plugin action? It stops at its next step, and what it has done so far stays done."}}, nil
	default:
		return nil, nil
	}
	return []jobs.Command{{Key: jobs.CommandCancel, Label: "Cancel", Destructive: true, Bulk: true,
		Confirmation: "Cancel this plugin action? It has not started, so nothing of it has run."}}, nil
}

// pluginActionClaimUnresolved reports whether a Job's claim is still held or
// quarantined, on the handle the command is being decided on.
func pluginActionClaimUnresolved(deps jobs.Deps, jobID string) (bool, error) {
	var count int64
	if err := deps.DB.Model(&models.JobClaim{}).
		Where("job_id = ? AND state IN ?", jobID, []string{models.JobClaimStateHeld, models.JobClaimStateQuarantined}).
		Count(&count).Error; err != nil {
		return false, fmt.Errorf("read the claim of plugin job %s: %w", jobID, err)
	}
	return count > 0, nil
}

// unsuccessfulCommands is the Retry advertisement: an unsuccessful registered
// action or scheduled occurrence whose registration declares that re-running the
// handler with the same input is safe. Nothing here happens by state alone.
func (a *pluginActionAdapter) unsuccessfulCommands(commandContext jobs.CommandContext) ([]jobs.Command, error) {
	// The subtype comes from the sanitized summary rather than from the sealed
	// input: an advertisement is a read, and a read path that opened every Job's
	// replay envelope to answer "does this offer Retry?" would decrypt history on
	// every list render.
	summary, ok := pluginActionSummaryDecoded(commandContext.Snapshot.Summary)
	if !ok || a.ctx == nil {
		return nil, nil
	}
	// §8: ownership grants visibility, not permanent control. A principal demoted below
	// "may write" — or one whose access to the plugin has since been revoked — keeps the
	// sanitized history and loses the Retry that would run the plugin's Lua again on
	// its behalf.
	if a.ctx.commandActorRefusal(commandContext.Deps, commandContext.Access, summary.Plugin) != "" {
		return nil, nil
	}
	pm := a.ctx.PluginManager()
	if pm == nil {
		return nil, nil
	}
	switch summary.Subtype {
	case pluginActionSubtypeRegistered:
		action, _, err := pm.FindAction(summary.Plugin, summary.Action)
		if err != nil || !action.Retryable {
			return nil, nil
		}
	case pluginActionSubtypeScheduled:
		reg, found := a.ctx.pluginScheduleRegistration(pm, summary.Plugin, summary.ScheduleID)
		if !found || !reg.Retryable {
			return nil, nil
		}
	default:
		return nil, nil
	}
	return []jobs.Command{{Key: jobs.CommandRetry, Label: "Retry", Bulk: true}}, nil
}

// continuationCommands is the Continue advertisement: a *successful* registered
// action whose handler recorded that it stopped short of finished (the partial
// phase the sink writes from `continue = true`) and whose registration declares
// that re-running is safe.
//
// It is deliberately narrower than Repeat. A Repeat is an independent re-run of
// successful work and may branch; a Continue carries on the same logical work, so
// it moves the single linear chain Retry does — at most one active successor —
// which is why the host's own leaf predicate narrows this advertisement as well.
// A closure-backed Job can never be continued (its Lua function died with its
// process), and a scheduled occurrence has a next tick instead.
func (a *pluginActionAdapter) continuationCommands(commandContext jobs.CommandContext) ([]jobs.Command, error) {
	if commandContext.Snapshot.Phase != pluginActionPhasePartial {
		return nil, nil
	}
	summary, ok := pluginActionSummaryDecoded(commandContext.Snapshot.Summary)
	if !ok || a.ctx == nil || summary.Subtype != pluginActionSubtypeRegistered {
		return nil, nil
	}
	if a.ctx.commandActorRefusal(commandContext.Deps, commandContext.Access, summary.Plugin) != "" {
		return nil, nil
	}
	pm := a.ctx.PluginManager()
	if pm == nil {
		return nil, nil
	}
	action, _, err := pm.FindAction(summary.Plugin, summary.Action)
	if err != nil || !action.Retryable {
		return nil, nil
	}
	return []jobs.Command{{Key: jobs.CommandContinue, Label: "Continue"}}, nil
}

// ExecuteCommand runs one control the host decided this Kind owns: a Cancel of a
// running Job, whose intent the host has already recorded. Retry is the control
// plane's own lineage work, and the common dismiss/pin/forget handlers are the
// Service's; anything else is refused by name, so a caller reaching here learns
// what happened.
//
// The handler is stopped here when this process runs it. When another process
// does, that process reads the recorded intent from the Job and stops it there
// (startPluginActionHeartbeat), so the answer is a request either way and the Job
// ends cancelled when its execution does.
func (a *pluginActionAdapter) ExecuteCommand(_ context.Context, execution jobs.CommandExecution) (jobs.CommandOutcome, error) {
	if execution.Key != jobs.CommandCancel {
		return jobs.CommandOutcome{}, fmt.Errorf("%w: %s", jobs.ErrCommandNotAdvertised, execution.Key)
	}
	if a.ctx != nil {
		if pm := a.ctx.PluginManager(); pm != nil && pm.StopHostJob(execution.JobID) {
			return jobs.CommandOutcome{Status: jobs.CommandStatusSucceeded, Message: "stopping"}, nil
		}
	}
	return jobs.CommandOutcome{Status: jobs.CommandStatusSucceeded,
		Message: "the server process running it stops it at its next step"}, nil
}

// pluginActionSink publishes one plugin execution's reports into its Job.
//
// It is the adapter's only writer: plugin_system calls these five methods from the
// goroutine running the Lua, and every one of them turns a fact into a control
// plane call. Nothing here decides whether a Job may finish — a stale execution's
// publish is refused by the token fence, and the refusal is swallowed because a
// fence doing its job is not an error to report to a plugin.
type pluginActionSink struct {
	ctx       *MahresourcesContext
	execution jobs.Execution
	input     *pluginActionJobInput
	// pending is the terminal outcome this execution reached and the durable plane
	// has not accepted yet, or nil. It is immutable once stored: a retry publishes
	// the same outcome, never a recomputed one.
	pending atomic.Pointer[pluginActionOutcome]
	// retryOnce starts the one retry goroutine this sink may have.
	retryOnce sync.Once
	// lastProgress is the most recent report, kept so a successful outcome can
	// finish on the plugin's own counts and metrics instead of a bare 100%.
	lastProgressMu sync.Mutex
	lastProgress   *jobs.Progress
	// waitsForAnyProcess marks an execution whose Job waits in the queue for
	// whichever process can run it (a Retry's successor of a scheduled run), so
	// one that is not started here goes back to the queue as a registered
	// action's does.
	waitsForAnyProcess bool
}

func newPluginActionSink(ctx *MahresourcesContext, execution jobs.Execution, input *pluginActionJobInput) *pluginActionSink {
	return &pluginActionSink{ctx: ctx, execution: execution, input: input}
}

// pluginActionSettlementRetryInterval is how long a retained terminal outcome waits
// before it is offered to the durable plane again. Short, because what it is waiting
// for is a transient write refusal and the Job stays visibly running until it lands.
const pluginActionSettlementRetryInterval = 500 * time.Millisecond

func (s *pluginActionSink) ref() jobs.ExecutionRef {
	return jobs.ExecutionRef{JobID: s.execution.JobID, ExecutionToken: s.execution.ExecutionToken}
}

// Started records that the handler is about to be entered.
func (s *pluginActionSink) Started(message string) {
	s.progress(jobs.Progress{Phase: "running", Message: s.safeText(message, jobs.MaxProgressMessageBytes)})
}

// Progress replaces the bounded progress snapshot. It is not an event: the plugin
// manager throttles these calls, and a Job's timeline is not the place to record
// that a loop was at 43 percent.
//
// The plugin's own text is redacted first, because a progress snapshot is durable
// and searchable in exactly the way a Job's sealed input is not.
//
// A plugin that reports counts is recorded in its own unit, which is what gives
// the Job a speed and an ETA; one that reports only a percent is recorded as a
// count out of 100. Labels and units are the plugin's text too, and are
// redacted like the message.
func (s *pluginActionSink) Progress(report plugin_system.HostProgress) error {
	progress := s.progressOf(report)
	s.lastProgressMu.Lock()
	s.lastProgress = &progress
	s.lastProgressMu.Unlock()
	return s.progress(progress)
}

func (s *pluginActionSink) progressOf(report plugin_system.HostProgress) jobs.Progress {
	progress := jobs.Progress{Message: s.safeText(report.Message, jobs.MaxProgressMessageBytes)}
	if report.Completed != nil {
		completed := *report.Completed
		progress.Completed = &completed
		if report.Total != nil {
			total := *report.Total
			progress.Total = &total
		}
		progress.Unit = s.safeText(report.Unit, jobs.MaxProgressUnitBytes)
	} else {
		completed, total := int64(report.Percent), int64(100)
		progress.Completed, progress.Total, progress.Unit = &completed, &total, "percent"
	}
	for _, metric := range report.Metrics {
		// A key is restricted to a-z, 0-9, _ and -, so a redacted one cannot
		// carry the marker. The metric is left out rather than renamed: any
		// replacement name could collide with another key, which would fail
		// the whole snapshot, or be the very value being hidden.
		if s.safeText(metric.Key, jobs.MaxMetricKeyBytes) != metric.Key {
			continue
		}
		metric.Label = s.safeText(metric.Label, jobs.MaxMetricLabelBytes)
		metric.Unit = s.safeText(metric.Unit, jobs.MaxProgressUnitBytes)
		if metric.Total != nil {
			total := *metric.Total
			metric.Total = &total
		}
		progress.Metrics = append(progress.Metrics, metric)
	}
	return progress
}

// finalProgress is what a successful outcome records: the last report brought to
// completion, keeping its unit and metrics, or a bare 100% when the plugin never
// counted anything.
func (s *pluginActionSink) finalProgress(message, phase string) jobs.Progress {
	s.lastProgressMu.Lock()
	last := s.lastProgress
	s.lastProgressMu.Unlock()

	completed, total := int64(100), int64(100)
	final := jobs.Progress{Completed: &completed, Total: &total, Unit: "percent", Message: message, Phase: phase}
	if last == nil {
		return final
	}
	final.Metrics = last.Metrics
	if last.Unit != "percent" && last.Completed != nil {
		// A partial completion stopped short on purpose, so its count is left
		// where the plugin put it; a full one reached its total.
		done := *last.Completed
		if phase != pluginActionPhasePartial && last.Total != nil && *last.Total > done {
			done = *last.Total
		}
		final.Completed, final.Total, final.Unit = &done, copyCount(last.Total), last.Unit
		if final.Total == nil {
			final.Total = &done
		}
	}
	return final
}

func copyCount(v *int64) *int64 {
	if v == nil {
		return nil
	}
	n := *v
	return &n
}

// safeText is the one redaction policy for text a plugin supplies: every value of
// this Job's own parameters is replaced before the text is persisted.
//
// It is deliberately about values the host *knows* rather than about guessing at
// what looks secret. The parameters are the plugin's own inputs — the Job's
// summary refuses to carry them, and its envelope is the only durable copy — so a
// string built out of one of them is the concrete leak a redaction rule can
// actually close: `error(ctx.params.token)` reaching the timeline, the progress
// snapshot or a hook payload. Every nonempty value is replaced, including short
// strings whose meaning the host cannot infer. The plugin's password-typed
// settings are values the host knows too, and are replaced the same way
// (plugin_system.RedactPluginSecrets); plugin_system replaces them before the
// text reaches this sink as well, and this is the durable plane's own guarantee.
func (s *pluginActionSink) safeText(message string, limit int) string {
	message = redactPluginParamValues(message, s.input)
	if pm := s.ctx.PluginManager(); pm != nil && s.input != nil {
		message = pm.RedactPluginSecrets(s.input.Plugin, message)
	}
	return truncateTo(message, limit)
}

// sanitizedResult is the result table with every parameter value replaced, at every
// depth.
//
// A result is arbitrary Lua: a table of strings, of tables, of lists — whichever shape
// the handler chose — and the value that matters can sit in any of them, including the
// message the completion carries. Redaction therefore walks the structure rather than
// the top-level strings, and it redacts *keys* as well: a handler can use a value as a
// key (`result[ctx.params.token] = true`), and a key is as durable and as searchable as
// a value.
func (s *pluginActionSink) sanitizedResult(result map[string]any) map[string]any {
	sanitized := make(map[string]any, len(result))
	for key, value := range result {
		// A key the host reads for its meaning is kept as written, or a secret
		// that happened to equal "redirect" would change what the result does.
		if !plugin_system.ResultProtocolKey(key) {
			key = s.safeText(key, jobs.MaxTitleBytes)
		}
		sanitized[key] = s.sanitizedValue(value)
	}
	return sanitized
}

// pluginActionEntityOutput recognizes only the canonical local detail-page routes
// supported by resolveJobEntityOutput. The value passed here must come from the
// sanitized result: a parameter echoed as a redirect has already been redacted and
// cannot become a navigable output.
func pluginActionEntityOutput(redirectValue any) (jobs.OutputInput, bool) {
	redirect, ok := redirectValue.(string)
	if !ok {
		return jobs.OutputInput{}, false
	}

	targets := []struct {
		path         string
		referenceKey string
		label        string
	}{
		{path: "/resource", referenceKey: "resourceId", label: "Resource"},
		{path: "/group", referenceKey: "groupId", label: "Group"},
		{path: "/note", referenceKey: "noteId", label: "Note"},
	}
	for _, target := range targets {
		prefix := target.path + "?id="
		if !strings.HasPrefix(redirect, prefix) {
			continue
		}
		idText := strings.TrimPrefix(redirect, prefix)
		id, err := strconv.ParseUint(idText, 10, strconv.IntSize)
		if err != nil || id == 0 || strconv.FormatUint(id, 10) != idText {
			return jobs.OutputInput{}, false
		}

		reference, err := json.Marshal(map[string]uint{target.referenceKey: uint(id)})
		if err != nil {
			return jobs.OutputInput{}, false
		}
		return jobs.OutputInput{
			Key:       "entity",
			Type:      jobs.OutputTypeEntity,
			Label:     target.label,
			Reference: reference,
		}, true
	}
	return jobs.OutputInput{}, false
}

// sanitizedValue is sanitizedResult for one value of any shape.
func (s *pluginActionSink) sanitizedValue(value any) any {
	switch typed := value.(type) {
	case string:
		return s.safeText(typed, pluginsMaxSummaryTextBytes)
	case map[string]any:
		return s.sanitizedResult(typed)
	case []any:
		values := make([]any, 0, len(typed))
		for _, item := range typed {
			values = append(values, s.sanitizedValue(item))
		}
		return values
	default:
		if pluginParamHasSameScalar(value, s.input) {
			return pluginActionRedactionMarker
		}
		return value
	}
}

func pluginParamHasSameScalar(value any, input *pluginActionJobInput) bool {
	if input == nil {
		return false
	}
	var matches func(any) bool
	matches = func(param any) bool {
		switch typed := param.(type) {
		case map[string]any:
			for _, nested := range typed {
				if matches(nested) {
					return true
				}
			}
		case []any:
			for _, nested := range typed {
				if matches(nested) {
					return true
				}
			}
		default:
			if scalarValuesEqual(value, param) {
				return true
			}
		}
		return false
	}
	for _, param := range input.Params {
		if matches(param) {
			return true
		}
	}
	return false
}

func scalarValuesEqual(left, right any) bool {
	if l, ok := left.(bool); ok {
		r, rightOK := right.(bool)
		return rightOK && l == r
	}
	if l, ok := pluginNumericValue(left); ok {
		r, rightOK := pluginNumericValue(right)
		return rightOK && l == r
	}
	return false
}

func pluginNumericValue(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case float32:
		return float64(typed), true
	case int:
		return float64(typed), true
	case int8:
		return float64(typed), true
	case int16:
		return float64(typed), true
	case int32:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case uint:
		return float64(typed), true
	case uint8:
		return float64(typed), true
	case uint16:
		return float64(typed), true
	case uint32:
		return float64(typed), true
	case uint64:
		return float64(typed), true
	case json.Number:
		number, err := typed.Float64()
		return number, err == nil
	default:
		return 0, false
	}
}

// pluginsMaxSummaryTextBytes bounds one string inside a published result. It is the
// control plane's own text ceiling, so a free-text field cannot make an otherwise
// storable result exceed what an output may hold.
const pluginsMaxSummaryTextBytes = jobs.MaxProgressMessageBytes

// redactPluginParamValues replaces every occurrence of a parameter value in a
// plugin-supplied string. Longest first, so a value that contains another value is
// replaced whole rather than in pieces.
//
// The values are the parameter structure's *leaves*, at every depth, plus the
// containers they sit in. A parameter is arbitrary JSON — {"credentials":{"token":"…"}}
// is one parameter whose secret is the leaf — and a handler that echoes
// ctx.params.credentials.token writes that leaf into a message the host persists.
// Collecting only the parameter's own rendering left the leaf in every report surface,
// because the whole map as one JSON string is not what the handler's text contains. The
// recursion is what makes "the values the host knows" mean the values, rather than the
// shape one test happened to use.
func redactPluginParamValues(message string, input *pluginActionJobInput) string {
	if message == "" || input == nil || len(input.Params) == 0 {
		return message
	}
	values := make([]string, 0, len(input.Params))
	for _, value := range input.Params {
		values = appendPluginParamValues(values, value)
	}
	sort.Slice(values, func(i, j int) bool { return len(values[i]) > len(values[j]) })
	for _, value := range values {
		message = strings.ReplaceAll(message, value, pluginActionRedactionMarker)
	}
	return message
}

// appendPluginParamValues collects every value one accepted parameter could have put
// into a plugin's text, at every depth.
//
// A leaf is collected as itself; a container is collected as its own JSON rendering too,
// because a handler can carry a whole table through json.encode; and a map's keys are
// collected beside its values, because result[ctx.params.credentials.token] = true stores
// a value as a key and a key is as durable and as searchable as a value. No string length
// threshold is safe: the host cannot know whether a two-byte value is a secret.
func appendPluginParamValues(values []string, value any) []string {
	switch typed := value.(type) {
	case string:
		if typed != "" {
			values = append(values, typed)
		}
	case map[string]any:
		for key, nested := range typed {
			if key != "" {
				values = append(values, key)
			}
			values = appendPluginParamValues(values, nested)
		}
		if encoded, err := json.Marshal(typed); err == nil && len(encoded) > 0 {
			values = append(values, string(encoded))
		}
	case []any:
		for _, item := range typed {
			values = appendPluginParamValues(values, item)
		}
		if encoded, err := json.Marshal(typed); err == nil && len(encoded) > 0 {
			values = append(values, string(encoded))
		}
	case bool, float64, float32, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, json.Number:
		values = appendPluginScalarText(values, typed)
	default:
		// nil has no text representation a plugin can supply as a scalar.
	}
	return values
}

func appendPluginScalarText(values []string, value any) []string {
	values = append(values, fmt.Sprint(value))
	if number, ok := pluginNumericValue(value); ok {
		// Go's default float formatting uses exponent notation for some integral
		// values, while gopher-lua's LNumber.String emits those as decimal
		// integers. JSON encoding also has its own decimal representation.
		values = append(values, strconv.FormatFloat(number, 'f', -1, 64))
		if number == float64(int64(number)) {
			values = append(values, strconv.FormatInt(int64(number), 10))
		}
		if encoded, err := json.Marshal(value); err == nil {
			values = append(values, string(encoded))
		}
	}
	return values
}

// progress writes one snapshot. A fence's refusal is the fence doing its job and
// answers nil; anything else is returned so the caller can hold the report.
func (s *pluginActionSink) progress(progress jobs.Progress) error {
	service := s.ctx.JobService()
	if service == nil {
		return nil
	}
	if _, err := service.UpdateProgress(s.ctx.jobDeps(), s.ref(), progress); err != nil && !mirrorRefusalIsSilent(err) {
		log.Printf("warning: could not record progress for job %s: %v", s.execution.JobID, err)
		return err
	}
	return nil
}

// Completed records the execution's own success, publishing the plugin's result
// table as a bounded summary output when it is one this Kind can store.
//
// The table is redacted before it is published, exactly as the message is. It is a
// durable, searchable surface: `mah.job_complete(id, {message = ctx.params.token})`
// stores the parameter value in it, and the parameter values are the one secret this
// Kind is holding — the Job's summary refuses to carry them, and the sealed envelope is
// their only other copy. Redacting only the *message* left the same value sitting in the
// structured output beside it.
func (s *pluginActionSink) Completed(message string, result map[string]any) error {
	if s.settled() {
		return nil
	}
	// The continuation marker is read from the raw result, before redaction: a
	// redaction rule about parameter *values* must not decide whether work
	// continues, and a boolean parameter would share its value. It is left out of
	// the published output because the Job's phase is the durable signal.
	//
	// It is dropped from a copy. The caller's map is the in-memory ActionJob's
	// Result, which is write-once and which its snapshot iterates under the job's
	// own lock; this sink holds no such lock, so deleting from it would be a
	// concurrent map write as well as a change to the plugin's own result.
	phase := ""
	if continuable, _ := result[pluginActionResultContinueKey].(bool); continuable {
		phase = pluginActionPhasePartial
	}
	if _, marked := result[pluginActionResultContinueKey]; marked {
		result = maps.Clone(result)
		delete(result, pluginActionResultContinueKey)
	}
	var publication error
	if len(result) > 0 {
		sanitized := s.sanitizedResult(result)
		if reference, err := json.Marshal(sanitized); err == nil && len(reference) <= maxPluginActionResultBytes {
			if _, err := s.execution.Output(jobs.OutputInput{
				Key:       "result",
				Type:      jobs.OutputTypeSummary,
				Label:     "Result",
				Reference: reference,
			}); err != nil && !mirrorRefusalIsSilent(err) {
				log.Printf("warning: could not publish the result of job %s: %v", s.execution.JobID, err)
				publication = err
			}
		} else {
			// Too large to be an output, which is not a failure: the result is an
			// optional document, and its absence must not turn the work that
			// produced it into a failed Job.
			s.warn("result-too-large", "the action's result is too large to store")
		}
		if entityOutput, ok := pluginActionEntityOutput(sanitized["redirect"]); ok {
			if _, err := s.execution.Output(entityOutput); err != nil && !mirrorRefusalIsSilent(err) {
				log.Printf("warning: could not publish the entity result of job %s: %v", s.execution.JobID, err)
				publication = errors.Join(publication, err)
			}
		}
	}
	outcome := pluginActionOutcome{state: jobs.StateSucceeded, message: s.safeText(message, jobs.MaxProgressMessageBytes), phase: phase}
	if _, err := s.publishOutcome(outcome); err != nil {
		return s.retainUnsettled(outcome, err)
	}
	return publication
}

// Failed records an unsuccessful execution, with the reason the plugin gave.
//
// The reason is shown because it is the only way a reader learns why the work
// failed, and a plugin's progress and completion messages, which are text of the
// same origin, have always been shown. It is held to the same rule as they are:
// every value of the Job's own parameters in it is replaced before it is stored
// (safeText), because the failure is durable, searchable history and the sealed
// input is the only place those values may live. A Lua error arrives as its first
// line, without its traceback and naming the plugin's file relative to the
// plugin (plugin_system does that, because only it knows the plugin's
// directory), and the traceback stays in the server log.
func (s *pluginActionSink) Failed(failure plugin_system.HostFailure) error {
	if s.settled() {
		return nil
	}
	outcome := pluginActionOutcome{state: jobs.StateFailed, failure: s.pluginActionFailure(failure)}
	if _, err := s.publishOutcome(outcome); err != nil {
		return s.retainUnsettled(outcome, err)
	}
	return nil
}

// pluginActionFailure is the Job failure one plugin execution records.
func (s *pluginActionSink) pluginActionFailure(failure plugin_system.HostFailure) *jobs.Failure {
	message := s.safeText(strings.TrimSpace(failure.Message), jobs.MaxFailureMessageBytes)
	if message == "" {
		message = pluginActionFailureMessage
	}
	switch failure.Cause {
	case plugin_system.FailureError:
		return &jobs.Failure{Code: pluginActionErrorCode, Class: jobs.FailureClassInternal, Message: message}
	case plugin_system.FailureTimeout:
		return &jobs.Failure{Code: pluginActionTimeoutCode, Class: jobs.FailureClassTimeout, Message: message}
	default:
		// The plugin said its work failed. What failed is outside the host — an
		// upstream the plugin called, or the entity it acted on — which is what a
		// dependency is from here.
		return &jobs.Failure{Code: pluginActionFailureCode, Class: jobs.FailureClassDependency, Message: message}
	}
}

// Stopped records that the host ended the handler before it finished. A person's
// cancellation ends the Job cancelled; a disable or a shutdown ends it
// interrupted, with the reason on its failure, because nothing about the work
// failed — it lost its runtime.
func (s *pluginActionSink) Stopped(reason string) error {
	if s.settled() {
		return nil
	}
	outcome := pluginActionStoppedOutcome(reason)
	if _, err := s.publishOutcome(outcome); err != nil {
		return s.retainUnsettled(outcome, err)
	}
	return nil
}

// pluginActionStoppedOutcome is the outcome of a handler the host stopped.
func pluginActionStoppedOutcome(reason string) pluginActionOutcome {
	if reason == plugin_system.StopCancelled {
		return pluginActionOutcome{state: jobs.StateCancelled, reason: reason}
	}
	return pluginActionOutcome{state: jobs.StateInterrupted, reason: reason, failure: pluginActionInterruption(reason)}
}

// pluginActionInterruption is the failure an interrupted plugin execution
// records: why its runtime stopped under it, in words a reader can act on.
func pluginActionInterruption(reason string) *jobs.Failure {
	switch reason {
	case plugin_system.StopPluginDisabled, "plugin-unavailable":
		return &jobs.Failure{Code: plugin_system.StopPluginDisabled, Class: jobs.FailureClassCancellation,
			Message: "The plugin was disabled while this was running."}
	default:
		return &jobs.Failure{Code: plugin_system.StopRuntimeStopping, Class: jobs.FailureClassCancellation,
			Message: "The server shut down while this was running."}
	}
}

// NotStarted records that this claimed execution will not enter its handler after
// all. Nothing ran, so nothing failed: a registered action's claim, and a Retry
// successor's, goes back to the queue, where the next process that has the plugin
// runs it (or, with the plugin disabled everywhere, adoption blocks it); a
// closure's function and a fresh occurrence's tick die with this runtime, so those
// are withdrawn as never started.
func (s *pluginActionSink) NotStarted(reason string) {
	if s.waitsForAnyProcess || (s.input != nil && s.input.Subtype == pluginActionSubtypeRegistered) {
		s.ctx.settlePluginActionWhile(s.execution.JobID, jobs.StateRunning, func() error {
			_, err := s.returnClaim(reason, nil)
			return err
		})
		return
	}
	execution := s.execution
	s.ctx.settlePluginActionWhile(execution.JobID, jobs.StateRunning, func() error {
		return s.ctx.withdrawPluginActionJob(execution, pluginActionNotStartedEvent, pluginActionNotStartedMessage(reason))
	})
}

// returnClaim hands this execution's claim back to the queue, its handler not
// entered, and reports whether it did; beforeReturn, when set, runs first. A Job
// a cancellation has won is not returned: it ends cancelled instead. Nothing
// would run it only to stop it, and back in the queue it would wait for whatever
// kept it from starting, which may never change, while the person who cancelled
// it was told it was being cancelled. A cancellation recorded after the read here
// either lands while the release is written, which then fails on the Job's
// version and is asked again, or lands first and goes back to the queue with the
// Job, where the admission that claims it next reads it before anything else.
func (s *pluginActionSink) returnClaim(reason string, beforeReturn func()) (returned bool, err error) {
	current, err := s.current()
	if err != nil {
		return false, err
	}
	if current.ControlIntent == jobs.ControlIntentCancel {
		return false, s.ctx.endWonCancellation(s.execution, current)
	}
	if beforeReturn != nil {
		beforeReturn()
	}
	_, err = s.ctx.JobService().ReleaseClaim(s.ctx.jobDeps(), jobs.ReleaseRequest{
		ExecutionRef: s.ref(), Reason: reason, To: jobs.StateQueued,
	})
	if settleRefused(err) {
		return true, nil
	}
	return true, err
}

// endCancelled ends this execution's Job cancelled without entering its handler,
// because a person's cancellation won it.
func (s *pluginActionSink) endCancelled() error {
	current, err := s.current()
	if err != nil {
		return err
	}
	if current.State.Terminal() {
		return nil
	}
	return s.ctx.endWonCancellation(s.execution, current)
}

// pluginActionNotStartedMessage is what a withdrawn Job says about why it never
// started, for the reasons an execution is given up before its handler runs: its
// plugin went away, or the server stopped. A plugin that is unavailable here was
// disabled or reloaded under the execution.
func pluginActionNotStartedMessage(reason string) string {
	switch reason {
	case plugin_system.StopPluginDisabled, "plugin-unavailable":
		return "the plugin was disabled before this ran"
	default:
		return "the server shut down before this ran"
	}
}

// announcePluginActionEnd tells the deployment's job-event observer that one
// plugin Job ended, so the three after_job_* hooks fire for plugin background
// work exactly as they do for every other Job. Every write that ends a plugin
// Job calls it with the Job as that write stored it, and a write that found the
// Job already ended does not: the hook named is the outcome the Job has, however
// it got there (a success a won cancellation turned into a cancellation, a
// person's Cancel of work nothing was running), and it is announced once.
//
// The record is the download queue's own type rather than a second one: one
// observer, one mapping from an outcome to a hook name, and one payload shape —
// the alternative is a second place the catalogue could drift out of.
//
// An interrupted Job is deliberately not announced. The catalogued events are
// completed, failed and cancelled, and "its runtime vanished" is none of them;
// inventing a fourth name here is exactly the drift the catalogue's own drift
// test exists to prevent. The fact is not lost — it is on the Job's timeline,
// where everything else about it is.
func (ctx *MahresourcesContext) announcePluginActionEnd(ended jobs.Snapshot) {
	var status, failure string
	switch ended.State {
	case jobs.StateSucceeded:
		status = "completed"
	case jobs.StateFailed:
		status = "failed"
		if ended.Failure != nil {
			failure = ended.Failure.Message
		}
	case jobs.StateCancelled:
		status = "cancelled"
	default:
		return
	}
	if pluginActionJobIsQuietOf(ended.Summary) {
		// The work came from the hook feed, so its outcome does not go back into
		// it: announcing here is what would let an after_job_* handler that calls
		// mah.start_job notify itself, forever.
		return
	}
	owner := ended.ActorUserID
	if owner == nil {
		owner = ended.OwnerUserID
	}
	ctx.announcePluginJobTerminal(ended.ID, status, pluginActionJobNameOf(ended),
		truncateTo(failure, jobs.MaxFailureMessageBytes), owner)
}

// pluginActionJobNameOf is pluginActionJobName read from a stored Job: its
// summary names the plugin and what ran, and a closure's label is its title.
func pluginActionJobNameOf(job jobs.Snapshot) string {
	summary, ok := pluginActionSummaryDecoded(job.Summary)
	if !ok {
		return "plugin"
	}
	return pluginActionJobName(&pluginActionJobInput{
		Subtype: summary.Subtype, Plugin: summary.Plugin, Action: summary.Action,
		ScheduleID: summary.ScheduleID, Label: job.Title,
	})
}

// pluginActionJobName is the human name of one plugin execution, for a hook
// payload and only ever bounded text: the plugin, and which of its things ran.
func pluginActionJobName(input *pluginActionJobInput) string {
	if input == nil {
		return "plugin"
	}
	switch input.Subtype {
	case pluginActionSubtypeScheduled:
		return input.Plugin + ": " + input.ScheduleID
	case pluginActionSubtypeClosure:
		return input.Plugin + ": " + input.Label
	default:
		return input.Plugin + ": " + input.Action
	}
}

// CallbackLost records that the callback this execution was reporting for can
// never run or finish again, which is what a graceful shutdown proves.
//
// It is not the same statement as an expired lease and it is not inferred from
// one: stopping the VM is a fact this process establishes about its own
// *lua.LFunction. The Job ends `interrupted` — unexpected end, continuation
// requires a new Job — rather than failed, because nothing about the work failed;
// it lost its runtime.
func (s *pluginActionSink) CallbackLost(reason string) {
	if s.finished() {
		return
	}
	detail, err := json.Marshal(map[string]string{"reason": reason})
	if err != nil {
		return
	}
	service := s.ctx.JobService()
	if service == nil {
		return
	}
	current, err := s.current()
	if err != nil || current.State.Terminal() {
		return
	}
	if _, err := service.Finish(s.ctx.jobDeps(), jobs.FinishRequest{
		ExecutionRef:    s.ref(),
		ExpectedVersion: current.Version,
		Outcome:         jobs.StateInterrupted,
		Event:           jobs.EventInput{Type: jobs.EventInterrupted, Detail: detail},
		Failure:         pluginActionInterruption(reason),
	}); err != nil && !mirrorRefusalIsSilent(err) {
		log.Printf("warning: could not interrupt job %s: %v", s.execution.JobID, err)
	}
}

// settled reports whether this Job already reached an end state, so a late or
// repeated report writes nothing. The plugin manager's own reporters can fire
// after a handler completed itself, and a second terminal write would either be
// refused or — worse — be a second outcome.
//
// A Job whose row cannot be *read* is deliberately not settled. Reading a failure
// as "somebody already ended it" discarded the outcome the executor had just
// produced: the Job stayed running with its claim, its capacity and no writer left,
// and reconciliation could not classify it. An unknown state is "try to publish",
// and the publish's own read is what decides.
func (s *pluginActionSink) settled() bool {
	snap, err := s.current()
	if err != nil {
		return false
	}
	return snap.State.Terminal()
}

// current reads this execution's Job, with the injected read failure a test uses to
// reach the branch above.
func (s *pluginActionSink) current() (jobs.Snapshot, error) {
	service := s.ctx.JobService()
	if service == nil {
		return jobs.Snapshot{}, errors.New("this context has no job control plane installed")
	}
	if err := s.ctx.jobFaults.settlementRead(); err != nil {
		return jobs.Snapshot{}, err
	}
	return service.Get(s.ctx.jobDeps(), jobs.Access{Administrator: true}, s.execution.JobID)
}

// retainUnsettled keeps one refused terminal outcome and retries it until the durable
// plane has it.
//
// §3's quiescence rule is why the outcome may not simply be dropped: the callback has
// returned, the work is over, and the only thing standing between the Job and its
// classification is a write that can be refused transiently. Dropping it left a Job
// running and heartbeated for ever — its capacity held, invisible to reconciliation,
// and the person waiting told nothing. A refusal that is the *fence* working (the Job
// moved on, somebody else settled it, there is no such Job) is not retained: there is
// nothing left to publish, and retrying would be a second outcome.
func (s *pluginActionSink) retainUnsettled(outcome pluginActionOutcome, err error) error {
	if settleRefused(err) {
		return nil
	}
	log.Printf("warning: could not settle job %s; retaining its outcome to report again: %v",
		s.execution.JobID, err)
	s.pending.Store(&outcome)
	s.retrySettlement()
	return err
}

// retrySettlement republishes one retained outcome until the durable plane has it.
//
// One goroutine per execution, started on the first refusal and ended by the first
// answer that is either durable or final. It is deliberately not driven from the
// heartbeat: a heartbeat that could not reach the database is the same outage that
// refused this write, and an execution whose outcome is waiting must not have its
// retry tied to a loop that ends the moment the Job leaves running.
func (s *pluginActionSink) retrySettlement() {
	s.retryOnce.Do(func() {
		go func() {
			ticker := time.NewTicker(pluginActionSettlementRetryInterval)
			defer ticker.Stop()
			for range ticker.C {
				pending := s.pending.Load()
				if pending == nil {
					return
				}
				if _, err := s.publishOutcome(*pending); settleRefused(err) {
					s.pending.Store(nil)
					return
				}
			}
		}()
	})
}

// pluginActionOutcome is one execution's terminal outcome in its publishable form.
// Its text is carried already redacted: an outcome that is retried is published
// later, and a value that was safe to store once must not depend on the retry path
// redacting it a second time.
type pluginActionOutcome struct {
	state jobs.State
	// message is a successful completion's text.
	message string
	// phase is the Job phase a successful completion records, or empty for the
	// ordinary complete outcome. It is how "succeeded with work left" reaches the
	// Job row without a second state.
	phase string
	// failure is why a failed or interrupted execution did not succeed.
	failure *jobs.Failure
	// reason is the terminal event's reason for a stopped execution.
	reason string
}

// publishOutcome records one terminal outcome through the sink's own finish path,
// reporting the refusal when there is one.
//
// A success refused because a cancellation already won the Job ends it cancelled:
// the person asked for it to stop, the handler happened to finish first, and §4
// makes a later success unrepresentable over that request.
func (s *pluginActionSink) publishOutcome(outcome pluginActionOutcome) (jobs.Snapshot, error) {
	switch outcome.state {
	case jobs.StateSucceeded:
		progress := s.finalProgress(outcome.message, outcome.phase)
		event := jobs.EventInput{}
		if outcome.message != "" && outcome.message != "Completed" {
			if detail, err := json.Marshal(map[string]string{"message": truncateTo(outcome.message, 1500)}); err == nil {
				event = jobs.EventInput{Detail: detail}
			}
		}
		snap, err := s.finish(jobs.StateSucceeded, nil, event, &progress)
		if errors.Is(err, jobs.ErrControlIntentWon) {
			return s.finish(jobs.StateCancelled, nil, pluginActionReasonEvent(plugin_system.StopCancelled), nil)
		}
		return snap, err
	case jobs.StateFailed:
		return s.finish(jobs.StateFailed, outcome.failure, jobs.EventInput{}, nil)
	default:
		return s.finish(outcome.state, outcome.failure, pluginActionReasonEvent(outcome.reason), nil)
	}
}

// pluginActionReasonEvent is a terminal event whose detail names why the host
// ended the Job.
func pluginActionReasonEvent(reason string) jobs.EventInput {
	if reason == "" {
		return jobs.EventInput{}
	}
	detail, err := json.Marshal(map[string]string{"reason": reason})
	if err != nil {
		return jobs.EventInput{}
	}
	return jobs.EventInput{Detail: detail}
}

// settleRefused reports whether an answer ends this execution's attempts to publish,
// and it is deliberately narrower than "an error": a refusal by the execution fence,
// by the state machine, or by the Job's absence is final — the outcome cannot be
// recorded and retrying it would be a second outcome — while everything else (a
// locked database, a pool that is briefly exhausted, a version that moved under a
// concurrent command) is the write being refused rather than the outcome being wrong.
func settleRefused(err error) bool {
	switch {
	case err == nil:
		return true
	case errors.Is(err, jobs.ErrStaleExecution),
		errors.Is(err, jobs.ErrIllegalTransition),
		errors.Is(err, jobs.ErrNotFound):
		return true
	default:
		return false
	}
}

// finished reports whether this Job already reached an end state, so a late or
// repeated report writes nothing. The plugin manager's own reporters can fire
// after a handler completed itself, and a second terminal write would either be
// refused or — worse — be a second outcome.
func (s *pluginActionSink) finished() bool {
	return s.settled()
}

// finish ends the Job with one outcome. The event's *type* stays the derived
// terminal one — the timeline says "succeeded", which is what a reader filters
// on — and what the plugin or the host said rides in its bounded detail.
func (s *pluginActionSink) finish(outcome jobs.State, failure *jobs.Failure, event jobs.EventInput, finalProgress *jobs.Progress) (jobs.Snapshot, error) {
	service := s.ctx.JobService()
	if service == nil {
		return jobs.Snapshot{}, nil
	}
	current, err := s.current()
	if err != nil {
		return jobs.Snapshot{}, err
	}
	if err := s.ctx.jobFaults.settlementWrite(); err != nil {
		return jobs.Snapshot{}, err
	}
	if current.State.Terminal() {
		return current, nil
	}
	ended, err := service.Finish(s.ctx.jobDeps(), jobs.FinishRequest{
		ExecutionRef:    s.ref(),
		ExpectedVersion: current.Version,
		Outcome:         outcome,
		FinalProgress:   finalProgress,
		Event:           event,
		Failure:         failure,
	})
	if err == nil {
		s.ctx.announcePluginActionEnd(ended)
	}
	return ended, err
}

// warn records a bounded, optional warning on the Job's timeline. It never
// changes the outcome, which is why it is safe for chatter: the control plane
// reserves capacity for lifecycle and terminal events, so an adapter's warnings
// cannot decide whether a Job may finish.
func (s *pluginActionSink) warn(code, message string) {
	detail, err := json.Marshal(map[string]string{"reason": code, "message": truncateTo(message, 500)})
	if err != nil {
		return
	}
	if err := s.execution.Event(jobs.EventInput{Type: jobs.EventWarning, Detail: detail}); err != nil && !mirrorRefusalIsSilent(err) {
		log.Printf("warning: could not record a warning for job %s: %v", s.execution.JobID, err)
	}
}

// pluginActionHostJobs is the host half of plugin_system's HostJobs seam: it is
// what makes a closure-backed mah.start_job durable.
type pluginActionHostJobs struct {
	ctx *MahresourcesContext
}

// StartClosureJob accepts the Job one closure-backed mah.start_job stands for.
//
// The Job is accepted before the Lua goroutine exists — the work is durable before
// anything runs, the design's acceptance boundary — and it is accepted `queued`,
// so a start_job made while the deployment's budget is full is work that waits for
// a slot rather than a call that raises. It is claimed when it reaches the head of
// its plugin's lane, by this process and by nothing else: the callback is a
// *lua.LFunction in this process's VM, the dispatch loop does not claim this Kind,
// and another process only ever touches a waiting closure to withdraw it once the
// process that started it is provably gone (AdoptWaiting).
//
// The Job is non-replayable: its input is a label and a provenance, not something
// that could be replayed, and recording it as replayable would advertise a Retry
// whose execution could not exist. It records the originating runtime identity, so
// a Job this process leaves behind can be resolved by the next one with proof
// rather than with a guess.
func (h *pluginActionHostJobs) StartClosureJob(request plugin_system.ClosureJobRequest) (*plugin_system.HostJobRef, error) {
	service := h.ctx.JobService()
	if service == nil {
		// No control plane: the plugin manager keeps its in-memory record, which
		// is the behaviour every bare manager has always had.
		return nil, nil
	}
	// The same write-role floor a registered action has (pluginActionRefusal):
	// mah.start_job reaches here from a page, shortcode or slot a guest may be
	// reading, and from a callback whose account has since been deleted or
	// disabled, which resolves to the deny-all identity. Neither may leave a
	// durable Job and background work behind. The zero actor (auth off, init,
	// a schedule with no owner) is a caller nobody made a role claim about.
	if request.ActorUserID != 0 {
		bound := h.ctx.WithPrincipal(h.ctx.principalForPluginActor(request.ActorUserID))
		if err := bound.requireWriteRole("start a plugin job"); err != nil {
			return nil, err
		}
	}
	label := request.Label
	if pm := h.ctx.PluginManager(); pm != nil {
		// Redacted where plugin_system took it, and again here, because the title
		// is what every listing of the Job shows.
		label = pm.RedactPluginSecrets(request.PluginName, label)
	}
	if strings.TrimSpace(label) == "" {
		label = "Plugin background work"
	}

	// Whether this Job announces its own terminal event to the plugin hook feed.
	// A start_job from an after_job_* delivery does not, and neither does one whose
	// parent Job does not: the suppression has to hold down the whole lineage, or
	// a hook that starts work is fed by the completion of the work that work
	// started instead of by its direct child.
	noTerminalHook := request.JobEventDispatch || h.ctx.pluginActionJobIsQuiet(request.ParentJobID)

	handle := download_queue.NewJobID()
	closure := pluginActionJobInput{
		Subtype:        pluginActionSubtypeClosure,
		Plugin:         request.PluginName,
		Label:          truncateTo(label, jobs.MaxTitleBytes),
		Runtime:        plugin_system.CurrentRuntimeIdentity().String(),
		NoTerminalHook: noTerminalHook,
	}
	input, err := json.Marshal(closure)
	if err != nil {
		return nil, err
	}

	var owner *uint
	if request.ActorUserID != 0 {
		id := request.ActorUserID
		owner = &id
	}
	accepted, err := service.Accept(h.ctx.jobDeps(), jobs.Acceptance{
		Kind:        JobKindPluginAction,
		KindVersion: jobPluginActionKindVersion,
		State:       jobs.StateQueued,
		OwnerUserID: owner,
		ActorUserID: owner,
		Origin:      "plugin",
		Title:       truncateTo(label, jobs.MaxTitleBytes),
		Replay:      jobs.ReplayInput{NonReplayable: true},
		LegacyRefs:  []jobs.LegacyRef{{Namespace: PluginActionHandleNamespace, Handle: handle}},
		// Non-replayable work stores no envelope, so there is no input for the
		// Kind's sanitizer to run on at acceptance: the summary is derived here,
		// through the same codec, so it is still one description of one Job and
		// still carries no value the plugin supplied.
		Summary:       pluginActionSummaryOf(input),
		OriginRuntime: closure.Runtime,
	})
	if err != nil {
		return nil, fmt.Errorf("accept the plugin job: %w", err)
	}

	if request.ParentJobID != "" {
		// A child link is how the Job Center shows what started what. It is a
		// best-effort relation: a parent that cannot be linked — it was
		// reconciled away, or it is not visible to this handle — must not stop
		// the work the plugin asked for.
		if err := service.Link(h.ctx.jobDeps(), jobs.LinkRequest{
			Type: jobs.LinkParentChild, FromJobID: request.ParentJobID, ToJobID: accepted.ID,
		}); err != nil {
			log.Printf("warning: could not link plugin job %s to its parent %s: %v",
				accepted.ID, request.ParentJobID, err)
		}
	}

	admission := h.ctx.newPluginActionAdmission(accepted.ID, &closure, nil)
	return admission.hostJobRef(handle, request.ParentJobID), nil
}

// runScheduledOccurrenceJob runs one occurrence of a schedule as a durable Job,
// here, in the caller's goroutine.
//
// It is the scheduler's door, and it is deliberately synchronous: the scheduler
// holds the schedule row's claim for the whole run under the "skip" policy, and
// what that claim is protecting is that one occurrence is in flight at a time.
// The occurrence waits in its plugin's lane like any other plugin work, within the
// dispatch wait, so the row's claim never outlives the budget it was derived from.
//
// The Job is accepted when the occurrence is first admitted — its plugin's turn, a
// job slot and the VM held, and the deployment's budget with room — and not
// before. A tick that cannot get those for the whole dispatch wait did not run and
// leaves the row due for the next tick; a Job accepted before the wait would be
// withdrawn at every such tick, which on a busy deployment is a cancelled Job per
// schedule every tick, pushing people's own finished work out of view.
//
// Started=false means the handler was never entered: the row keeps its claim (the
// caller releases it), and no outcome is recorded. decided, when set, is told once
// whether the occurrence started: true as its handler is entered, false as soon as
// this attempt gives up without entering it.
func (ctx *MahresourcesContext) runScheduledOccurrenceJob(reg plugin_system.ScheduleRegistration, actorUserID uint, overlap string, wait time.Duration, holdClaim bool, decided func(started bool, refusal string)) (pluginActionRun, error) {
	service := ctx.JobService()
	if service == nil {
		return pluginActionRun{}, errors.New("this context has no job control plane installed")
	}
	pm := ctx.PluginManager()
	if pm == nil {
		return pluginActionRun{}, errors.New("the plugin system is not available")
	}

	label := fmt.Sprintf("%s: %s", reg.PluginName, reg.ScheduleID)
	runtime := plugin_system.CurrentRuntimeIdentity().String()
	input, err := json.Marshal(pluginActionJobInput{
		Subtype:     pluginActionSubtypeScheduled,
		Plugin:      reg.PluginName,
		ScheduleID:  reg.ScheduleID,
		Label:       truncateTo(label, jobs.MaxTitleBytes),
		Overlap:     overlap,
		Runtime:     runtime,
		Cancellable: reg.Cancellable,
	})
	if err != nil {
		return pluginActionRun{}, err
	}
	decoded, err := pluginActionInputOf(input)
	if err != nil {
		return pluginActionRun{}, err
	}

	var owner *uint
	if actorUserID != 0 {
		id := actorUserID
		owner = &id
	}
	// The handle is minted now, because it is the id the handler is given and
	// the one the in-memory entry answers to from the start; the Job carries it
	// from its acceptance on.
	handle := download_queue.NewJobID()
	admission := ctx.newPluginActionAdmission("", decoded, ctx.occurrenceActorRefusal)
	admission.acceptAtAdmission(jobs.Acceptance{
		Kind:        JobKindPluginAction,
		KindVersion: jobPluginActionKindVersion,
		State:       jobs.StateQueued,
		OwnerUserID: owner,
		ActorUserID: owner,
		// The origin is the Schedule, not a person: §1's provenance list has an
		// entry for it precisely because "a plugin asked on a timer" is not the
		// same fact as "somebody clicked a button".
		Origin:     "schedule",
		Title:      truncateTo(label, jobs.MaxTitleBytes),
		Replay:     jobs.ReplayInput{Input: input},
		LegacyRefs: []jobs.LegacyRef{{Namespace: PluginActionHandleNamespace, Handle: handle}},
		// The runtime is recorded on the Job, never in a summary a viewer reads.
		OriginRuntime: runtime,
	}, decided)
	return ctx.runOccurrenceThrough(pm, admission, handle, reg, actorUserID, wait, holdClaim)
}

// runQueuedScheduledOccurrence runs one waiting occurrence Job — a Retry's
// successor, which exists before it runs — through its plugin's lane and answers
// what became of it.
//
// It holds no schedule row's claim, so nothing bounds its waits: it waits for its
// plugin, a job slot and the deployment's budget as a queued action does, and
// when this process cannot start it, it stays waiting for one that can
// (pluginActionAdmission.waitsForAnyProcess).
func (ctx *MahresourcesContext) runQueuedScheduledOccurrence(pm *plugin_system.PluginManager, jobID string, reg plugin_system.ScheduleRegistration, actorUserID uint, input *pluginActionJobInput) (pluginActionRun, error) {
	// The operator's authority is rechecked under the claim, immediately before
	// the handler runs, for the same reason a registered action's is: the row was
	// claimed by a scheduler that carries no request, and the operator who enabled
	// the plugin may have been demoted or may have lost access to it since. A
	// materialized occurrence that may no longer run is blocked rather than failed
	// — a person has to decide about it, and a broken schedule would be the wrong
	// thing to report.
	admission := ctx.newPluginActionAdmission(jobID, input, ctx.occurrenceActorRefusal)
	admission.successor = true
	return ctx.runOccurrenceThrough(pm, admission, ctx.pluginActionHandleFor(jobID), reg, actorUserID, 0, false)
}

// runOccurrenceThrough runs one occurrence under its admission and answers what
// became of it.
//
// holdClaim says whether the caller holds the schedule row's claim for the whole
// run, which is a fact about the caller rather than about the row's overlap
// policy: a ticked "skip" run and every manual run hold it, so every wait before
// the handler shares wait, or the claim could lapse under a run still waiting to
// start; a ticked "allow" run advanced and released the row at dispatch, and a
// Retry's successor never claimed it, so the waits for the plugin's own work are
// not bounded, and only the job slot and the admission keep wait as their bound
// when it is not zero.
func (ctx *MahresourcesContext) runOccurrenceThrough(pm *plugin_system.PluginManager, admission *pluginActionAdmission, handle string, reg plugin_system.ScheduleRegistration, actorUserID uint, wait time.Duration, holdClaim bool) (pluginActionRun, error) {
	_, ran, runErr := pm.RunScheduleForHost(reg, actorUserID, wait, holdClaim, admission.hostJobRef(handle, ""))
	if !ran {
		// This attempt never entered the handler, which is the answer a caller
		// waiting to hear whether the run started needs; whatever settling the Job
		// takes below is not.
		admission.decide(false)
	}
	if ran || errors.Is(runErr, plugin_system.ErrHostJobHeld) {
		// Either the handler ran here — RunScheduleForHost blocks until it has
		// finished, so this is the confirmation that its outcome is recorded — or
		// this process was already running the occurrence on another goroutine,
		// whose outcome is the one to report.
		return ctx.awaitPluginActionRun(context.Background(), jobs.Execution{JobID: admission.JobID()})
	}
	return ctx.settleUnstartedOccurrence(admission)
}

// occurrenceActorRefusal is a scheduled occurrence's re-check: whether the
// schedule still declares what the occurrence was accepted with, and whether the
// operator it runs as may still run its plugin's work.
func (ctx *MahresourcesContext) occurrenceActorRefusal(bounded context.Context, execution jobs.Execution, claimed *pluginActionJobInput) (string, error) {
	if claimed.Cancellable {
		if pm := ctx.PluginManager(); pm != nil {
			if reg, found := ctx.pluginScheduleRegistration(pm, claimed.Plugin, claimed.ScheduleID); found && !reg.Cancellable {
				return "registration-changed", nil
			}
		}
	}
	deps := ctx.jobDeps()
	if deps.DB != nil {
		deps.DB = deps.DB.WithContext(bounded)
	}
	return ctx.commandActorRefusalChecked(deps, execution.Access, claimed.Plugin)
}

// settleUnstartedOccurrence ends an occurrence whose handler was never entered
// here.
//
// The Job is withdrawn rather than failed: errJobDidNotStart's doctrine is that a
// full budget or a busy VM is not a plugin's failure, and a Job that ended
// `failed` here would put a failure on the timeline of work that never began. It
// ends `cancelled` with a bounded not-started event, which is what tells the
// scheduler that its row gets its claim back and no outcome is recorded. An
// occurrence another runtime claimed meanwhile is that runtime's, and its outcome
// is what this answers — whether it is still running or already over, because a
// run that happened elsewhere is still this row's run. One the claim blocked
// stays as it was left.
//
// What this process did under its own claim is known without reading the Job,
// whose state may not show it yet. An occurrence it refused or failed before the
// handler ran did not start, and the write recording why lands on its own. One
// whose claim it gave back is withdrawn once the claim is back in the queue. One
// it was granted too late to run holds that claim, heartbeated, until the
// withdrawal lands, so the withdrawal is retried until it does.
func (ctx *MahresourcesContext) settleUnstartedOccurrence(admission *pluginActionAdmission) (pluginActionRun, error) {
	jobID := admission.JobID()
	run := pluginActionRun{JobID: jobID}
	if jobID == "" {
		// Never admitted, so never accepted: there is nothing to withdraw.
		run.Refused = admission.refusedBeforeAcceptance()
		return run, nil
	}
	if admission.waitsForAnyProcess() {
		// A Retry's successor is left waiting, as a queued action is: its claim,
		// if it had one, went back to the queue with NotStarted.
		return run, nil
	}
	if execution, admitted := admission.admitted(); admitted {
		ctx.settlePluginActionWhile(execution.JobID, jobs.StateRunning, func() error {
			return ctx.withdrawPluginActionJob(execution, "not-started", "the plugin's execution budget or VM stayed busy")
		})
		return run, nil
	}
	if admission.endedByItself() {
		return run, nil
	}
	withdraw := func() {
		ctx.settlePluginActionWhile(jobID, jobs.StateQueued, func() error {
			return ctx.withdrawPluginActionJob(jobs.Execution{JobID: jobID}, "not-started",
				"the plugin's execution budget or VM stayed busy")
		})
	}
	if admission.stillReturning() {
		admission.afterReturn(withdraw)
		return run, nil
	}
	snap, err := ctx.JobService().Get(ctx.jobDeps(), jobs.Access{Administrator: true}, jobID)
	if err != nil {
		// Where the occurrence stands could not be read. It did not start here,
		// so it is withdrawn once it can be: a withdrawal only applies to a Job
		// still waiting, and one another runtime has claimed is left to it.
		log.Printf("warning: could not read the unstarted occurrence %s; withdrawing it once it can be: %v", jobID, err)
		go withdraw()
		return run, nil
	}
	switch {
	case snap.State == jobs.StateQueued:
		withdraw()
		return run, nil
	case snap.State == jobs.StateRunning, snap.State.Terminal():
		return ctx.awaitPluginActionRun(context.Background(), jobs.Execution{JobID: jobID})
	default:
		return run, nil
	}
}

// startPluginActionHeartbeat keeps one host-side execution's claim alive for as
// long as it runs, and is what the control plane's own runtime does for the
// executions it dispatches.
//
// It stops when the Job leaves running — the heartbeat is refused by the token
// fence once the Job is finished or released — or when the returned stop is
// called, which is how a claim given back before it ran stops renewing at once.
func (ctx *MahresourcesContext) startPluginActionHeartbeat(execution jobs.Execution) (stop func()) {
	service := ctx.JobService()
	if service == nil || execution.ExecutionToken == "" {
		return func() {}
	}
	lease := ctx.pluginActionLease()
	interval := lease / jobRuntimeHeartbeatDivisor
	if interval < minJobRuntimeHeartbeatInterval {
		interval = minJobRuntimeHeartbeatInterval
	}
	ref := jobs.ExecutionRef{JobID: execution.JobID, ExecutionToken: execution.ExecutionToken}
	stopped := make(chan struct{})
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		intents := time.NewTicker(queueJobIntentPollInterval)
		defer intents.Stop()
		for {
			select {
			case <-stopped:
				return
			case <-intents.C:
				if !ctx.deliverPluginActionCancel(execution.JobID) {
					// The Job has left running, so there is no handler left to
					// stop. The heartbeat itself goes on until its own answer
					// says the claim is over: a quarantined claim is still this
					// execution's to renew.
					intents.Stop()
				}
				continue
			case <-ticker.C:
			}
			err := service.Heartbeat(ctx.jobDeps(), ref, lease)
			if err == nil {
				continue
			}
			if errors.Is(err, jobs.ErrStaleExecution) {
				// The Job is no longer this execution's: it finished, or it was
				// reconciled away. Either way there is nothing left to renew.
				return
			}
			log.Printf("warning: heartbeat for plugin job %s failed: %v", execution.JobID, err)
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { close(stopped) }) }
}

// deliverPluginActionCancel stops this process's handler of one Job when a
// cancellation is waiting on the Job. It is how a Cancel reaches a handler whose
// command was run by another process: the intent is durable, and the process that
// holds the execution reads it on the heartbeat's schedule. A read that fails
// is asked again on the next tick.
//
// It answers false once the Job is known to have left running, so its caller can
// stop asking.
func (ctx *MahresourcesContext) deliverPluginActionCancel(jobID string) bool {
	pm := ctx.PluginManager()
	service := ctx.JobService()
	if pm == nil || service == nil {
		return false
	}
	snap, err := service.Get(ctx.jobDeps(), jobs.Access{Administrator: true}, jobID)
	switch {
	case err != nil:
		return true
	case snap.State != jobs.StateRunning:
		return false
	case snap.ControlIntent == jobs.ControlIntentCancel:
		pm.StopHostJob(jobID)
	}
	return true
}

// pluginActionLease is the definition's own lease, so a heartbeat renews exactly
// what the claim took.
func (ctx *MahresourcesContext) pluginActionLease() time.Duration {
	adapter := pluginActionAdapter{ctx: ctx}
	return adapter.Definition().EffectiveLease()
}

// pluginActionOwner is the user a plugin execution is attributed to: the actor
// the Job acts as, because the panel and the legacy listing both filter on the
// submitter and a retry or an occurrence runs as whoever the Job records.
func (ctx *MahresourcesContext) pluginActionOwner(execution jobs.Execution) *uint {
	if execution.Access.UserID == 0 {
		return nil
	}
	owner := execution.Access.UserID
	return &owner
}

// blockPluginActionJob records that one plugin-action Job cannot run and what
// has to change. The reason is a bounded code rather than an error's text, for
// the reason the queue bridge gives: only the Kind knows what in its own error is
// safe, and this lands on a timeline a reader searches.
func (ctx *MahresourcesContext) blockPluginActionJob(execution jobs.Execution, reason string) error {
	service := ctx.JobService()
	if service == nil {
		return nil
	}
	current, err := service.Get(ctx.jobDeps(), jobs.Access{Administrator: true}, execution.JobID)
	if err != nil {
		return err
	}
	if current.State.Terminal() || current.State == jobs.StateBlocked {
		return nil
	}
	if current.ControlIntent == jobs.ControlIntentCancel {
		return ctx.endWonCancellation(execution, current)
	}
	detail, err := json.Marshal(map[string]string{"reason": reason})
	if err != nil {
		return err
	}
	_, err = service.Transition(ctx.jobDeps(), jobs.Transition{
		JobID:           execution.JobID,
		ExpectedVersion: current.Version,
		ExecutionToken:  execution.ExecutionToken,
		To:              jobs.StateBlocked,
		Event:           jobs.EventInput{Type: jobs.EventBlocked, Detail: detail},
	})
	if settleRefused(err) {
		return nil
	}
	return err
}

// endWonCancellation ends, cancelled, a Job whose handler never entered and whose
// cancellation a person has won, read as current. A write that would block, fail
// or return such a Job makes this one instead: the cancellation is the outcome
// the person was told they would get, and a Job left blocked with it would have
// to be cancelled again. The write is guarded by current's version and the
// execution's token, as the write it replaces is.
func (ctx *MahresourcesContext) endWonCancellation(execution jobs.Execution, current jobs.Snapshot) error {
	ended, err := ctx.JobService().Finish(ctx.jobDeps(), jobs.FinishRequest{
		ExecutionRef:    jobs.ExecutionRef{JobID: execution.JobID, ExecutionToken: execution.ExecutionToken},
		ExpectedVersion: current.Version,
		Outcome:         jobs.StateCancelled,
		Event:           pluginActionReasonEvent(plugin_system.StopCancelled),
	})
	if err == nil {
		ctx.announcePluginActionEnd(ended)
	}
	if settleRefused(err) {
		return nil
	}
	return err
}

// failPluginActionJob ends one plugin-action Job whose execution could not begin,
// with a bounded failure the control plane can aggregate on.
func (ctx *MahresourcesContext) failPluginActionJob(execution jobs.Execution, code, message string) error {
	service := ctx.JobService()
	if service == nil {
		return nil
	}
	current, err := service.Get(ctx.jobDeps(), jobs.Access{Administrator: true}, execution.JobID)
	if err != nil {
		return err
	}
	if current.State.Terminal() {
		return nil
	}
	if current.ControlIntent == jobs.ControlIntentCancel {
		return ctx.endWonCancellation(execution, current)
	}
	ended, err := service.Finish(ctx.jobDeps(), jobs.FinishRequest{
		ExecutionRef:    jobs.ExecutionRef{JobID: execution.JobID, ExecutionToken: execution.ExecutionToken},
		ExpectedVersion: current.Version,
		Outcome:         jobs.StateFailed,
		Failure:         &jobs.Failure{Code: code, Class: jobs.FailureClassDependency, Message: message},
	})
	if err == nil {
		ctx.announcePluginActionEnd(ended)
	}
	if !settleRefused(err) {
		return err
	}
	return nil
}

// withdrawPluginActionJob ends one materialized execution that never began.
//
// It is `cancelled` rather than `failed` on purpose: nothing the plugin did
// failed, the tick could not get a slot or the VM, and recording a failure would
// put an accusation on the plugin's timeline for work it never entered. The phase
// and the event name the reason, which is what lets a caller — the scheduler —
// tell "not this time" from "ran and ended".
func (ctx *MahresourcesContext) withdrawPluginActionJob(execution jobs.Execution, phase, reason string) error {
	service := ctx.JobService()
	if service == nil {
		return nil
	}
	current, err := service.Get(ctx.jobDeps(), jobs.Access{Administrator: true}, execution.JobID)
	if err != nil {
		return err
	}
	if current.State.Terminal() {
		return nil
	}
	// The phase rides on the final progress, in the terminal transition itself:
	// it is what a reader and the list's phase label see to tell "never started"
	// from "cancelled while running", and a phase written beforehand would be
	// reset by the transition that ends the Job.
	detail, err := json.Marshal(map[string]string{"reason": phase, "message": truncateTo(reason, 500)})
	if err != nil {
		return err
	}
	ended, err := service.Finish(ctx.jobDeps(), jobs.FinishRequest{
		ExecutionRef:    jobs.ExecutionRef{JobID: execution.JobID, ExecutionToken: execution.ExecutionToken},
		ExpectedVersion: current.Version,
		Outcome:         jobs.StateCancelled,
		FinalProgress:   &jobs.Progress{Phase: phase, Message: truncateTo(reason, jobs.MaxProgressMessageBytes)},
		Event:           jobs.EventInput{Type: pluginActionNotStartedEvent, Detail: detail},
	})
	if err == nil {
		ctx.announcePluginActionEnd(ended)
	}
	if settleRefused(err) {
		return nil
	}
	return err
}

// pluginActionHandleFor answers the legacy handle one Job carries, so the
// in-memory panel entry and the durable Job answer to the same id.
func (ctx *MahresourcesContext) pluginActionHandleFor(jobID string) string {
	handle, err := ctx.jobHandleFor(jobID, PluginActionHandleNamespace)
	if err != nil {
		log.Printf("warning: could not read the legacy id of plugin job %s: %v", jobID, err)
		return ""
	}
	return handle
}

// pluginScheduleRegistration finds one live schedule registration by name.
func (ctx *MahresourcesContext) pluginScheduleRegistration(pm *plugin_system.PluginManager, pluginName, scheduleID string) (plugin_system.ScheduleRegistration, bool) {
	for _, candidate := range pm.DeclaredSchedules(pluginName) {
		if candidate.ScheduleID == scheduleID {
			return candidate, true
		}
	}
	return plugin_system.ScheduleRegistration{}, false
}

// pluginActionSummaryOf derives the sanitized summary from the already-validated
// input, through the codec, so the summary a listing searches and the input an
// execution opens are one description of one Job.
func pluginActionSummaryOf(input json.RawMessage) json.RawMessage {
	sanitized, err := pluginActionJobCodec().Sanitize(input)
	if err != nil {
		return nil
	}
	return sanitized
}

// pluginActionJobIsQuiet reports whether an already-accepted Job carries the
// causal-suppression flag, read from its sanitized summary so no envelope has to
// be opened for it. A Job that cannot be read is not quiet: suppression has to be
// proved, and a Job nobody can read is one this process cannot claim to have
// covered.
func (ctx *MahresourcesContext) pluginActionJobIsQuiet(jobID string) bool {
	if ctx == nil || jobID == "" {
		return false
	}
	service := ctx.JobService()
	if service == nil {
		return false
	}
	snap, err := service.Get(ctx.jobDeps(), jobs.Access{Administrator: true}, jobID)
	if err != nil {
		return false
	}
	return pluginActionJobIsQuietOf(snap.Summary)
}

// pluginActionJobIsQuietOf reads the causal-suppression flag out of a summary.
func pluginActionJobIsQuietOf(summary json.RawMessage) bool {
	if len(summary) == 0 {
		return false
	}
	var decoded pluginActionSummary
	if err := json.Unmarshal(summary, &decoded); err != nil {
		return false
	}
	return decoded.NoTerminalHook
}

// pluginActionSubtypeOf reads the subtype out of a sanitized summary. An
// unreadable summary yields an empty subtype, which matches no executor.
func pluginActionSubtypeOf(summary json.RawMessage) string {
	decoded, ok := pluginActionSummaryDecoded(summary)
	if !ok {
		return ""
	}
	return decoded.Subtype
}

// pluginActionSummaryDecoded reads a sanitized summary whole. An unreadable or
// absent summary is reported as not-decoded rather than as a zero value, so a
// caller cannot mistake "nothing to read" for "read, and it named no plugin".
func pluginActionSummaryDecoded(summary json.RawMessage) (pluginActionSummary, bool) {
	if len(summary) == 0 {
		return pluginActionSummary{}, false
	}
	var decoded pluginActionSummary
	if err := json.Unmarshal(summary, &decoded); err != nil {
		return pluginActionSummary{}, false
	}
	return decoded, true
}

// accessUserID reads the acting user id out of an execution's access. A zero id
// is the host itself, which is the identity every actorless execution runs as.
func accessUserID(access jobs.Access) uint {
	return access.UserID
}

// actionJobTerminal reports whether one in-memory plugin execution has finished.
// The statuses are plugin_system's own spellings, which the compatibility
// projection keeps.
func actionJobTerminal(status string) bool {
	switch status {
	case "completed", "failed", "cancelled":
		return true
	default:
		return false
	}
}

// truncateTo keeps a plugin-supplied string inside one bounded column, cutting on
// a byte boundary and marking the cut so a reader is not misled about where the
// text ended.
func truncateTo(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	const marker = "... (truncated)"
	if limit <= len(marker) {
		return value[:limit]
	}
	return value[:limit-len(marker)] + marker
}

// ProjectActionJob answers one plugin-action Job's legacy row from the durable record.
//
// The route that answers a plugin action by handle reads the plugin manager's registry,
// which is this process's memory: it holds the executions this process started and is
// empty after a restart. A submission accepted for a runtime with no capacity starts no
// execution anywhere, so that lookup found nothing and the client was told 404 for work
// the server itself had just named and answered an id for. The durable Job is the thing
// that outlives all of that, and this is the projection of it into the row shape the
// legacy route serializes.
//
// Visibility is the canonical read's: a handle that resolves to a Job this principal may
// not see is answered exactly as a handle that names nothing, which is what the handler
// already does with the owner it gets back.
func (ctx *MahresourcesContext) ProjectActionJob(handle string) (*plugin_system.ActionJob, error) {
	projected, err := ctx.ResolveJobHandle(PluginActionHandleNamespace, handle)
	if err != nil {
		return nil, err
	}
	if projected.Kind != JobKindPluginAction {
		return nil, fmt.Errorf("%w: %s", jobs.ErrNotFound, handle)
	}
	job := projectActionJobSnapshot(projected, handle)
	outputs, err := ctx.JobService().Outputs(ctx.jobDeps(), ctx.jobAccess(), projected.ID)
	if err != nil {
		return nil, err
	}
	for _, output := range outputs {
		if output.Key != "result" || output.Type != jobs.OutputTypeSummary || output.Availability != jobs.OutputAvailable {
			continue
		}
		// The result as the Job API offers it, redirect included or not.
		offered, shown, err := ctx.offeredJobOutputs(ctx.JobService(), []jobOutputOf{{Snapshot: projected, Output: output}})
		if err != nil {
			return nil, err
		}
		var result map[string]any
		if shown[0] && json.Unmarshal(offered[0].Reference, &result) == nil {
			job.Result = result
		}
		break
	}
	return job, nil
}

// ProjectActionJobs answers the rows a legacy action-event init can currently
// name. It joins current durable handles to visible Jobs in one filtered read,
// so expired history and other owners' work never cause per-handle lookups. The
// handle table already points at the current leaf, so an in-memory ancestor
// cannot become authorization for a successor the viewer cannot see.
func (ctx *MahresourcesContext) ProjectActionJobs() ([]*plugin_system.ActionJob, error) {
	if ctx == nil || ctx.JobService() == nil {
		return nil, fmt.Errorf("jobs: this context has no job control plane installed")
	}
	cutoff := time.Now().UTC().Add(-time.Hour)
	access := ctx.jobAccess()
	query := ctx.db.Table("job_legacy_handles").
		Select("jobs.*, job_legacy_handles.handle AS action_handle").
		Joins("JOIN jobs ON jobs.id = job_legacy_handles.job_id").
		Where("job_legacy_handles.namespace = ?", PluginActionHandleNamespace).
		Where("jobs.kind = ?", JobKindPluginAction).
		Where("(jobs.state NOT IN ? OR jobs.finished_at >= ?)",
			[]string{string(jobs.StateSucceeded), string(jobs.StateFailed), string(jobs.StateCancelled), string(jobs.StateInterrupted)}, cutoff)
	query = query.Where("(job_legacy_handles.cleared_job_id IS NULL OR job_legacy_handles.cleared_job_id <> jobs.id)")
	if !access.Administrator {
		// Keep the same durable owner/admin visibility predicate as jobs.Get/List,
		// applied before any history rows are materialized for this SSE connection.
		query = query.Where("jobs.visibility_class = ? AND jobs.owner_user_id = ?",
			string(jobs.VisibilityOwner), access.UserID)
	}
	type projectionRow struct {
		models.Job `gorm:"embedded"`
		Handle     string `gorm:"column:action_handle"`
	}
	var candidates []projectionRow
	if err := query.Order("job_legacy_handles.handle asc").Scan(&candidates).Error; err != nil {
		return nil, fmt.Errorf("application_context: list visible plugin action handles: %w", err)
	}
	results := make(map[string]map[string]any)
	if len(candidates) > 0 {
		jobIDs := make([]string, 0, len(candidates))
		for _, candidate := range candidates {
			jobIDs = append(jobIDs, candidate.Job.ID)
		}
		var outputs []models.JobOutput
		if err := ctx.db.Where("job_id IN ? AND key = ? AND type = ? AND availability = ?",
			jobIDs, "result", jobs.OutputTypeSummary, string(jobs.OutputAvailable)).
			Select("job_id", "reference").Find(&outputs).Error; err != nil {
			return nil, fmt.Errorf("application_context: read visible plugin action results: %w", err)
		}
		// Each result as the Job API offers it, projected together so the
		// entities their redirects name are read once per entity type.
		snapshots := make(map[string]jobs.Snapshot, len(candidates))
		for _, candidate := range candidates {
			snapshots[candidate.Job.ID] = pluginActionSnapshotFromModel(candidate.Job)
		}
		items := make([]jobOutputOf, 0, len(outputs))
		for _, output := range outputs {
			items = append(items, jobOutputOf{Snapshot: snapshots[output.JobID], Output: jobs.Output{
				Key: "result", Type: jobs.OutputTypeSummary, Availability: jobs.OutputAvailable,
				Reference: json.RawMessage(output.Reference),
			}})
		}
		offered, shown, err := ctx.offeredJobOutputs(ctx.JobService(), items)
		if err != nil {
			return nil, err
		}
		for i, output := range outputs {
			var result map[string]any
			if shown[i] && json.Unmarshal(offered[i].Reference, &result) == nil {
				results[output.JobID] = result
			}
		}
	}
	rows := make([]*plugin_system.ActionJob, 0, len(candidates))
	for _, candidate := range candidates {
		row := projectActionJobSnapshot(pluginActionSnapshotFromModel(candidate.Job), candidate.Handle)
		row.Result = results[candidate.Job.ID]
		rows = append(rows, row)
	}
	return rows, nil
}

// ClearPluginActionHandle records that a legacy action handle was cleared from
// the old jobs panel, but only while it still names the exact terminal Job the
// in-memory manager removed. Retry moves JobID while leaving ClearedJobID on its
// ancestor, so a successor remains addressable and appears in the next init.
func (ctx *MahresourcesContext) ClearPluginActionHandle(handle, removedCanonicalID string) (bool, error) {
	if ctx == nil || ctx.JobService() == nil || handle == "" || removedCanonicalID == "" {
		return false, nil
	}
	service := ctx.JobService()
	access := ctx.jobAccess()
	const maxAttempts = 8
	for attempt := 0; attempt < maxAttempts; attempt++ {
		cleared := false
		err := ctx.db.Transaction(func(tx *gorm.DB) error {
			// Take the write lock before the first read. Besides serializing with
			// Retry's handle movement on PostgreSQL, SQLite cannot promote a stale
			// read snapshot to a writer after another transaction commits. Restricting
			// the no-op update to the removed target also makes a concurrent Retry a
			// clean no-op here instead of clearing its successor.
			locked := tx.Model(&models.JobLegacyHandle{}).
				Where("namespace = ? AND handle = ? AND job_id = ?", PluginActionHandleNamespace, handle, removedCanonicalID).
				UpdateColumn("handle", gorm.Expr("handle"))
			if locked.Error != nil {
				return fmt.Errorf("application_context: lock plugin action handle to clear: %w", locked.Error)
			}
			if locked.RowsAffected == 0 {
				return nil
			}

			var row models.JobLegacyHandle
			err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("namespace = ? AND handle = ?", PluginActionHandleNamespace, handle).
				First(&row).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			if err != nil {
				return fmt.Errorf("application_context: load plugin action handle to clear: %w", err)
			}
			// The manager may still hold an ancestor after Retry has already moved
			// the durable handle. Never apply that clear to whatever the handle means
			// now, even if the successor has also reached a terminal state.
			if row.JobID != removedCanonicalID {
				return nil
			}
			current, err := service.Get(ctx.jobDepsWithDB(tx), access, row.JobID)
			if errors.Is(err, jobs.ErrNotFound) {
				return nil
			}
			if err != nil {
				return fmt.Errorf("application_context: authorize plugin action handle clear: %w", err)
			}
			if current.Kind != JobKindPluginAction || !current.State.Terminal() {
				return nil
			}
			result := tx.Model(&models.JobLegacyHandle{}).
				Where("namespace = ? AND handle = ? AND job_id = ?", PluginActionHandleNamespace, handle, removedCanonicalID).
				Updates(map[string]any{"cleared_job_id": removedCanonicalID, "updated_at": time.Now().UTC()})
			if result.Error != nil {
				return fmt.Errorf("application_context: mark plugin action handle cleared: %w", result.Error)
			}
			cleared = result.RowsAffected == 1
			return nil
		})
		if err == nil {
			return cleared, nil
		}
		if ctx.db.Dialector.Name() != "sqlite" || !pluginActionHandleClearLockError(err) || attempt+1 == maxAttempts {
			return false, err
		}
		// SQLITE_LOCKED can be returned without waiting on SQLite's busy timeout.
		// Retry the entire transaction so each attempt gets a fresh snapshot.
		time.Sleep(time.Duration(5*(1<<attempt)) * time.Millisecond)
	}
	panic("unreachable")
}

func pluginActionHandleClearLockError(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "database table is locked") ||
		strings.Contains(message, "database is locked") ||
		strings.Contains(message, "database is busy")
}

// ClearVisibleTerminalPluginActionHandles clears current terminal targets the
// caller may see, including rows accepted by another process whose local
// PluginManager has no entry. ProjectActionJobs filters visibility, expiry and
// the target-bound clear marker in one joined query; each marker write then
// locks and compares the exact canonical target so a concurrent Retry cannot
// clear its successor.
func (ctx *MahresourcesContext) ClearVisibleTerminalPluginActionHandles() ([]string, error) {
	rows, err := ctx.ProjectActionJobs()
	if err != nil {
		return nil, err
	}
	cleared := make([]string, 0)
	for _, row := range rows {
		if !plugin_system.ActionJobStatusEnded(row.Status) {
			continue
		}
		marked, err := ctx.ClearPluginActionHandle(row.ID, row.CanonicalJobID)
		if err != nil {
			return nil, err
		}
		if marked {
			cleared = append(cleared, row.ID)
		}
	}
	return cleared, nil
}

func pluginActionSnapshotFromModel(row models.Job) jobs.Snapshot {
	snapshot := jobs.Snapshot{
		ID:          row.ID,
		Kind:        row.Kind,
		KindVersion: row.KindVersion,
		State:       jobs.State(row.State),
		Phase:       row.Phase,
		Title:       row.Title,
		Summary:     json.RawMessage(row.Summary),
		OwnerUserID: row.OwnerUserID,
		AcceptedAt:  row.AcceptedAt,
		Progress: jobs.Progress{
			Phase:     row.Phase,
			Completed: row.ProgressCompleted,
			Total:     row.ProgressTotal,
			Unit:      row.ProgressUnit,
			Message:   row.ProgressMessage,
			ETA:       row.ProgressETA,
		},
	}
	if row.FailureCode != "" || row.FailureClass != "" || row.FailureMessage != "" || row.FailureDiagnosticRef != "" {
		snapshot.Failure = &jobs.Failure{
			Code: row.FailureCode, Class: row.FailureClass,
			Message: row.FailureMessage, DiagnosticRef: row.FailureDiagnosticRef,
		}
	}
	return snapshot
}

func projectActionJobSnapshot(projected jobs.Snapshot, handle string) *plugin_system.ActionJob {
	summary, _ := pluginActionSummaryDecoded(projected.Summary)

	progress := projected.Progress
	message := progress.Message
	percent := 0
	if projected.State == jobs.StateSucceeded {
		// A successful durable Job is complete even when its last reported
		// progress snapshot was a partial milestone. The legacy ActionJob shape
		// has no separate outcome progress state, so preserve its 100% completion
		// contract in this projection.
		percent = 100
	} else if progress.Total != nil && *progress.Total > 0 && progress.Completed != nil {
		percent = int(*progress.Completed * 100 / *progress.Total)
	}
	if projected.Failure != nil && message == "" {
		message = projected.Failure.Message
	}
	if message == "" {
		message = projected.Phase
	}

	entityType := summary.EntityType
	if entityType == "" && summary.Subtype == pluginActionSubtypeScheduled {
		entityType = "custom"
	}
	actionID := summary.Action
	if summary.Subtype == pluginActionSubtypeScheduled {
		actionID = "schedule:" + summary.ScheduleID
	}
	label := projected.Title
	if label == "" {
		label = pluginActionJobName(&pluginActionJobInput{
			Subtype: summary.Subtype, Plugin: summary.Plugin,
			Action: summary.Action, ScheduleID: summary.ScheduleID,
		})
	}

	job := plugin_system.ProjectedActionJob{
		Handle:         handle,
		CanonicalJobID: projected.ID,
		Plugin:         summary.Plugin,
		ActionID:       actionID,
		Label:          label,
		EntityType:     entityType,
		Status:         actionJobStatusFromState(projected.State),
		Progress:       percent,
		Message:        truncateTo(message, jobs.MaxProgressMessageBytes),
		Owner:          projected.OwnerUserID,
		CreatedAt:      projected.AcceptedAt,
	}.ActionJob()
	job.EntityID = summary.EntityID
	return job
}

// actionJobStatusFromState maps a normalized Job state onto the panel's own plugin-job
// vocabulary, which is what every legacy consumer switches on.
func actionJobStatusFromState(state jobs.State) string {
	switch state {
	case jobs.StateSucceeded:
		return "completed"
	case jobs.StateCancelled:
		return "cancelled"
	case jobs.StateFailed, jobs.StateInterrupted:
		return "failed"
	case jobs.StateRunning:
		return "running"
	case jobs.StatePaused, jobs.StateBlocked:
		return "paused"
	default:
		return "pending"
	}
}
