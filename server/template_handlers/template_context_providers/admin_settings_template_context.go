package template_context_providers

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/flosch/pongo2/v8"

	"mahresources/application_context"
)

// AdminSettingsContextProvider builds the context for /admin/settings: the
// runtime settings in their page sections (admin_settings_presentation.go),
// the AI cards' search data, and a read-only snapshot of boot-only settings.
func AdminSettingsContextProvider(ctx AdminSettingsPageContext) func(r *http.Request) pongo2.Context {
	return func(r *http.Request) pongo2.Context {
		baseContext := StaticTemplateCtx(r)

		views := ctx.Settings().List()

		return pongo2.Context{
			"pageTitle":        "Settings",
			"hideSidebar":      true,
			"settingsSections": buildSettingsSections(views),
			"aiCards":          buildAICards(views),
			"bootOnly":         bootOnlyFields(ctx.Configuration(), !ctx.ShareServerListening()),
			// Browsers send Sec-Fetch-* only over https and to localhost. Where they
			// are missing, plugins cannot ask an AI (settings key
			// ai_plugin_allow_plain_http), and the AI card says so.
			"servedOverPlainHTTP": r.Header.Get("Sec-Fetch-Site") == "" || r.Header.Get("Sec-Fetch-Dest") == "",
		}.Update(baseContext)
	}
}

// ShortDuration renders a duration the way /admin/settings renders one.
//
// Finding 104: /admin/export printed `time.Duration.String()` — "24h0m0s" — for
// the very setting /admin/settings shows as "24h", because the settings page
// formats it in the browser (`nanosToShort` in src/components/settingValues.js) and
// the export page did not format it at all. This is the Go twin of that
// function, deliberately rule-for-rule: change one and change the other.
func ShortDuration(d time.Duration) string {
	if d == 0 {
		return "0s"
	}
	ms := d.Milliseconds()
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	s := ms / 1000
	if s < 60 {
		return fmt.Sprintf("%ds", s)
	}
	m := s / 60
	if m < 60 {
		if rem := s % 60; rem != 0 {
			return fmt.Sprintf("%dm%ds", m, rem)
		}
		return fmt.Sprintf("%dm", m)
	}
	h := m / 60
	if rem := m % 60; rem != 0 {
		return fmt.Sprintf("%dh%dm", h, rem)
	}
	return fmt.Sprintf("%dh", h)
}

// bootOnlyField is one row of the "Requires restart" section.
type bootOnlyField struct {
	Slug        string
	Label       string
	SummaryText string
	Value       string
	// HowTo says how to change it; Flags and EnvVars are drift-tested
	// against main.go and searched.
	HowTo   string
	Flags   []string
	EnvVars []string
}

// SearchText is what the page search matches for a boot-only row.
func (f bootOnlyField) SearchText() string {
	return strings.ToLower(strings.Join(append(append([]string{f.Label, f.SummaryText, f.Value, f.HowTo, "restart startup"}, f.Flags...), f.EnvVars...), " "))
}

// bootOnlyFields returns a read-only snapshot of restart-only settings, shown
// in the "Requires restart" section.
func bootOnlyFields(cfg *application_context.MahresourcesConfig, shareFailed bool) []bootOnlyField {
	if cfg == nil {
		return nil
	}
	// Finding 51: this table said "Share port 8383" while nothing was listening on
	// 8383, because a bind failure was logged and dropped. The value alone cannot
	// tell an operator that, so the row says which it is.
	sharePort := cfg.SharePort
	switch {
	case sharePort == "":
		sharePort = "not configured"
	case shareFailed:
		sharePort += " (NOT serving — the share server failed to start)"
	}
	return []bootOnlyField{
		{Slug: "db-type", Label: "DB type", SummaryText: "Which database engine stores your data.", Value: cfg.DbType,
			HowTo: "-db-type or DB_TYPE", Flags: []string{"-db-type"}, EnvVars: []string{"DB_TYPE"}},
		{Slug: "bind-address", Label: "Bind address", SummaryText: "The address and port this web interface listens on.", Value: cfg.BindAddress,
			HowTo: "-bind-address or BIND_ADDRESS", Flags: []string{"-bind-address"}, EnvVars: []string{"BIND_ADDRESS"}},
		{Slug: "file-save-path", Label: "File save path", SummaryText: "The folder where uploaded files are stored.", Value: cfg.FileSavePath,
			HowTo: "-file-save-path or FILE_SAVE_PATH", Flags: []string{"-file-save-path"}, EnvVars: []string{"FILE_SAVE_PATH"}},
		{Slug: "ephemeral", Label: "Ephemeral mode", SummaryText: "Keeps the database and files in memory only; everything is lost on restart.", Value: boolStr(cfg.EphemeralMode || cfg.MemoryDB || cfg.MemoryFS),
			HowTo: "-ephemeral or EPHEMERAL=1, or -memory-db and -memory-fs", Flags: []string{"-ephemeral", "-memory-db", "-memory-fs"}, EnvVars: []string{"EPHEMERAL", "MEMORY_DB", "MEMORY_FS"}},
		{Slug: "share-port", Label: "Share port", SummaryText: "The port of the separate public server for shared notes.", Value: sharePort,
			HowTo: "-share-port or SHARE_PORT", Flags: []string{"-share-port"}, EnvVars: []string{"SHARE_PORT"}},
		{Slug: "fts", Label: "FTS enabled", SummaryText: "Whether full-text search indexes are built and used.", Value: boolStr(!cfg.SkipFTS),
			HowTo: "on unless -skip-fts or SKIP_FTS=1", Flags: []string{"-skip-fts"}, EnvVars: []string{"SKIP_FTS"}},
		{Slug: "plugin-path", Label: "Plugin path", SummaryText: "The folder plugins are loaded from.", Value: cfg.PluginPath,
			HowTo: "-plugin-path or PLUGIN_PATH", Flags: []string{"-plugin-path"}, EnvVars: []string{"PLUGIN_PATH"}},
	}
}

func boolStr(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}
