package template_context_providers

import (
	"sort"
	"strings"

	"mahresources/application_context"
)

// The /admin/settings page groups runtime settings by what a reader is trying
// to do, not by the spec's machine Group. Spec groups, the API and the CLI are
// unchanged; sections exist only on this page.

// settingsSectionDef is one page section that holds runtime setting rows.
type settingsSectionDef struct {
	ID      string
	Heading string
}

// runtimeSettingsSections lists the runtime sections in display order. The AI,
// index-build and restart sections follow them in the template.
var runtimeSettingsSections = []settingsSectionDef{
	{ID: "uploads", Heading: "Uploads & imports"},
	{ID: "downloads", Heading: "Downloads from URLs"},
	{ID: "jobs", Heading: "Jobs"},
	{ID: "retention", Heading: "Cleanup & retention"},
	{ID: "queries", Heading: "Queries (MRQL)"},
	{ID: "similarity", Heading: "Similar images"},
	{ID: "links", Heading: "Links & sharing"},
}

// otherSettingsSection catches a registered key that has no presentation entry,
// so a new setting is never dropped from the page.
var otherSettingsSection = settingsSectionDef{ID: "other", Heading: "Other"}

// settingPresentation is the plain-language copy for one runtime setting.
type settingPresentation struct {
	Key         string
	Section     string
	SummaryText string
	// Format is "" (by spec type), "bytes" or "flag".
	Format    string
	FlagLabel string
	Unit      string
	// ZeroMeans and EmptyMeans say what 0 or an empty value does.
	ZeroMeans  string
	EmptyMeans string
	// BootFlag and EnvVar are how the startup default is set; both empty for a
	// runtime-only setting.
	BootFlag string
	EnvVar   string
	// Timing is the "Takes effect" cell of the docs table, verbatim. The page
	// shows takesEffectSentences[Timing].
	Timing   string
	Keywords string
	// RangeText replaces the generated "Allowed:" range where numbers alone
	// would not explain the scale.
	RangeText string
}

// takesEffectSentences rewords the docs table's terse "Takes effect" cells
// for the page. Drift-tested: every docs cell must have an entry here.
var takesEffectSentences = map[string]string{
	"next upload request":                        "On the next upload.",
	"next import parse":                          "On the next group import.",
	"next page render":                           "Next time a page loads.",
	"next page load (Jobs drawer finished rows)": "Next time a page loads.",
	"next MRQL query":                            "On the next MRQL query.",
	"next sweep + UI disclosure":                 "At the next cleanup run; the export page shows the new window right away.",
	"next remote download":                       "On the next download from a URL.",
	"next history sweep":                         "At the next download-history cleanup.",
	"next Job replay sweep":                      "At the next job-history cleanup.",
	"next Job history sweep":                     "At the next job-history cleanup.",
	"next share link render":                     "Next time a share link is shown.",
	"next hash comparison":                       "Next time similar images are looked up.",
	"next backfill cycle":                        "On the backfill's next round.",
	"next pin":                                   "The next time someone pins a job.",
	"next note app approval":                     "On the next note app approval.",
}

// settingPresentations is in display order: by section, then row order.
var settingPresentations = []settingPresentation{
	{Key: "max_upload_size", Section: "uploads", SummaryText: "Largest upload the server accepts in one request.", Format: "bytes", ZeroMeans: "unlimited", BootFlag: "-max-upload-size", EnvVar: "MAX_UPLOAD_SIZE", Timing: "next upload request", Keywords: "file size limit too large 413 request body"},
	{Key: "max_import_size", Section: "uploads", SummaryText: "Largest group-import archive (.tar) you can upload.", Format: "bytes", BootFlag: "-max-import-size", EnvVar: "MAX_IMPORT_SIZE", Timing: "next import parse", Keywords: "group import tar archive limit"},
	{Key: "upload_concurrency", Section: "uploads", SummaryText: "How many files the bulk uploader sends at the same time.", Unit: "files at once", Timing: "next page render", Keywords: "parallel simultaneous bulk upload speed"},
	{Key: "upload_widget_file_threshold", Section: "uploads", SummaryText: "Selecting more files than this switches to the one-by-one uploader with progress.", Unit: "files", Timing: "next page render", Keywords: "bulk upload widget progress batch"},
	{Key: "upload_widget_size_threshold", Section: "uploads", SummaryText: "Selecting more than this total size switches to the one-by-one uploader with progress.", Format: "bytes", Timing: "next page render", Keywords: "bulk upload widget progress batch"},

	{Key: "remote_connect_timeout", Section: "downloads", SummaryText: "How long to wait for a remote server to start answering before giving up.", BootFlag: "-remote-connect-timeout", EnvVar: "REMOTE_CONNECT_TIMEOUT", Timing: "next remote download", Keywords: "url download fetch slow server connect"},
	{Key: "remote_idle_timeout", Section: "downloads", SummaryText: "How long a download may stall without receiving data before it fails.", BootFlag: "-remote-idle-timeout", EnvVar: "REMOTE_IDLE_TIMEOUT", Timing: "next remote download", Keywords: "url download stalled hang slow"},
	{Key: "remote_overall_timeout", Section: "downloads", SummaryText: "The longest one download from a URL may take in total.", BootFlag: "-remote-overall-timeout", EnvVar: "REMOTE_OVERALL_TIMEOUT", Timing: "next remote download", Keywords: "url download total limit"},
	{Key: "remote_user_agent", Section: "downloads", SummaryText: "The browser identity sent when fetching from URLs. Change it if a site refuses downloads.", EmptyMeans: "a browser-like default", BootFlag: "-remote-user-agent", EnvVar: "REMOTE_USER_AGENT", Timing: "next remote download", Keywords: "403 forbidden blocked refused user agent ua header"},

	{Key: "download_cockpit_limit", Section: "jobs", SummaryText: "How many finished jobs the Jobs drawer lists.", Unit: "jobs", BootFlag: "-download-cockpit-limit", EnvVar: "DOWNLOAD_COCKPIT_LIMIT", Timing: "next page load (Jobs drawer finished rows)", Keywords: "jobs drawer panel downloads list"},
	{Key: "job_pin_limit", Section: "jobs", SummaryText: "How many jobs one user can pin to keep their history indefinitely.", Unit: "jobs", BootFlag: "-job-pin-limit", EnvVar: "JOB_PIN_LIMIT", Timing: "next pin", Keywords: "pin pinned keep"},

	{Key: "export_retention", Section: "retention", SummaryText: "How long finished group exports stay available to download.", BootFlag: "-export-retention", EnvVar: "EXPORT_RETENTION", Timing: "next sweep + UI disclosure", Keywords: "export tar cleanup delete keep"},
	{Key: "download_history_retention", Section: "retention", SummaryText: "How long successful downloads stay listed in the download history.", BootFlag: "-download-history-retention", EnvVar: "DOWNLOAD_HISTORY_RETENTION", Timing: "next history sweep", Keywords: "cleanup delete keep history"},
	{Key: "download_failed_retention", Section: "retention", SummaryText: "How long failed or cancelled downloads stay listed, so they can be retried.", BootFlag: "-download-failed-retention", EnvVar: "DOWNLOAD_FAILED_RETENTION", Timing: "next history sweep", Keywords: "cleanup delete keep retry error"},
	{Key: "job_history_retention", Section: "retention", SummaryText: "How long the history of succeeded or cancelled jobs is kept.", BootFlag: "-job-history-retention", EnvVar: "JOB_HISTORY_RETENTION", Timing: "next Job history sweep", Keywords: "cleanup delete keep"},
	{Key: "job_attention_retention", Section: "retention", SummaryText: "How long the history of failed or interrupted jobs is kept.", BootFlag: "-job-attention-retention", EnvVar: "JOB_ATTENTION_RETENTION", Timing: "next Job history sweep", Keywords: "cleanup delete keep error failed"},
	{Key: "job_replay_retention", Section: "retention", SummaryText: "How long a finished job keeps the stored input needed to run it again.", Timing: "next Job replay sweep", Keywords: "replay rerun retry cleanup keep"},

	{Key: "mrql_default_limit", Section: "queries", SummaryText: "How many results an MRQL query returns when it has no LIMIT.", Unit: "rows", BootFlag: "-mrql-default-limit", EnvVar: "MRQL_DEFAULT_LIMIT", Timing: "next MRQL query", Keywords: "query results limit"},
	{Key: "mrql_page_query_budget", Section: "queries", SummaryText: "The most MRQL queries one page may run through [mrql] shortcodes in templates.", Unit: "queries", ZeroMeans: "no limit", BootFlag: "-mrql-page-query-budget", EnvVar: "MRQL_PAGE_QUERY_BUDGET", Timing: "next page render", Keywords: "template shortcode budget"},
	{Key: "mrql_query_timeout", Section: "queries", SummaryText: "How long one MRQL query may run before it is stopped.", BootFlag: "-mrql-query-timeout", EnvVar: "MRQL_QUERY_TIMEOUT", Timing: "next MRQL query", Keywords: "query slow"},

	{Key: "hash_similarity_threshold", Section: "similarity", SummaryText: "How different two images may be and still count as similar. Higher finds more, looser matches.", Unit: "difference", RangeText: "0 (identical images only) to 11 (loosest)", BootFlag: "-hash-similarity-threshold", EnvVar: "HASH_SIMILARITY_THRESHOLD", Timing: "next hash comparison", Keywords: "duplicate duplicates similar images phash perceptual"},
	{Key: "hash_ahash_threshold", Section: "similarity", SummaryText: "A second check: a similar pair must also be within this aHash distance. Lower is stricter.", Unit: "bits", ZeroMeans: "off", BootFlag: "-hash-ahash-threshold", EnvVar: "HASH_AHASH_THRESHOLD", Timing: "next hash comparison", Keywords: "duplicate duplicates similar images ahash"},
	{Key: "hash_backfill_paused", Section: "similarity", SummaryText: "Stops computing new-style similarity fingerprints for existing images, without stopping the rest of the hash worker.", Format: "flag", FlagLabel: "Pause the v2 hash backfill", Timing: "next backfill cycle", Keywords: "duplicate similar images fingerprint worker cpu"},

	{Key: "share_public_url", Section: "links", SummaryText: "The public address used in shared-note links, such as https://share.example.com.", EmptyMeans: "links show only the /s/<token> path", BootFlag: "-share-public-url", EnvVar: "SHARE_PUBLIC_URL", Timing: "next share link render", Keywords: "share link public domain"},
	{Key: "docs_site_base_url", Section: "links", SummaryText: "Where the in-app documentation links point.", BootFlag: "-docs-site-base-url", EnvVar: "DOCS_SITE_BASE_URL", Timing: "next page render", Keywords: "help documentation"},
	{Key: "note_apps_browser_approval", Section: "links", SummaryText: "Makes note app approvals browser-only: an agent can propose, but a person must click Approve on the note page.", Format: "flag", FlagLabel: "Approve note apps in the browser only", BootFlag: "-note-apps-browser-approval", EnvVar: "NOTE_APPS_BROWSER_APPROVAL", Timing: "next note app approval", Keywords: "share shared note app agent mcp approve approval human browser confirm"},
	{Key: "docs_links_disabled", Section: "links", SummaryText: "Hides the links to the documentation site throughout the app.", Format: "flag", FlagLabel: "Hide documentation links", BootFlag: "-docs-links-disabled", EnvVar: "DOCS_LINKS_DISABLED", Timing: "next page render", Keywords: "help documentation"},
}

// settingRowView is one runtime row: the API view plus its page copy. The
// SettingView is embedded so the row's JSON (the x-data argument) stays flat.
type settingRowView struct {
	application_context.SettingView
	SummaryText string `json:"summary"`
	Format      string `json:"format"`
	FlagLabel   string `json:"flagLabel"`
	Unit        string `json:"unit"`
	ZeroMeans   string `json:"zeroMeans"`
	EmptyMeans  string `json:"emptyMeans"`
	BootFlag    string `json:"bootFlag"`
	EnvVar      string `json:"envVar"`
	TakesEffect string `json:"takesEffect"`
	Keywords    string `json:"keywords"`
	RangeText   string `json:"rangeText,omitempty"`
	Section     string `json:"section"`
	// SearchText is everything the page search matches (including hidden
	// keywords); SearchVisible is what the row shows without More detail;
	// SearchMore is the text inside More detail. Search opens More detail only
	// for a word found in SearchMore and not in SearchVisible. All lower-case.
	SearchText    string `json:"-"`
	SearchVisible string `json:"-"`
	SearchMore    string `json:"-"`
}

// settingsSectionView is one rendered runtime section.
type settingsSectionView struct {
	ID      string
	Heading string
	Rows    []settingRowView
}

// formatSearchWords are added to a row's search text by value kind, so
// "size" or "duration" finds every setting of that kind.
var formatSearchWords = map[string]string{
	"bytes":    "size bytes",
	"duration": "duration",
	"flag":     "enable disable",
}

func presentationByKey() map[string]settingPresentation {
	m := make(map[string]settingPresentation, len(settingPresentations))
	for _, p := range settingPresentations {
		m[p.Key] = p
	}
	return m
}

// firstSentence is the fallback summary for a setting without copy.
func firstSentence(s string) string {
	if i := strings.Index(s, ". "); i >= 0 {
		return s[:i+1]
	}
	return s
}

func newSettingRow(v application_context.SettingView, p settingPresentation, known bool) settingRowView {
	row := settingRowView{SettingView: v}
	if known {
		row.SummaryText, row.Format, row.FlagLabel, row.Unit = p.SummaryText, p.Format, p.FlagLabel, p.Unit
		row.ZeroMeans, row.EmptyMeans, row.BootFlag, row.EnvVar = p.ZeroMeans, p.EmptyMeans, p.BootFlag, p.EnvVar
		row.TakesEffect, row.Keywords, row.Section = takesEffectSentences[p.Timing], p.Keywords, p.Section
		row.RangeText = p.RangeText
	} else {
		row.SummaryText, row.Section = firstSentence(v.Description), otherSettingsSection.ID
	}
	shownLabel := v.Label
	if row.FlagLabel != "" {
		shownLabel = row.FlagLabel
	}
	kind := row.Format
	if kind == "" && v.Type == application_context.SettingTypeDuration {
		kind = "duration"
	}
	// The hint line shows the unit and the zero/empty meanings, so they count
	// as visible: matching them must not open More detail.
	row.SearchVisible = strings.ToLower(strings.Join([]string{shownLabel, row.SummaryText, row.Unit, row.ZeroMeans, row.EmptyMeans}, " "))
	more := []string{v.Description, v.Key, row.BootFlag, row.EnvVar, row.TakesEffect}
	if row.FlagLabel != "" {
		more = append(more, v.Label)
	}
	row.SearchMore = strings.ToLower(strings.Join(more, " "))
	row.SearchText = strings.ToLower(strings.Join([]string{
		v.Label, row.FlagLabel, row.SummaryText, v.Description, v.Key, strings.ReplaceAll(v.Key, "_", " "),
		row.Keywords, row.BootFlag, row.EnvVar, row.ZeroMeans, row.EmptyMeans, row.Unit, formatSearchWords[kind],
	}, " "))
	return row
}

// buildSettingsSections places every non-AI view into its page section, in
// presentation order. Unknown keys go to a trailing "Other" section.
func buildSettingsSections(views []application_context.SettingView) []settingsSectionView {
	byKey := make(map[string]application_context.SettingView, len(views))
	var unknown []application_context.SettingView
	pres := presentationByKey()
	for _, v := range views {
		if v.Group == application_context.GroupAI {
			continue
		}
		byKey[v.Key] = v
		if _, ok := pres[v.Key]; !ok {
			unknown = append(unknown, v)
		}
	}
	sections := make([]settingsSectionView, 0, len(runtimeSettingsSections)+1)
	for _, def := range runtimeSettingsSections {
		sec := settingsSectionView{ID: def.ID, Heading: def.Heading}
		for _, p := range settingPresentations {
			if p.Section != def.ID {
				continue
			}
			if v, ok := byKey[p.Key]; ok {
				sec.Rows = append(sec.Rows, newSettingRow(v, p, true))
			}
		}
		if len(sec.Rows) > 0 {
			sections = append(sections, sec)
		}
	}
	if len(unknown) > 0 {
		sort.Slice(unknown, func(i, j int) bool { return unknown[i].Key < unknown[j].Key })
		sec := settingsSectionView{ID: otherSettingsSection.ID, Heading: otherSettingsSection.Heading}
		for _, v := range unknown {
			sec.Rows = append(sec.Rows, newSettingRow(v, settingPresentation{}, false))
		}
		sections = append(sections, sec)
	}
	return sections
}
