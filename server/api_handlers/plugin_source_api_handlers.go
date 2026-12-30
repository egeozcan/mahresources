package api_handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"mahresources/application_context"
	"mahresources/constants"
	"mahresources/contracts"
	"mahresources/models"
	"mahresources/plugin_system"
	"mahresources/server/http_utils"
)

// pluginSourceJSON is a git source as the API reports it.
type pluginSourceJSON struct {
	RepoURL          string     `json:"url"`
	Ref              string     `json:"ref"`
	TrackKind        string     `json:"track"`
	Subdir           string     `json:"subdir,omitempty"`
	InstalledCommit  string     `json:"installedCommit"`
	InstalledVersion string     `json:"installedVersion"`
	InstalledAt      time.Time  `json:"installedAt"`
	LastCheckedAt    *time.Time `json:"lastCheckedAt,omitempty"`
	LastError        string     `json:"lastError,omitempty"`
}

func newPluginSourceJSON(s models.PluginSource) *pluginSourceJSON {
	return &pluginSourceJSON{
		RepoURL: s.RepoURL, Ref: s.Ref, TrackKind: s.TrackKind, Subdir: s.Subdir,
		InstalledCommit: s.InstalledCommit, InstalledVersion: s.InstalledVersion, InstalledAt: s.InstalledAt,
		LastCheckedAt: s.LastCheckedAt, LastError: s.LastError,
	}
}

// grantDeltaJSON is plugin_system.GrantDelta for the API.
type grantDeltaJSON struct {
	Description      string            `json:"description"`
	NewCapabilities  []string          `json:"newCapabilities,omitempty"`
	CapabilityLabels map[string]string `json:"capabilityLabels,omitempty"`
	NewNetwork       []string          `json:"newNetwork,omitempty"`
	NetworkWidened   bool              `json:"networkWidened,omitempty"`
	PrivateHosts     bool              `json:"privateHosts,omitempty"`
	APIVersionRaised bool              `json:"apiVersionRaised,omitempty"`
	LostManifest     bool              `json:"lostManifest,omitempty"`
	ChangedCommands  []string          `json:"changedCommands,omitempty"`
	// NewOptional needs no approval: these stay withheld until they are allowed.
	NewOptional []string `json:"newOptionalCapabilities,omitempty"`
}

func newGrantDeltaJSON(d plugin_system.GrantDelta) grantDeltaJSON {
	return grantDeltaJSON{
		Description: d.Describe(), NewCapabilities: d.NewCapabilities,
		CapabilityLabels: capabilityLabels(slices.Concat(d.NewCapabilities, d.NewOptional)), NewNetwork: d.NewNetwork,
		NetworkWidened: d.NetworkWidened, PrivateHosts: d.PrivateHosts,
		APIVersionRaised: d.APIVersionRaised, LostManifest: d.LostManifest,
		ChangedCommands: d.ChangedCommands, NewOptional: d.NewOptional,
	}
}

// pluginUpdateJSON is an available update.
type pluginUpdateJSON struct {
	Commit           string                         `json:"commit"`
	Ref              string                         `json:"ref"`
	Version          string                         `json:"version"`
	NeedsPermissions bool                           `json:"requiresPermissionApproval"`
	NeedsCommands    bool                           `json:"requiresCommandConfirmation"`
	Delta            grantDeltaJSON                 `json:"newPermissions"`
	Commands         []plugin_system.CommandDisplay `json:"commands,omitempty"`
	Approval         string                         `json:"approval,omitempty"`
	Error            string                         `json:"error,omitempty"`
}

func newPluginUpdateJSON(p *application_context.PluginUpdatePreview) *pluginUpdateJSON {
	if p == nil {
		return nil
	}
	return &pluginUpdateJSON{
		Commit: p.Commit, Ref: p.Ref, Version: p.Version,
		NeedsPermissions: p.NeedsPermissions, NeedsCommands: p.NeedsCommands,
		Delta: newGrantDeltaJSON(p.Delta), Commands: p.Commands, Approval: p.Approval, Error: p.Error,
	}
}

func writePluginJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", constants.JSON)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func pluginSourceErrorStatus(err error) int {
	switch {
	case errors.Is(err, application_context.ErrPluginSourceNotFound):
		return http.StatusNotFound
	case errors.Is(err, application_context.ErrNoPluginUpdate),
		errors.Is(err, application_context.ErrPluginStateChangeInProgress),
		errors.Is(err, plugin_system.ErrPluginNameTaken),
		errors.Is(err, plugin_system.ErrPluginStillEnabled):
		return http.StatusConflict
	}
	return http.StatusBadRequest
}

// GetPluginInstallHandler installs a plugin from a git repository. It arrives
// disabled; enabling it is the consent step, as for any plugin.
func GetPluginInstallHandler(ctx PluginSourceContext) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		repoURL := strings.TrimSpace(r.FormValue("url"))
		if repoURL == "" {
			http_utils.HandleError(fmt.Errorf("missing repository url"), w, r, http.StatusBadRequest)
			return
		}
		row, err := ctx.InstallPluginFromGit(r.Context(), repoURL, r.FormValue("ref"), r.FormValue("subdir"))
		if err != nil {
			http_utils.HandleError(err, w, r, pluginSourceErrorStatus(err))
			return
		}
		if http_utils.RedirectIfHTMLAccepted(w, r, "/plugins/manage#plugin-card-"+row.PluginName) {
			return
		}
		writePluginJSON(w, http.StatusOK, map[string]any{
			"ok": true, "name": row.PluginName, "version": row.InstalledVersion,
			"source": newPluginSourceJSON(*row),
		})
	}
}

// GetPluginCheckUpdatesHandler looks for newer versions of one git-installed
// plugin, or of all of them.
func GetPluginCheckUpdatesHandler(ctx PluginSourceContext) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		rows, err := ctx.CheckPluginUpdates(r.Context(), strings.TrimSpace(r.FormValue("name")))
		if err != nil {
			http_utils.HandleError(err, w, r, pluginSourceErrorStatus(err))
			return
		}
		if http_utils.RedirectIfHTMLAccepted(w, r, "/plugins/manage") {
			return
		}
		out := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			item := map[string]any{"name": row.PluginName, "source": newPluginSourceJSON(row), "updateAvailable": row.CandidateCommit != ""}
			if row.CandidateCommit != "" {
				item["candidate"] = map[string]string{"commit": row.CandidateCommit, "ref": row.CandidateRef, "version": row.CandidateVersion}
			}
			out = append(out, item)
		}
		writePluginJSON(w, http.StatusOK, map[string]any{"ok": true, "plugins": out})
	}
}

// GetPluginUpdateHandler applies the available update of a git-installed
// plugin. An update asking for more than was consented to is refused with 409
// and the new permissions until it is resent with the approvals and the
// reviewed commit.
func GetPluginUpdateHandler(ctx PluginSourceContext) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimSpace(r.FormValue("name"))
		if name == "" {
			http_utils.HandleError(fmt.Errorf("missing plugin name"), w, r, http.StatusBadRequest)
			return
		}
		opts := contracts.PluginUpdateOptions{
			Commit:             strings.TrimSpace(r.FormValue("commit")),
			ConfirmPermissions: isTruthyFormValue(r.FormValue("confirm_permissions")),
			ConfirmCommands:    isTruthyFormValue(r.FormValue("confirm_commands")),
			Approval:           strings.TrimSpace(r.FormValue("approval")),
		}
		res, err := ctx.UpdatePlugin(r.Context(), name, opts)
		if err != nil {
			changed := errors.Is(err, application_context.ErrPluginUpdateCandidateChanged)
			var consent *application_context.PluginUpdateConsentError
			if changed || errors.As(err, &consent) {
				if http_utils.RequestAcceptsHTML(r) {
					// Return to the current candidate and its approval form.
					http.Redirect(w, r, "/plugins/manage#plugin-card-"+name, http.StatusSeeOther)
					return
				}
				if changed {
					writePluginJSON(w, http.StatusConflict, map[string]any{
						"error": err.Error(), "name": name, "candidateChanged": true,
					})
					return
				}
				writePluginJSON(w, http.StatusConflict, map[string]any{
					"error":                       consent.Error(),
					"name":                        name,
					"commit":                      consent.Candidate,
					"version":                     consent.Version,
					"requiresPermissionApproval":  consent.NeedsPermissions,
					"requiresCommandConfirmation": consent.NeedsCommands,
					"newPermissions":              newGrantDeltaJSON(consent.Delta),
					"commands":                    consent.Commands,
					"approval":                    consent.Approval,
				})
				return
			}
			http_utils.HandleError(err, w, r, pluginSourceErrorStatus(err))
			return
		}
		if http_utils.RedirectIfHTMLAccepted(w, r, "/plugins/manage#plugin-card-"+name) {
			return
		}
		writePluginJSON(w, http.StatusOK, map[string]any{"ok": true, "update": res})
	}
}

// GetPluginUninstallHandler removes a disabled git-installed plugin.
func GetPluginUninstallHandler(ctx PluginSourceContext) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimSpace(r.FormValue("name"))
		if name == "" {
			http_utils.HandleError(fmt.Errorf("missing plugin name"), w, r, http.StatusBadRequest)
			return
		}
		purge := isTruthyFormValue(r.FormValue("purge"))
		if err := ctx.UninstallPlugin(name, purge); err != nil {
			http_utils.HandleError(err, w, r, pluginSourceErrorStatus(err))
			return
		}
		if http_utils.RedirectIfHTMLAccepted(w, r, "/plugins/manage") {
			return
		}
		writePluginJSON(w, http.StatusOK, map[string]any{"ok": true, "name": name, "purged": purge})
	}
}
