package api_handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mahresources/application_context"
	"mahresources/auth"
	"mahresources/constants"
	"mahresources/models"
	"mahresources/plugin_system"
	"mahresources/server/http_utils"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/gorilla/mux"
)

type pluginListItem struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
	Settings    any    `json:"settings,omitempty"`
	Values      any    `json:"values,omitempty"`

	// Legacy is true for a plugin that declares no manifest at all: it keeps
	// the full mah surface, which is why Capabilities below lists everything.
	Legacy     bool `json:"legacy"`
	APIVersion int  `json:"api_version,omitempty"`

	// Capabilities is the effective set (db:write implies db:read), and
	// CapabilityLabels is the human sentence for each one, so an operator reads
	// a described power rather than a slug.
	Capabilities     []string          `json:"capabilities"`
	CapabilityLabels map[string]string `json:"capability_labels"`

	// OptionalCapabilities is what the plugin can do without, with what became of
	// each. UnknownOptional names those this server does not know.
	OptionalCapabilities []plugin_system.OptionalCapability `json:"optional_capabilities,omitempty"`
	UnknownOptional      []string                           `json:"unknown_optional_capabilities,omitempty"`

	// Network is the declared egress allowlist in canonical display form. An
	// empty list means "any public host" — the broadest policy, not the absence
	// of network access.
	Network           []string `json:"network,omitempty"`
	AllowPrivateHosts bool     `json:"allow_private_hosts"`

	Dependencies []string `json:"dependencies,omitempty"`

	// MinAppVersion is informational only: it is parsed and displayed, never
	// enforced.
	MinAppVersion string `json:"min_app_version,omitempty"`

	// Source is where a git-installed plugin came from; absent for a plugin
	// placed in the plugin directory by hand. Update is the newer version the
	// last check found, with what it asks for beyond the stored consent.
	Source *pluginSourceJSON `json:"source,omitempty"`
	Update *pluginUpdateJSON `json:"update,omitempty"`
}

// pluginSourceReader is the optional capability the manage listing uses to
// report git sources, kept optional so a context without it still lists.
type pluginSourceReader interface {
	PluginSources() (map[string]models.PluginSource, error)
	PluginUpdatePreview(name string) *application_context.PluginUpdatePreview
}

// capabilityLabels maps each capability to its human sentence, skipping any
// that has no label.
func capabilityLabels(caps []string) map[string]string {
	labels := make(map[string]string, len(caps))
	for _, c := range caps {
		if label, ok := plugin_system.CapabilityLabels[c]; ok {
			labels[c] = label
		}
	}
	return labels
}

func GetPluginsManageHandler(ctx PluginAPIContext) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		pm := ctx.PluginManager()
		if pm == nil {
			w.Header().Set("Content-Type", constants.JSON)
			_ = json.NewEncoder(w).Encode([]pluginListItem{})
			return
		}

		discovered := pm.DiscoveredPlugins()
		states, _ := ctx.GetPluginStates()

		stateMap := make(map[string]struct {
			enabled  bool
			settings string
			grants   string
		})
		for _, s := range states {
			stateMap[s.PluginName] = struct {
				enabled  bool
				settings string
				grants   string
			}{s.Enabled, s.SettingsJSON, s.GrantsJSON}
		}

		sourceReader, _ := ctx.(pluginSourceReader)
		var sources map[string]models.PluginSource
		if sourceReader != nil {
			sources, _ = sourceReader.PluginSources()
		}

		var items []pluginListItem
		for _, dp := range discovered {
			// An unreadable record reads as one that decided nothing.
			record, _, _ := plugin_system.ParseGrants(stateMap[dp.Name].grants)
			caps := dp.Manifest.Capabilities().Sorted()
			if stateMap[dp.Name].enabled {
				caps = dp.Manifest.CapabilitiesUnder(record).Sorted()
			}
			item := pluginListItem{
				Name:              dp.Name,
				Version:           dp.Version,
				Description:       dp.Description,
				Settings:          dp.Settings,
				Legacy:            !dp.Manifest.Declared,
				APIVersion:        dp.Manifest.APIVersion,
				Capabilities:      caps,
				CapabilityLabels:  capabilityLabels(caps),
				Network:           dp.Manifest.NetworkDisplay(),
				AllowPrivateHosts: dp.Manifest.AllowPrivateHosts,
				Dependencies:      dp.Manifest.Dependencies,
				MinAppVersion:     dp.Manifest.MinAppVersion,

				OptionalCapabilities: plugin_system.OptionalCapabilities(dp.Manifest, record),
				UnknownOptional:      dp.Manifest.UnknownOptional,
			}
			if src, ok := sources[dp.Name]; ok {
				item.Source = newPluginSourceJSON(src)
				if src.CandidateCommit != "" {
					item.Update = newPluginUpdateJSON(sourceReader.PluginUpdatePreview(dp.Name))
				}
			}
			if s, ok := stateMap[dp.Name]; ok {
				item.Enabled = s.enabled
				if s.settings != "" {
					var vals map[string]any
					if err := json.Unmarshal([]byte(s.settings), &vals); err == nil {
						item.Values = vals
					}
				}
			}
			items = append(items, item)
		}

		w.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(w).Encode(items)
	}
}

// optionalDecisionReader is the optional capability the enable handler uses to
// say what became of a plugin's optional capabilities.
type optionalDecisionReader interface {
	PluginOptionalCapabilities(name string) []plugin_system.OptionalCapability
}

// confirmCommandsURL is the page that asks for the command acknowledgement. It
// hands on what the enable decided about optional capabilities, so that the
// second form does not decide it anew.
func confirmCommandsURL(name string, opts application_context.PluginEnableOptions) string {
	target := "/plugins/manage?confirm_commands=" + url.QueryEscape(name)
	if opts.DecideOptional {
		target += "&optional="
		for _, capability := range opts.Optional {
			target += "&optional=" + url.QueryEscape(capability)
		}
	}
	return target
}

func GetPluginEnableHandler(ctx PluginEnableContext) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		if !parseRequestForm(w, r) {
			return
		}
		name := strings.TrimSpace(r.FormValue("name"))
		if name == "" {
			http_utils.HandleError(
				fmt.Errorf("missing plugin name"),
				w, r, http.StatusBadRequest,
			)
			return
		}

		opts := application_context.PluginEnableOptions{
			ConfirmCommands:     isTruthyFormValue(r.FormValue("confirm_commands")),
			CommandsFingerprint: strings.TrimSpace(r.FormValue("commands_fingerprint")),
			GrantsFingerprint:   strings.TrimSpace(r.FormValue("grants_fingerprint")),
		}
		// Present and empty is a decision too: a browser sends nothing for an
		// unticked box, so the form carries the field once without a value.
		optional, decides := r.Form["optional"]
		opts.DecideOptional = decides
		for _, capability := range optional {
			if capability = strings.TrimSpace(capability); capability != "" {
				opts.Optional = append(opts.Optional, capability)
			}
		}
		if !accountStillValid(w, r) {
			return
		}
		if err := ctx.SetPluginEnabledWithOptions(name, true, opts); err != nil {
			var confirmation *plugin_system.CommandConfirmationError
			if errors.As(err, &confirmation) {
				if http_utils.RequestAcceptsHTML(r) {
					http.Redirect(w, r, confirmCommandsURL(name, opts), http.StatusSeeOther)
					return
				}
				w.Header().Set("Content-Type", constants.JSON)
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error":                       plugin_system.ErrCommandConfirmationRequired.Error(),
					"requiresCommandConfirmation": true,
					"commands":                    confirmation.Commands,
				})
				return
			}
			status := http.StatusBadRequest
			if errors.Is(err, plugin_system.ErrCommandsChangedSinceReview) {
				// Show the confirmation again, with the commands as they are now.
				if http_utils.RequestAcceptsHTML(r) {
					http.Redirect(w, r, confirmCommandsURL(name, opts), http.StatusSeeOther)
					return
				}
				status = http.StatusConflict
			}
			if errors.Is(err, plugin_system.ErrPermissionsChangedSinceReview) ||
				errors.Is(err, application_context.ErrPluginStateChangeInProgress) {
				status = http.StatusConflict
			}
			http_utils.HandleError(err, w, r, status)
			return
		}

		details := map[string]any{"enabled": true}
		response := map[string]any{"ok": true, "name": name, "enabled": true}
		if reader, ok := ctx.(optionalDecisionReader); ok {
			if capabilities := reader.PluginOptionalCapabilities(name); len(capabilities) > 0 {
				response["optional_capabilities"] = capabilities
				states := map[string]string{}
				for _, c := range capabilities {
					states[c.Name] = c.State
				}
				details["optionalCapabilities"] = states
			}
		}
		auditPluginChange(ctx, r, name, "Enabled plugin", details)

		if http_utils.RedirectIfHTMLAccepted(w, r, "/plugins/manage") {
			return
		}

		w.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(w).Encode(response)
	}
}

// GetPluginScopedAccessHandler records whether group-limited users and guests
// may reach one plugin's own surfaces.
//
// It is a separate decision from enabling, and deliberately so: enabling is the
// operator's consent to what the plugin may do, while this is consent to who may
// ask it to. Off by default, so installing this feature changes nothing until an
// operator makes that call plugin by plugin.
func GetPluginScopedAccessHandler(ctx PluginAPIContext) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		if !parseRequestForm(w, r) {
			return
		}
		name := strings.TrimSpace(r.FormValue("name"))
		if name == "" {
			http_utils.HandleError(
				fmt.Errorf("missing plugin name"),
				w, r, http.StatusBadRequest,
			)
			return
		}

		// Absent means off. The manage form is a checkbox, and an unchecked
		// checkbox is not submitted at all, so reading absence as "leave it as
		// it was" would make the box impossible to clear.
		allowed := isTruthyFormValue(r.FormValue("allowed"))

		if !accountStillValid(w, r) {
			return
		}
		if err := ctx.SetPluginScopedAccess(name, allowed); err != nil {
			http_utils.HandleError(err, w, r, http.StatusBadRequest)
			return
		}
		message := "Denied group-limited accounts access to plugin"
		if allowed {
			message = "Allowed group-limited accounts access to plugin"
		}
		auditPluginChange(ctx, r, name, message, map[string]any{"allowScopedPrincipals": allowed})

		if http_utils.RedirectIfHTMLAccepted(w, r, "/plugins/manage") {
			return
		}

		w.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "name": name, "allow_scoped_principals": allowed})
	}
}

// GetPluginSchedulesHandler lists a plugin's recurring work.
//
// Read-only, and admin-only because the path is named in isSystemPath. There is
// no /v1/plugin/ prefix rule — that list matches exactly, and this endpoint was
// missing from it, which made every stored schedule readable by any
// authenticated principal including a guest.
//
// `registered` is the field worth reading: it is false when the row exists but
// the plugin no longer declares that id, which is what a disabled plugin, a
// renamed schedule and a removed mah.schedule call all look like. `owned` is
// false when the row carries no created_by_user_id, at which point the schedule
// has stopped rather than merely lost its label. Two causes reach that state and
// the field deliberately does not distinguish them: the operator who enabled the
// plugin has since been deleted, which NULLs the column through stampedModels(),
// or the row was created by a sync with no principal — a schedule id added to a
// plugin.lua that was already enabled, first seen at a boot under -auth.
func GetPluginSchedulesHandler(ctx PluginAPIContext) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimSpace(r.FormValue("name"))
		if name == "" {
			http_utils.HandleError(fmt.Errorf("missing plugin name"), w, r, http.StatusBadRequest)
			return
		}

		rows, err := ctx.PluginSchedulesFor(name)
		if err != nil {
			http_utils.HandleError(err, w, r, http.StatusInternalServerError)
			return
		}

		pm := ctx.PluginManager()
		out := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			entry := map[string]any{
				"scheduleId":   row.ScheduleID,
				"pluginName":   row.PluginName,
				"everySeconds": row.EverySeconds,
				"overlap":      row.Overlap,
				"nextDueAt":    row.NextDueAt,
				"runs":         row.Runs,
				"lastStatus":   row.LastStatus,
				"lastError":    row.LastError,
				"owned":        row.CreatedByUserId != nil,
				"registered":   pm != nil && pm.ScheduleIsRegistered(name, row.ScheduleID),
			}
			if row.LastRunAt != nil {
				entry["lastRunAt"] = row.LastRunAt
			}
			out = append(out, entry)
		}

		w.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(w).Encode(out)
	}
}

// GetPluginScheduleRunHandler starts one schedule outside its own cadence.
//
// Admin-only, because the path is named in isSystemPath — the same list that
// GET /v1/plugin/schedules was missing from, which made every stored schedule
// readable by any authenticated principal. A POST that runs plugin code is the
// version of that omission worth being careful about, so
// TestPluginSchedulesForbiddenToNonAdmins covers this path beside the read.
//
// It answers as soon as the run has *started*, not when it has finished. A
// schedule handler may run for the full MaxAsyncJobDuration, and holding a
// request open for that would be its own defect; what the operator needs back is
// whether it started, and from there the run reports itself through the same
// action_* job events every other plugin job uses.
//
// The refusals are the interesting part and each is a distinct answer: no such
// row (404), the plugin no longer declares it (409), the row has no owner so the
// schedule has stopped (409), and someone already holds the claim (409). That
// last one is not a failure — it is overlap = "skip" doing what it promises, and
// the message says so.
func GetPluginScheduleRunHandler(ctx PluginAPIContext) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimSpace(r.FormValue("name"))
		if name == "" {
			http_utils.HandleError(fmt.Errorf("missing plugin name"), w, r, http.StatusBadRequest)
			return
		}
		scheduleID := strings.TrimSpace(r.FormValue("scheduleId"))
		if scheduleID == "" {
			http_utils.HandleError(fmt.Errorf("missing schedule id"), w, r, http.StatusBadRequest)
			return
		}

		if err := ctx.RunPluginScheduleNow(name, scheduleID); err != nil {
			http_utils.HandleError(err, w, r, statusCodeForError(err, http.StatusInternalServerError))
			return
		}

		// The run is asynchronous, so the page it redirects back to cannot show
		// the outcome yet — the row still reads "never run" for as long as the
		// handler takes. Carrying what was started lets the page say so in a live
		// region, which is the only confirmation an operator gets on this page;
		// the run itself then reports through the jobs panel like every other
		// plugin job. Escaped on render, and only ever echoed back.
		started := "/plugins/manage?started=" + url.QueryEscape(name+"/"+scheduleID)
		if http_utils.RedirectIfHTMLAccepted(w, r, started) {
			return
		}

		w.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":         true,
			"name":       name,
			"scheduleId": scheduleID,
			"started":    true,
		})
	}
}

// GetPluginScheduledDownloadsHandler lists deferred downloads submitted by one plugin.
//
// Admin-only by the same exact-path rule as GetPluginSchedulesHandler. A
// scheduled download stores the submitted URL and the last submit error, so it
// belongs on the same system-management surface rather than on plugin read
// endpoints that group-limited users may be opened to.
func GetPluginScheduledDownloadsHandler(ctx PluginAPIContext) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimSpace(r.FormValue("name"))
		if name == "" {
			http_utils.HandleError(fmt.Errorf("missing plugin name"), w, r, http.StatusBadRequest)
			return
		}

		rows, err := ctx.PluginScheduledDownloadsFor(name)
		if err != nil {
			http_utils.HandleError(err, w, r, http.StatusInternalServerError)
			return
		}

		out := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			entry := map[string]any{
				"id":         row.ID,
				"pluginName": row.PluginName,
				"url":        row.URL,
				"dueAt":      row.DueAt,
				"status":     row.Status,
				"jobId":      row.JobID,
				"lastError":  row.LastError,
				"attempts":   row.Attempts,
				"owned":      row.CreatedByUserId != nil,
				"createdAt":  row.CreatedAt,
				"updatedAt":  row.UpdatedAt,
			}
			if row.ClaimedAt != nil {
				entry["claimedAt"] = row.ClaimedAt
			}
			out = append(out, entry)
		}

		w.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(w).Encode(out)
	}
}

// GetPluginScheduledDownloadCancelHandler cancels a deferred plugin download
// before it has been submitted to the in-memory queue.
func GetPluginScheduledDownloadCancelHandler(ctx PluginAPIContext) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseUint(strings.TrimSpace(r.FormValue("id")), 10, 0)
		if err != nil || id == 0 {
			http_utils.HandleError(fmt.Errorf("invalid scheduled download id"), w, r, http.StatusBadRequest)
			return
		}

		cancelled, err := ctx.CancelScheduledDownload(uint(id))
		if err != nil {
			http_utils.HandleError(err, w, r, statusCodeForError(err, http.StatusInternalServerError))
			return
		}
		if !cancelled {
			http_utils.HandleError(fmt.Errorf("scheduled download cannot be cancelled"), w, r, http.StatusConflict)
			return
		}

		if http_utils.RedirectIfHTMLAccepted(w, r, "/plugins/manage") {
			return
		}

		w.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "id": id, "status": "cancelled"})
	}
}

// isTruthyFormValue reads the shapes a checkbox and an API client actually send.
// Anything else is false, which is the safe direction for a permission.
func isTruthyFormValue(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "on", "yes":
		return true
	default:
		return false
	}
}

func GetPluginDisableHandler(ctx PluginAPIContext) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		if !parseRequestForm(w, r) {
			return
		}
		name := strings.TrimSpace(r.FormValue("name"))
		if name == "" {
			http_utils.HandleError(
				fmt.Errorf("missing plugin name"),
				w, r, http.StatusBadRequest,
			)
			return
		}

		if !accountStillValid(w, r) {
			return
		}
		if err := ctx.SetPluginEnabled(name, false); err != nil {
			// The disable itself can complete while a later step (revoking the
			// plugin's queued command work) fails. That outcome is carried by the
			// error, not inferred from the plugin's current state: a refusal (an
			// enable still in flight, a dependent plugin) changed nothing and is
			// not audited as a disable.
			if errors.Is(err, application_context.ErrPluginDisabledCleanupIncomplete) {
				auditPluginChange(ctx, r, name, "Disabled plugin", map[string]any{"enabled": false, "error": err.Error()})
			}
			http_utils.HandleError(err, w, r, http.StatusBadRequest)
			return
		}
		auditPluginChange(ctx, r, name, "Disabled plugin", map[string]any{"enabled": false})

		if http_utils.RedirectIfHTMLAccepted(w, r, "/plugins/manage") {
			return
		}

		w.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "name": name, "enabled": false})
	}
}

// GetPluginPurgeDataHandler deletes all KV data for a disabled plugin.
func GetPluginPurgeDataHandler(ctx PluginAPIContext) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		if !parseRequestForm(w, r) {
			return
		}
		name := strings.TrimSpace(r.FormValue("name"))
		if name == "" {
			http_utils.HandleError(fmt.Errorf("missing plugin name"), w, r, http.StatusBadRequest)
			return
		}

		pm := ctx.PluginManager()
		if pm != nil && pm.IsEnabled(name) {
			http_utils.HandleError(fmt.Errorf("cannot purge data for enabled plugin — disable it first"), w, r, http.StatusBadRequest)
			return
		}

		if !accountStillValid(w, r) {
			return
		}
		if err := ctx.PluginKVPurge(name); err != nil {
			http_utils.HandleError(err, w, r, http.StatusInternalServerError)
			return
		}

		if http_utils.RedirectIfHTMLAccepted(w, r, "/plugins/manage") {
			return
		}
		w.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "name": name})
	}
}

func GetPluginSettingsHandler(ctx PluginAPIContext) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimSpace(r.URL.Query().Get("name"))
		if name == "" {
			if !parseRequestForm(w, r) {
				return
			}
			name = strings.TrimSpace(r.FormValue("name"))
		}
		if name == "" {
			http_utils.HandleError(
				fmt.Errorf("missing plugin name"),
				w, r, http.StatusBadRequest,
			)
			return
		}

		var values map[string]any
		limitedBody := io.LimitReader(r.Body, 64*1024) // 64KB limit for plugin settings
		if err := json.NewDecoder(limitedBody).Decode(&values); err != nil {
			http_utils.HandleError(err, w, r, http.StatusBadRequest)
			return
		}

		if !accountStillValid(w, r) {
			return
		}
		validationErrors, err := ctx.SavePluginSettings(name, values)
		if err != nil {
			http_utils.HandleError(err, w, r, http.StatusInternalServerError)
			return
		}
		if len(validationErrors) > 0 {
			w.Header().Set("Content-Type", constants.JSON)
			w.WriteHeader(http.StatusUnprocessableEntity)
			_ = json.NewEncoder(w).Encode(map[string]any{"errors": validationErrors})
			return
		}
		// Setting values can be secrets, so the entry names the submitted keys only.
		keys := make([]string, 0, len(values))
		for k := range values {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		auditPluginChange(ctx, r, name, "Saved plugin settings", map[string]any{"settingKeys": keys})

		if http_utils.RedirectIfHTMLAccepted(w, r, "/plugins/manage") {
			return
		}

		w.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "name": name})
	}
}

// GetPluginBlockRenderHandler renders a plugin block type's HTML.
func GetPluginBlockRenderHandler(ctx PluginAPIContext) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		pm := ctx.PluginManager()
		if pm == nil {
			http.Error(w, "plugins not available", http.StatusServiceUnavailable)
			return
		}

		vars := mux.Vars(r)
		pluginName := vars["pluginName"]
		if pluginName == "" {
			http.Error(w, "plugin name required", http.StatusBadRequest)
			return
		}

		blockID := uint(http_utils.GetIntQueryParameter(r, "blockId", 0))
		if blockID == 0 {
			http.Error(w, "blockId required", http.StatusBadRequest)
			return
		}

		mode := r.URL.Query().Get("mode")
		if mode != "view" && mode != "edit" {
			http.Error(w, "mode must be 'view' or 'edit'", http.StatusBadRequest)
			return
		}

		block, err := ctx.GetBlock(blockID)
		if err != nil {
			http.Error(w, "block not found", http.StatusNotFound)
			return
		}

		if !strings.HasPrefix(block.Type, "plugin:"+pluginName+":") {
			http.Error(w, "block type does not belong to this plugin", http.StatusBadRequest)
			return
		}

		note, err := ctx.GetNote(block.NoteID)
		if err != nil {
			http.Error(w, "note not found", http.StatusNotFound)
			return
		}

		// The request context, so an abandoned render stops instead of holding
		// this plugin's VM lock, and so identical MRQL queries inside the
		// render collapse to one execution.
		html, err := renderPluginBlock(plugin_system.WithMRQLCache(r.Context()), pm, pluginName, block, note, mode)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(html))
	}
}

func renderPluginBlock(reqCtx context.Context, pm *plugin_system.PluginManager, pluginName string, block *models.NoteBlock, note *models.Note, mode string) (string, error) {
	var contentMap map[string]any
	if block.Content != nil {
		_ = json.Unmarshal(block.Content, &contentMap)
	}
	if contentMap == nil {
		contentMap = map[string]any{}
	}
	var stateMap map[string]any
	if block.State != nil {
		_ = json.Unmarshal(block.State, &stateMap)
	}
	if stateMap == nil {
		stateMap = map[string]any{}
	}
	var noteTypeID uint
	if note.NoteTypeId != nil {
		noteTypeID = *note.NoteTypeId
	}
	return pm.RenderBlock(reqCtx, pluginName, block.Type, mode, plugin_system.BlockRenderContext{
		Block:    plugin_system.BlockRenderData{ID: block.ID, Content: contentMap, State: stateMap, Position: block.Position},
		Note:     plugin_system.NoteRenderData{ID: note.ID, Name: note.Name, NoteTypeID: noteTypeID},
		Settings: pm.GetPluginSettings(pluginName),
	})
}

type pluginBlockBatchRequest struct {
	NoteID   uint   `json:"noteId"`
	Mode     string `json:"mode"`
	BlockIDs []uint `json:"blockIds"`
}

type pluginBlockBatchResponse struct {
	Renders map[uint]string   `json:"renders"`
	Errors  map[uint]string   `json:"errors,omitempty"`
	Scripts map[uint][]string `json:"scripts,omitempty"`
}

// GetPluginBlockBatchRenderHandler collapses the initial plugin-block render
// fan-out to one authorized note query, one block query, and one HTTP response.
//
// The route spans plugins, so withAuthorization's per-plugin URL gate skips it
// and the gate is here, per block. A refused block gets the same error as a
// missing one, so a caller cannot learn which plugins exist or are closed.
func GetPluginBlockBatchRenderHandler(ctx PluginBlockBatchContext) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		pm := ctx.PluginManager()
		if pm == nil {
			http.Error(w, "plugins not available", http.StatusServiceUnavailable)
			return
		}
		var req pluginBlockBatchRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req); err != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		if req.NoteID == 0 || (req.Mode != "view" && req.Mode != "edit") || len(req.BlockIDs) == 0 || len(req.BlockIDs) > 100 {
			http.Error(w, "noteId, mode, and 1-100 blockIds are required", http.StatusBadRequest)
			return
		}
		note, err := ctx.GetNote(req.NoteID)
		if err != nil {
			http.Error(w, "note not found", http.StatusNotFound)
			return
		}
		blocks, err := ctx.GetBlocksForNote(req.NoteID)
		if err != nil {
			http.Error(w, "blocks not found", http.StatusNotFound)
			return
		}
		byID := make(map[uint]*models.NoteBlock, len(blocks))
		for i := range blocks {
			byID[blocks[i].ID] = &blocks[i]
		}
		response := pluginBlockBatchResponse{Renders: map[uint]string{}, Errors: map[uint]string{}, Scripts: map[uint][]string{}}
		renderCtx := plugin_system.WithMRQLCache(r.Context())
		access := auth.PluginAccessFor(r.Context(), ctx.PluginAllowsScopedPrincipals)
		seen := map[uint]bool{}
		for _, id := range req.BlockIDs {
			if seen[id] {
				continue
			}
			seen[id] = true
			block := byID[id]
			if block == nil || !strings.HasPrefix(block.Type, "plugin:") {
				response.Errors[id] = "plugin block not found"
				continue
			}
			parts := strings.SplitN(block.Type, ":", 3)
			if len(parts) != 3 || parts[1] == "" {
				response.Errors[id] = "invalid plugin block type"
				continue
			}
			if !access(parts[1]) {
				response.Errors[id] = "plugin block not found"
				continue
			}
			html, renderErr := renderPluginBlock(renderCtx, pm, parts[1], block, note, req.Mode)
			if renderErr != nil {
				response.Errors[id] = renderErr.Error()
				continue
			}
			response.Renders[id] = html
			if blockType := pm.GetPluginBlockType(block.Type); blockType != nil && len(blockType.Scripts) > 0 {
				response.Scripts[id] = blockType.Scripts
			}
		}
		w.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(w).Encode(response)
	}
}

// maxSafeJSInteger is 2^53-1: the browser carries entity ids as JS numbers, and
// past this they stop being distinguishable from their neighbours.
const maxSafeJSInteger = 1<<53 - 1

// PluginDisplayTypeInfo describes one installed display renderer.
type PluginDisplayTypeInfo struct {
	Type       string `json:"type"`       // full namespaced name, for "x-display"
	Label      string `json:"label"`      // human-readable, declared by the plugin
	PluginName string `json:"pluginName"` // owning plugin
}

// GetPluginDisplayTypesHandler lists every registered plugin display type, so a
// schema author can pick one instead of hand-typing the magic string that
// "x-display" needs. It mirrors GetBlockTypesHandler, which is what the block
// picker consumes.
//
// Deliberately routed under /v1/plugin/ (singular): it enumerates registrations
// and executes no Lua, so it must not land under the /v1/plugins/ prefix that
// isPluginCodePath denies to group-confined principals outright.
func GetPluginDisplayTypesHandler(ctx PluginAPIContext) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		result := []PluginDisplayTypeInfo{}
		if pm := ctx.PluginManager(); pm != nil {
			for _, dt := range pm.GetDisplayTypes() {
				result = append(result, PluginDisplayTypeInfo{
					Type:       dt.TypeName,
					Label:      dt.Label,
					PluginName: dt.PluginName,
				})
			}
		}
		w.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(w).Encode(result)
	}
}

// GetPluginDisplayRenderHandler renders a plugin display type's HTML.
func GetPluginDisplayRenderHandler(ctx PluginAPIContext) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		pm := ctx.PluginManager()
		if pm == nil {
			http.Error(w, "plugins not available", http.StatusServiceUnavailable)
			return
		}

		vars := mux.Vars(r)
		pluginName := vars["pluginName"]
		if pluginName == "" {
			http.Error(w, "plugin name required", http.StatusBadRequest)
			return
		}

		var req struct {
			Type       string         `json:"type"`
			Value      any            `json:"value"`
			Schema     map[string]any `json:"schema"`
			FieldPath  string         `json:"field_path"`
			FieldLabel string         `json:"field_label"`
			EntityType string         `json:"entity_type"`
			EntityID   uint           `json:"entity_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}
		if req.Type == "" {
			http.Error(w, "type is required", http.StatusBadRequest)
			return
		}
		// The browser carries this id as a JS number, which stops representing
		// consecutive integers past 2^53-1. Beyond that the value cannot be
		// trusted to be the row that was asked for, and a renderer building a
		// link from it would send the reader somewhere else.
		if req.EntityID > maxSafeJSInteger {
			http.Error(w, "entity_id is out of range", http.StatusBadRequest)
			return
		}

		fullTypeName := "plugin:" + pluginName + ":" + req.Type

		renderCtx := plugin_system.DisplayRenderContext{
			Value:      req.Value,
			Schema:     req.Schema,
			FieldPath:  req.FieldPath,
			FieldLabel: req.FieldLabel,
			EntityType: req.EntityType,
			EntityID:   req.EntityID,
			Settings:   pm.GetPluginSettings(pluginName),
		}

		htmlStr, err := pm.RenderDisplay(plugin_system.WithMRQLCache(r.Context()), pluginName, fullTypeName, renderCtx)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(htmlStr))
	}
}

// PluginMetaEditorInfo describes one installed plugin metadata editor returned
// by GET /v1/plugin/metaEditors. Scripts and styles are intentionally omitted
// here and returned only after an authorized render request.
type PluginMetaEditorInfo struct {
	Type        string                              `json:"type"`
	PluginName  string                              `json:"pluginName"`
	EditorName  string                              `json:"editorName"`
	Label       string                              `json:"label"`
	Description string                              `json:"description,omitempty"`
	Priority    int                                 `json:"priority"`
	Match       plugin_system.PluginMetaEditorMatch `json:"match"`
	UI          plugin_system.PluginMetaEditorUI    `json:"ui"`
}

// GetPluginMetaEditorsHandler lists registered plugin metadata editors the
// caller is allowed to reach, filtered per plugin via auth.PluginAccessFor.
func GetPluginMetaEditorsHandler(ctx PluginMetaEditorsContext) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		result := []PluginMetaEditorInfo{}
		if pm := ctx.PluginManager(); pm != nil {
			access := auth.PluginAccessFor(r.Context(), ctx.PluginAllowsScopedPrincipals)
			for _, me := range pm.GetMetaEditors() {
				if !access(me.PluginName) {
					continue
				}
				result = append(result, PluginMetaEditorInfo{
					Type:        me.TypeName,
					PluginName:  me.PluginName,
					EditorName:  me.EditorName,
					Label:       me.Label,
					Description: me.Description,
					Priority:    me.Priority,
					Match:       me.Match,
					UI:          me.UI,
				})
			}
		}
		w.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(w).Encode(result)
	}
}

var validMetaEditorDOMID = regexp.MustCompile(`^[A-Za-z0-9_-]{0,256}$`)

// GetPluginMetaEditorRenderHandler renders a plugin metadata editor's HTML,
// ordered script/style asset URLs, and effective UI configuration.
func GetPluginMetaEditorRenderHandler(ctx PluginAPIContext) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		pm := ctx.PluginManager()
		if pm == nil {
			http.Error(w, "plugins not available", http.StatusServiceUnavailable)
			return
		}

		vars := mux.Vars(r)
		pluginName := vars["pluginName"]
		if pluginName == "" {
			http.Error(w, "plugin name required", http.StatusBadRequest)
			return
		}

		var req struct {
			Type          string         `json:"type"`
			Value         any            `json:"value"`
			Schema        map[string]any `json:"schema"`
			FieldPath     string         `json:"field_path"`
			FieldLabel    string         `json:"field_label"`
			Required      bool           `json:"required"`
			Concrete      bool           `json:"concrete"`
			EntityType    string         `json:"entity_type"`
			EntityID      uint           `json:"entity_id"`
			CategoryID    uint           `json:"category_id"`
			Meta          map[string]any `json:"meta"`
			Mode          string         `json:"mode"`
			EditorID      string         `json:"editor_id"`
			FieldID       string         `json:"field_id"`
			LabelID       string         `json:"label_id"`
			DescriptionID string         `json:"description_id"`
			ErrorID       string         `json:"error_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}
		if req.Type == "" {
			http.Error(w, "type is required", http.StatusBadRequest)
			return
		}
		if req.EntityID > maxSafeJSInteger {
			http.Error(w, "entity_id is out of range", http.StatusBadRequest)
			return
		}
		if req.CategoryID > maxSafeJSInteger {
			http.Error(w, "category_id is out of range", http.StatusBadRequest)
			return
		}
		switch req.Mode {
		case "", "schema", "free", "preview":
		default:
			http.Error(w, "invalid mode", http.StatusBadRequest)
			return
		}
		for _, tok := range []string{req.EditorID, req.FieldID, req.LabelID, req.DescriptionID, req.ErrorID} {
			if !validMetaEditorDOMID.MatchString(tok) {
				http.Error(w, "invalid DOM identifier", http.StatusBadRequest)
				return
			}
		}

		if !pm.IsEnabled(pluginName) {
			http.Error(w, "plugin not found", http.StatusNotFound)
			return
		}

		fullTypeName := "plugin:" + pluginName + ":" + req.Type

		renderCtx := plugin_system.MetaEditorRenderContext{
			Value:         req.Value,
			Schema:        req.Schema,
			FieldPath:     req.FieldPath,
			FieldLabel:    req.FieldLabel,
			Required:      req.Required,
			Concrete:      req.Concrete,
			EntityType:    req.EntityType,
			EntityID:      req.EntityID,
			CategoryID:    req.CategoryID,
			Meta:          req.Meta,
			Mode:          req.Mode,
			EditorID:      req.EditorID,
			FieldID:       req.FieldID,
			LabelID:       req.LabelID,
			DescriptionID: req.DescriptionID,
			ErrorID:       req.ErrorID,
			Settings:      pm.GetPluginSettings(pluginName),
		}

		res, err := pm.RenderMetaEditor(plugin_system.WithMRQLCache(r.Context()), pluginName, fullTypeName, renderCtx)
		if err != nil {
			if errors.Is(err, plugin_system.ErrMetaEditorNotFound) {
				http.Error(w, err.Error(), http.StatusNotFound)
				return
			}
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(w).Encode(res)
	}
}

// pluginAPIMaxBodySize is the maximum request body size for plugin API endpoints.
const pluginAPIMaxBodySize = 1 << 20 // 1MB

// PluginAPIHandler handles JSON API requests to plugin-registered endpoints.
// Routes: GET/POST/PUT/DELETE /v1/plugins/{pluginName}/{path...}
func PluginAPIHandler(ctx PluginAPIContext) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		// Reject unsupported HTTP methods early
		switch r.Method {
		case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete:
		default:
			w.Header().Set("Content-Type", constants.JSON)
			w.WriteHeader(http.StatusMethodNotAllowed)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "method not allowed"})
			return
		}

		// Reject requests with declared Content-Length exceeding the limit
		if r.ContentLength > pluginAPIMaxBodySize {
			w.Header().Set("Content-Type", constants.JSON)
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "request body too large"})
			return
		}

		pm := ctx.PluginManager()
		if pm == nil {
			w.Header().Set("Content-Type", constants.JSON)
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "plugin system not available"})
			return
		}

		// Parse /v1/plugins/{pluginName}/{path...}
		trimmed := strings.TrimPrefix(r.URL.Path, "/v1/plugins/")
		parts := strings.SplitN(trimmed, "/", 2)
		pluginName := ""
		apiPath := ""
		if len(parts) >= 1 {
			pluginName = parts[0]
		}
		if len(parts) >= 2 {
			apiPath = parts[1]
		}

		if pluginName == "" || pluginName == "manage" {
			w.Header().Set("Content-Type", constants.JSON)
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "plugin not found"})
			return
		}

		// Build query map
		queryMap := make(map[string]any)
		for k, v := range r.URL.Query() {
			if len(v) == 1 {
				queryMap[k] = v[0]
			} else {
				items := make([]any, len(v))
				for i, val := range v {
					items[i] = val
				}
				queryMap[k] = items
			}
		}

		// Build headers map, minus the ones that authenticate the caller. A
		// plugin holding the caller's Authorization header or session cookie
		// can call this server's own API as that user, and those paths carry no
		// plugin egress policy. See plugin_system.SafeRequestHeaders.
		headerMap := plugin_system.SafeRequestHeaders(r.Header)

		// Read body
		var body string
		if r.Body != nil {
			limited := io.LimitReader(r.Body, pluginAPIMaxBodySize+1)
			bodyBytes, err := io.ReadAll(limited)
			if err != nil {
				w.Header().Set("Content-Type", constants.JSON)
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "failed to read request body"})
				return
			}
			if int64(len(bodyBytes)) > pluginAPIMaxBodySize {
				w.Header().Set("Content-Type", constants.JSON)
				w.WriteHeader(http.StatusRequestEntityTooLarge)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "request body too large"})
				return
			}
			// Past the size checks, so the limit applies to the request as
			// sent; RedactCredentialBody below drops the credential fields.
			body = string(bodyBytes)
		}

		pageCtx := plugin_system.PageContext{
			Path:      plugin_system.RedactedRequestURL(r.URL),
			Method:    r.Method,
			Query:     plugin_system.StripCredentialParams(queryMap),
			Params:    make(map[string]any),
			Headers:   headerMap,
			Body:      plugin_system.RedactCredentialBody(r.Header.Get("Content-Type"), body),
			Principal: auth.DescribeContext(r.Context()),
		}

		resp := pm.HandleAPI(plugin_system.WithMRQLCache(r.Context()), pluginName, r.Method, apiPath, pageCtx)

		w.Header().Set("Content-Type", constants.JSON)
		if resp.Error != "" {
			w.WriteHeader(resp.StatusCode)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": resp.Error})
			return
		}

		w.WriteHeader(resp.StatusCode)
		if resp.Body != nil {
			_ = json.NewEncoder(w).Encode(resp.Body)
		}
	}
}

// requestAuditLogger is a context that can write an audit entry attributed to a
// request: its client address and its account.
type requestAuditLogger interface {
	LogFromRequest(r *http.Request) *application_context.Logger
}

// auditPluginChange records an administrator's change to a plugin. It is
// written here rather than in the context method so the plugin operation keeps
// its own database handle, which a request-bound one would cancel when the
// client goes away.
func auditPluginChange(ctx any, r *http.Request, name, message string, details map[string]any) {
	if l, ok := ctx.(requestAuditLogger); ok {
		l.LogFromRequest(r).Info(models.LogActionUpdate, "plugin", nil, name, message, details)
	}
}
