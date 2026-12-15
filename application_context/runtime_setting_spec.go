package application_context

import (
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"time"

	"mahresources/hostfetch"
	"mahresources/jobs"
)

// SettingType discriminates value encoding on disk.
//
// Both SettingTypeInt and SettingTypeInt64 exist deliberately — the typed
// getters return the matching Go type (int vs int64) so callers don't have
// to cast. The on-disk envelope carries the discriminator, so a blob encoded
// as "int" cannot be silently decoded as "int64" (decodeSettingValue returns
// a type-mismatch error before returning any value).
type SettingType string

const (
	SettingTypeInt64    SettingType = "int64"
	SettingTypeInt      SettingType = "int"
	SettingTypeUint64   SettingType = "uint64"
	SettingTypeDuration SettingType = "duration"
	SettingTypeString   SettingType = "string"
)

// SettingGroup is the UI grouping label. Stable machine identifier.
type SettingGroup string

const (
	GroupUploads         SettingGroup = "uploads"
	GroupQueries         SettingGroup = "queries"
	GroupRemoteDownloads SettingGroup = "remote_downloads"
	GroupSharing         SettingGroup = "sharing"
	GroupDocs            SettingGroup = "docs"
	GroupDeduplication   SettingGroup = "deduplication"
	GroupExports         SettingGroup = "exports"
	GroupJobs            SettingGroup = "jobs"
)

// SettingSpec carries type, display metadata, and validation bounds for one key.
type SettingSpec struct {
	Key         string
	Label       string
	Description string
	Group       SettingGroup
	Type        SettingType
	// Secret values are write-only through public settings views and diagnostics.
	Secret bool
	// Bounds interpretation depends on Type:
	//   int64, int, uint64, duration (nanos)  → MinNumeric / MaxNumeric inclusive
	//   string  → validated via StringValidator (nil = no validation)
	// AllowZero for numeric types lets 0 bypass MinNumeric (e.g. "unlimited").
	MinNumeric      int64
	MaxNumeric      int64
	AllowZero       bool
	StringValidator func(string) error
}

// envelope is the on-disk JSON shape stored in runtime_settings.value_json.
type envelope struct {
	Type  string          `json:"type"`
	Value json.RawMessage `json:"value"`
}

func encodeSettingValue(typ string, v any) ([]byte, error) {
	var raw []byte
	var err error
	switch typ {
	case string(SettingTypeInt64):
		if cast, ok := v.(int64); ok {
			raw, err = json.Marshal(cast)
		} else {
			return nil, fmt.Errorf("encode: want int64, got %T", v)
		}
	case string(SettingTypeInt):
		if cast, ok := v.(int); ok {
			raw, err = json.Marshal(cast)
		} else {
			return nil, fmt.Errorf("encode: want int, got %T", v)
		}
	case string(SettingTypeUint64):
		if cast, ok := v.(uint64); ok {
			raw, err = json.Marshal(cast)
		} else {
			return nil, fmt.Errorf("encode: want uint64, got %T", v)
		}
	case string(SettingTypeDuration):
		if cast, ok := v.(time.Duration); ok {
			raw, err = json.Marshal(int64(cast))
		} else {
			return nil, fmt.Errorf("encode: want duration, got %T", v)
		}
	case string(SettingTypeString):
		if cast, ok := v.(string); ok {
			raw, err = json.Marshal(cast)
		} else {
			return nil, fmt.Errorf("encode: want string, got %T", v)
		}
	default:
		return nil, fmt.Errorf("encode: unknown type %q", typ)
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(envelope{Type: typ, Value: raw})
}

func decodeSettingValue(typ string, data []byte) (any, error) {
	var env envelope
	if err := json.Unmarshal(data, &env); err != nil {
		return nil, fmt.Errorf("decode envelope: %w", err)
	}
	if env.Type != typ {
		return nil, fmt.Errorf("decode: type mismatch: stored=%q expected=%q", env.Type, typ)
	}
	switch typ {
	case string(SettingTypeInt64):
		var v int64
		if err := json.Unmarshal(env.Value, &v); err != nil {
			return nil, fmt.Errorf("decode %s value: %w", typ, err)
		}
		return v, nil
	case string(SettingTypeInt):
		var v int
		if err := json.Unmarshal(env.Value, &v); err != nil {
			return nil, fmt.Errorf("decode %s value: %w", typ, err)
		}
		return v, nil
	case string(SettingTypeUint64):
		var v uint64
		if err := json.Unmarshal(env.Value, &v); err != nil {
			return nil, fmt.Errorf("decode %s value: %w", typ, err)
		}
		return v, nil
	case string(SettingTypeDuration):
		var nanos int64
		if err := json.Unmarshal(env.Value, &nanos); err != nil {
			return nil, fmt.Errorf("decode %s value: %w", typ, err)
		}
		return time.Duration(nanos), nil
	case string(SettingTypeString):
		var v string
		if err := json.Unmarshal(env.Value, &v); err != nil {
			return nil, fmt.Errorf("decode %s value: %w", typ, err)
		}
		return v, nil
	}
	return nil, fmt.Errorf("decode: unknown type %q", typ)
}

// DefaultDocsSiteBaseURL is the published docs URL used unless an operator
// overrides it via env/flag or runtime settings.
const (
	DefaultDocsSiteBaseURL = "https://egeozcan.github.io/mahresources"
)

// Stable machine keys — also the primary keys in runtime_settings.
const (
	KeyMaxUploadSize            = "max_upload_size"
	KeyMaxImportSize            = "max_import_size"
	KeyMRQLDefaultLimit         = "mrql_default_limit"
	KeyMRQLPageQueryBudget      = "mrql_page_query_budget"
	KeyMRQLQueryTimeout         = "mrql_query_timeout"
	KeyExportRetention          = "export_retention"
	KeyRemoteConnectTimeout     = "remote_connect_timeout"
	KeyRemoteIdleTimeout        = "remote_idle_timeout"
	KeyRemoteOverallTimeout     = "remote_overall_timeout"
	KeyRemoteUserAgent          = "remote_user_agent"
	KeyDownloadFailedRetention  = "download_failed_retention"
	KeyDownloadHistoryRetention = "download_history_retention"
	KeyDownloadCockpitLimit     = "download_cockpit_limit"
	KeySharePublicURL           = "share_public_url"
	KeyDocsSiteBaseURL          = "docs_site_base_url"
	KeyDocsLinksDisabled        = "docs_links_disabled"
	KeyNoteAppsBrowserApproval  = "note_apps_browser_approval"
	KeyHashSimilarityThreshold  = "hash_similarity_threshold"
	KeyHashAHashThreshold       = "hash_ahash_threshold"
	KeyHashBackfillPaused       = "hash_backfill_paused"
	KeyUploadConcurrency        = "upload_concurrency"
	KeyUploadWidgetFileCount    = "upload_widget_file_threshold"
	KeyUploadWidgetSizeBytes    = "upload_widget_size_threshold"
	KeyJobReplayRetention       = "job_replay_retention"
	KeyJobHistoryRetention      = "job_history_retention"
	KeyJobAttentionRetention    = "job_attention_retention"
	KeyJobPinLimit              = "job_pin_limit"
)

// buildSpecs returns the registry of runtime-editable settings.
// Keep the list in display order; the admin UI groups by SettingGroup.
func buildSpecs() map[string]SettingSpec {
	specs := map[string]SettingSpec{
		KeyMaxUploadSize: {
			Key: KeyMaxUploadSize, Label: "Max upload size",
			Description: "Upper bound on one upload request body in bytes. 0 = unlimited. Note this bounds a *request*: a native multi-file form post is capped as a whole, while the client-side bulk upload widget sends one file per request, so it caps each file individually.",
			Group:       GroupUploads, Type: SettingTypeInt64,
			MinNumeric: 1024, MaxNumeric: 1 << 40, AllowZero: true,
		},
		KeyMaxImportSize: {
			Key: KeyMaxImportSize, Label: "Max import size",
			Description: "Upper bound on group-import tar upload size in bytes.",
			Group:       GroupUploads, Type: SettingTypeInt64,
			MinNumeric: 1 << 20, MaxNumeric: 1 << 40,
		},
		KeyMRQLDefaultLimit: {
			Key: KeyMRQLDefaultLimit, Label: "MRQL default LIMIT",
			Description: "Default LIMIT applied to MRQL queries without an explicit LIMIT clause.",
			Group:       GroupQueries, Type: SettingTypeInt,
			MinNumeric: 1, MaxNumeric: 100000,
		},
		KeyMRQLPageQueryBudget: {
			Key: KeyMRQLPageQueryBudget, Label: "MRQL page query budget",
			Description: "Maximum distinct MRQL queries a single page render may execute via inline [mrql] shortcodes. Because Custom* templates render per card, list pages can accumulate many. 0 disables the budget.",
			Group:       GroupQueries, Type: SettingTypeInt,
			MinNumeric: 0, MaxNumeric: 100000, AllowZero: true,
		},
		KeyMRQLQueryTimeout: {
			Key: KeyMRQLQueryTimeout, Label: "MRQL query timeout",
			Description: "Maximum execution time for a single MRQL query.",
			Group:       GroupQueries, Type: SettingTypeDuration,
			MinNumeric: int64(100 * time.Millisecond), MaxNumeric: int64(5 * time.Minute),
		},
		KeyExportRetention: {
			Key: KeyExportRetention, Label: "Export retention",
			Description: "How long completed group-export tars stay on disk before cleanup.",
			Group:       GroupExports, Type: SettingTypeDuration,
			MinNumeric: int64(time.Minute), MaxNumeric: int64(30 * 24 * time.Hour),
		},
		KeyRemoteConnectTimeout: {
			Key: KeyRemoteConnectTimeout, Label: "Remote connect timeout",
			Description: "Timeout for connecting to remote URLs (dial, TLS, response headers).",
			Group:       GroupRemoteDownloads, Type: SettingTypeDuration,
			MinNumeric: int64(time.Second), MaxNumeric: int64(10 * time.Minute),
		},
		KeyRemoteIdleTimeout: {
			Key: KeyRemoteIdleTimeout, Label: "Remote idle timeout",
			Description: "How long to wait before erroring if a remote server stops sending data.",
			Group:       GroupRemoteDownloads, Type: SettingTypeDuration,
			MinNumeric: int64(time.Second), MaxNumeric: int64(time.Hour),
		},
		KeyRemoteOverallTimeout: {
			Key: KeyRemoteOverallTimeout, Label: "Remote overall timeout",
			Description: "Maximum total time for a remote resource download.",
			Group:       GroupRemoteDownloads, Type: SettingTypeDuration,
			MinNumeric: int64(10 * time.Second), MaxNumeric: int64(24 * time.Hour),
		},
		KeyRemoteUserAgent: {
			Key: KeyRemoteUserAgent, Label: "Remote fetch User-Agent",
			Description: "User-Agent the server's own fetches send — the remote resource upload, the download queue, and every HLS playlist, key and segment beneath them. Empty uses a browser-like default, because some media endpoints answer 403 to Go's. Runtime-editable on purpose: a 403 from one platform is a thing to fix without a restart.",
			Group:       GroupRemoteDownloads, Type: SettingTypeString,
			StringValidator: validateRemoteUserAgent,
		},
		KeyDownloadFailedRetention: {
			Key: KeyDownloadFailedRetention, Label: "Failed download retention",
			Description: "How long a failed or cancelled download stays in the download history before it is swept. Cancelled is grouped with failed because both can be retried.",
			Group:       GroupRemoteDownloads, Type: SettingTypeDuration,
			MinNumeric: int64(time.Hour), MaxNumeric: int64(365 * 24 * time.Hour),
		},
		KeyDownloadHistoryRetention: {
			Key: KeyDownloadHistoryRetention, Label: "Completed download retention",
			Description: "How long a successfully completed download stays in the download history. The resource it created is unaffected.",
			Group:       GroupRemoteDownloads, Type: SettingTypeDuration,
			MinNumeric: int64(time.Hour), MaxNumeric: int64(365 * 24 * time.Hour),
		},
		KeyDownloadCockpitLimit: {
			Key: KeyDownloadCockpitLimit, Label: "Jobs panel finished-job rows",
			Description: "How many finished jobs the Jobs drawer shows, newest first. Running, queued and failed jobs are listed regardless; older finished jobs stay on the All jobs page.",
			Group:       GroupRemoteDownloads, Type: SettingTypeInt,
			MinNumeric: 1, MaxNumeric: 200,
		},
		KeyJobReplayRetention: {
			Key: KeyJobReplayRetention, Label: "Job replay retention",
			Description: "How long a finished Job's encrypted replay input stays readable. The window starts when the Job finishes, never when it was accepted, and nonterminal work is never purged whatever this says. The resource or artifact a Job produced is unaffected.",
			Group:       GroupJobs, Type: SettingTypeDuration,
			MinNumeric: int64(time.Hour), MaxNumeric: int64(365 * 24 * time.Hour),
		},
		KeyJobHistoryRetention: {
			Key: KeyJobHistoryRetention, Label: "Job history retention",
			Description: "How long a succeeded or cancelled Job's history stays after it finishes. The window starts at terminal completion, never at acceptance, and blocked or otherwise nonterminal work is never swept whatever this says. The resource or artifact a Job produced is unaffected.",
			Group:       GroupJobs, Type: SettingTypeDuration,
			MinNumeric: int64(time.Hour), MaxNumeric: int64(365 * 24 * time.Hour),
		},
		KeyJobAttentionRetention: {
			Key: KeyJobAttentionRetention, Label: "Job attention retention",
			Description: "How long a failed or interrupted Job's history stays after it finishes. Deliberately longer than the ordinary window, because work that did not succeed is what someone comes back to look at. It starts at terminal completion.",
			Group:       GroupJobs, Type: SettingTypeDuration,
			MinNumeric: int64(time.Hour), MaxNumeric: int64(365 * 24 * time.Hour),
		},
		KeyJobPinLimit: {
			Key: KeyJobPinLimit, Label: "Pinned jobs per user",
			Description: "How many Jobs one user may pin. Pinning exempts a Job's history from ordinary retention, so this bounds how much history one account can keep forever.",
			Group:       GroupJobs, Type: SettingTypeInt,
			MinNumeric: 1, MaxNumeric: 10000,
		},
		KeySharePublicURL: {
			Key: KeySharePublicURL, Label: "Share public URL",
			Description: "Externally-routable base URL for shared notes (e.g. https://share.example.com). Empty = show /s/<token> path only.",
			Group:       GroupSharing, Type: SettingTypeString,
			StringValidator: validateSharePublicURL,
		},
		KeyDocsSiteBaseURL: {
			Key: KeyDocsSiteBaseURL, Label: "Docs site base URL",
			Description: "Base URL for contextual links to the published documentation site.",
			Group:       GroupDocs, Type: SettingTypeString,
			StringValidator: validateDocsSiteBaseURL,
		},
		KeyDocsLinksDisabled: {
			Key: KeyDocsLinksDisabled, Label: "Disable docs links",
			Description: "Set to 1 to hide contextual external documentation links throughout the app. 0 = show links.",
			Group:       GroupDocs, Type: SettingTypeInt,
			MinNumeric: 0, MaxNumeric: 1, AllowZero: true,
		},
		KeyNoteAppsBrowserApproval: {
			Key: KeyNoteAppsBrowserApproval, Label: "Note apps: approve in the browser only",
			Description: "Set to 1 to make enabling a note app's grants, and resuming a paused app, refuse every caller except a signed-in browser session, MCP confirmations included. An agent then ends at an approve link and a person approves on the note page. 0 = a confirmed MCP call may approve too. Turning it off needs a signed-in browser session; an API token can only turn it on. Needs sign-in to be on: with it off this setting has no effect.",
			Group:       GroupSharing, Type: SettingTypeInt,
			MinNumeric: 0, MaxNumeric: 1, AllowZero: true,
		},
		KeyHashSimilarityThreshold: {
			Key: KeyHashSimilarityThreshold, Label: "Hash similarity threshold",
			Description: "Maximum perceptual distance to consider two resources similar. Applied at read time as a filter over COALESCE(p_distance, hamming_distance), so changes take effect instantly with no recompute. v2 pairs are stored up to distance 11, so values above 11 have no additional effect for v2.",
			Group:       GroupDeduplication, Type: SettingTypeInt,
			MinNumeric: 0, MaxNumeric: 11,
		},
		KeyHashAHashThreshold: {
			Key: KeyHashAHashThreshold, Label: "Hash aHash threshold",
			Description: "Max AHash Hamming distance for the secondary similarity check. 0 disables.",
			Group:       GroupDeduplication, Type: SettingTypeUint64,
			MinNumeric: 0, MaxNumeric: 64, AllowZero: true,
		},
		KeyUploadConcurrency: {
			Key: KeyUploadConcurrency, Label: "Bulk upload concurrency",
			Description: "How many files the browser's bulk upload widget sends at once, each as its own request. SQLite has exactly one writer, so values above ~3 buy little there; Postgres tolerates more.",
			Group:       GroupUploads, Type: SettingTypeInt,
			MinNumeric: 1, MaxNumeric: 16,
		},
		KeyUploadWidgetFileCount: {
			Key: KeyUploadWidgetFileCount, Label: "Bulk upload file threshold",
			Description: "Selecting more than this many files on the create-resource page switches to the client-side upload widget, which uploads one file per request and shows progress. At or below it the browser posts the whole batch in one request, as before.",
			Group:       GroupUploads, Type: SettingTypeInt,
			MinNumeric: 1, MaxNumeric: 10000,
		},
		KeyUploadWidgetSizeBytes: {
			Key: KeyUploadWidgetSizeBytes, Label: "Bulk upload size threshold",
			Description: "Selecting files totalling more than this many bytes switches to the client-side upload widget, independently of how many files there are.",
			Group:       GroupUploads, Type: SettingTypeInt64,
			MinNumeric: 1 << 20, MaxNumeric: 1 << 40,
		},
		KeyHashBackfillPaused: {
			Key: KeyHashBackfillPaused, Label: "Pause v2 hash backfill",
			Description: "Set to 1 to pause the incremental v2 perceptual-hash backfill of existing images without disabling the whole hash worker. 0 = running.",
			Group:       GroupDeduplication, Type: SettingTypeInt,
			MinNumeric: 0, MaxNumeric: 1, AllowZero: true,
		},
	}
	addAISettingSpecs(specs)
	return specs
}

func validateSharePublicURL(s string) error {
	if s == "" {
		return nil
	}
	return validateHTTPBaseURL(s)
}

// validateRemoteUserAgent refuses a value net/http would refuse to send.
//
// One definition shared with the boot flag (hostfetch.ValidateUserAgent), so a
// value an operator can set at runtime and a value they can pass at startup are
// held to the same rule. Without the check, the failure is every remote fetch
// erroring at request time while the settings page reported success.
func validateRemoteUserAgent(s string) error {
	return hostfetch.ValidateUserAgent(s)
}

func validateDocsSiteBaseURL(s string) error {
	if s == "" {
		return fmt.Errorf("must not be empty")
	}
	return validateHTTPBaseURL(s)
}

func validateHTTPBaseURL(s string) error {
	u, err := url.Parse(s)
	if err != nil {
		return fmt.Errorf("parse url: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("scheme must be http or https, got %q", u.Scheme)
	}
	if u.Host == "" {
		return fmt.Errorf("host must not be empty")
	}
	return nil
}

// BuildSpecsExported is the main.go-visible accessor for the spec registry.
func BuildSpecsExported() map[string]SettingSpec { return buildSpecs() }

// BuildDefaultsFromConfig snapshots every in-scope setting from the boot-time
// MahresourcesConfig into a map keyed by spec key.
func BuildDefaultsFromConfig(cfg *MahresourcesConfig) map[string]any {
	if cfg == nil {
		cfg = &MahresourcesConfig{}
	}
	docsBaseURL := DefaultDocsSiteBaseURL
	docsLinksDisabled := 0
	noteAppsBrowserApproval := 0
	if cfg.NoteAppsBrowserApproval {
		noteAppsBrowserApproval = 1
	}
	if cfg.DocsSiteBaseURL != "" {
		docsBaseURL = cfg.DocsSiteBaseURL
	}
	if cfg.DocsLinksDisabled {
		docsLinksDisabled = 1
	}
	defaults := map[string]any{
		KeyMaxUploadSize:            cfg.MaxUploadSize,
		KeyMaxImportSize:            cfg.MaxImportSize,
		KeyMRQLDefaultLimit:         cfg.MRQLDefaultLimit,
		KeyMRQLPageQueryBudget:      cfg.MRQLPageQueryBudget,
		KeyMRQLQueryTimeout:         cfg.MRQLQueryTimeoutBoot,
		KeyExportRetention:          cfg.ExportRetention,
		KeyRemoteConnectTimeout:     cfg.RemoteResourceConnectTimeout,
		KeyRemoteIdleTimeout:        cfg.RemoteResourceIdleTimeout,
		KeyRemoteOverallTimeout:     cfg.RemoteResourceOverallTimeout,
		KeyRemoteUserAgent:          cfg.RemoteUserAgent,
		KeyDownloadFailedRetention:  cfg.DownloadFailedRetention,
		KeyDownloadHistoryRetention: cfg.DownloadHistoryRetention,
		KeyDownloadCockpitLimit:     cfg.DownloadCockpitLimit,
		KeySharePublicURL:           cfg.SharePublicURL,
		KeyDocsSiteBaseURL:          docsBaseURL,
		KeyDocsLinksDisabled:        docsLinksDisabled,
		KeyNoteAppsBrowserApproval:  noteAppsBrowserApproval,
		KeyHashSimilarityThreshold:  cfg.HashSimilarityThreshold,
		KeyHashAHashThreshold:       cfg.HashAHashThreshold,
		// Runtime-only operational toggle; defaults to running (not paused).
		KeyHashBackfillPaused: 0,
		// Runtime-only: these govern browser behaviour on the create-resource
		// page, so a restart to change one would be the wrong shape. No flag,
		// no env var, no MahresourcesConfig field — the default is this literal.
		KeyUploadConcurrency:     defaultUploadConcurrency,
		KeyUploadWidgetFileCount: defaultUploadWidgetFileCount,
		KeyUploadWidgetSizeBytes: int64(defaultUploadWidgetSizeBytes),
		// Runtime-only, for the same shape of reason: they bound how long the Job
		// control plane keeps finished work and its sealed input, which is a
		// decision an operator makes about their own disk, not a flag to restart
		// for — and an operator shortening a window should see it apply to the
		// next sweep rather than to the next boot.
		KeyJobReplayRetention: defaultJobReplayRetention,
		// Seeded from the boot flags, and editable at runtime afterwards: an
		// operator shortening a window, or raising a pin limit, should not have
		// to restart the process they are watching.
		KeyJobHistoryRetention:   jobHistoryDefault(cfg),
		KeyJobAttentionRetention: jobAttentionDefault(cfg),
		KeyJobPinLimit:           jobPinLimitDefault(cfg),
	}
	AddAIGenerationDefaults(defaults, TemplateGenerationConfig{APIKey: cfg.DeepSeekAPIKey, Model: cfg.DeepSeekModel, Timeout: cfg.DeepSeekTimeout}, nil)
	return defaults
}

// The three Job retention defaults come from the boot configuration when it names
// one and from the design's own values otherwise, so a flag, an environment
// variable and a runtime override all end up in one place.

func jobHistoryDefault(cfg *MahresourcesConfig) time.Duration {
	if cfg != nil && cfg.JobHistoryRetention > 0 {
		return cfg.JobHistoryRetention
	}
	return defaultJobHistoryRetention
}

func jobAttentionDefault(cfg *MahresourcesConfig) time.Duration {
	if cfg != nil && cfg.JobAttentionRetention > 0 {
		return cfg.JobAttentionRetention
	}
	return defaultJobAttentionRetention
}

func jobPinLimitDefault(cfg *MahresourcesConfig) int {
	if cfg != nil && cfg.JobPinLimit > 0 {
		return cfg.JobPinLimit
	}
	return jobs.DefaultPinLimit
}

// NewStdlibSettingsLogger returns a SettingsLogger backed by the stdlib log package.
func NewStdlibSettingsLogger() SettingsLogger { return stdlibSettingsLogger{} }

type stdlibSettingsLogger struct{}

func (stdlibSettingsLogger) Warn(format string, args ...any)  { log.Printf("WARN: "+format, args...) }
func (stdlibSettingsLogger) Error(format string, args ...any) { log.Printf("ERROR: "+format, args...) }
