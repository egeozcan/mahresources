package application_context

import (
	"encoding/json"
	"errors"
	"fmt"
	stdlog "log"
	"math"
	"sort"
	"strconv"
	"sync"
	"time"

	"mahresources/models"
	"mahresources/models/types"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

// ErrUnknownSetting is returned by Set/Reset when the key is not registered.
// HTTP handlers use errors.Is to map it to 404.
var ErrUnknownSetting = errors.New("unknown setting")

// ErrSettingsStorage deliberately carries no database error: drivers and SQL
// loggers may include the credential-bearing statement or bound parameters.
var ErrSettingsStorage = errors.New("runtime settings storage unavailable")

// SettingsLogger is the minimal logger surface RuntimeSettings needs.
// Production passes a thin adapter over log.Printf; tests pass a stub.
type SettingsLogger interface {
	Warn(format string, args ...any)
	Error(format string, args ...any)
}

// SettingView is the API/UI-facing representation of a single setting.
type SettingView struct {
	Key         string       `json:"key"`
	Label       string       `json:"label"`
	Description string       `json:"description"`
	Group       SettingGroup `json:"group"`
	Type        SettingType  `json:"type"`
	Current     any          `json:"current"`
	BootDefault any          `json:"bootDefault"`
	Overridden  bool         `json:"overridden"`
	UpdatedAt   *time.Time   `json:"updatedAt,omitempty"`
	// Reason is the reason the last change was made with, except while
	// Unavailable is set, when it is why the setting has no effect here.
	Reason string `json:"reason,omitempty"`
	// Unavailable is true when the setting cannot take effect in this
	// deployment (see RuntimeSettings.MarkUnavailable); its control is disabled.
	Unavailable    bool   `json:"unavailable,omitempty"`
	MinNumeric     *int64 `json:"minNumeric,omitempty"`
	MaxNumeric     *int64 `json:"maxNumeric,omitempty"`
	AllowZero      bool   `json:"allowZero,omitempty"`
	Secret         bool   `json:"secret,omitempty"`
	Configured     bool   `json:"configured"`
	BootConfigured bool   `json:"bootConfigured"`
}

type persistedEntry struct {
	value     any
	updatedAt time.Time
	reason    string
}

// Auditor writes an audit log entry. Production implementations delegate to the
// existing Logger (LogFromRequest). The interface keeps RuntimeSettings
// testable in isolation.
type Auditor interface {
	Audit(action, entityType, entityName, message string, details map[string]any, actor AuditActor)
}

// AuditActor is who changed a setting: the client address and, with
// authentication on, the account (UserID 0 when there is none).
type AuditActor struct {
	IP       string
	UserID   uint
	Username string
}

// RuntimeSettings holds a DB-backed cache of runtime-editable overrides.
// Boot-time defaults live in `defaults`; overrides in `overrides`.
// Reads take the RWMutex read-lock; writes take the write-lock.
type RuntimeSettings struct {
	db        *gorm.DB
	log       SettingsLogger
	specs     map[string]SettingSpec
	defaults  map[string]any
	mu        sync.RWMutex
	overrides map[string]persistedEntry
	auditor   Auditor
	// unavailable maps a setting key to why it has no effect in this deployment.
	unavailable map[string]string
}

func NewRuntimeSettings(db *gorm.DB, log SettingsLogger, specs map[string]SettingSpec, defaults map[string]any) *RuntimeSettings {
	return &RuntimeSettings{
		db:        db,
		log:       log,
		specs:     specs,
		defaults:  defaults,
		overrides: make(map[string]persistedEntry),
	}
}

// Load reads persisted rows into the cache. Called once at startup.
// Emits one WARN per key whose override differs from the boot default, and
// one ERROR per row whose stored value fails the spec's bounds check (in
// which case the key is dropped from cache and the getter falls back to the
// boot default).
func (s *RuntimeSettings) Load() error {
	var rows []models.RuntimeSetting
	if err := s.db.Session(&gorm.Session{Logger: logger.Discard}).Find(&rows).Error; err != nil {
		return ErrSettingsStorage
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range rows {
		spec, ok := s.specs[r.Key]
		if !ok {
			// Unknown key in DB (perhaps from a rolled-back deploy). Log and skip.
			s.log.Warn("runtime_settings: unknown key %q in DB, ignoring", r.Key)
			continue
		}
		v, err := decodeSettingValue(string(spec.Type), []byte(r.ValueJSON))
		if err != nil {
			s.log.Error("runtime_settings: decode %q: %v; falling back to boot default", r.Key, settingValueError(spec, err))
			continue
		}
		if err := validateBounds(spec, v); err != nil {
			// A persisted numeric value can fall out of bounds when a later
			// release tightens a spec (e.g. hash_similarity_threshold's max
			// dropped 64 → 11 with image similarity v2). Clamp to the nearest
			// bound to preserve the operator's intent; the DB row keeps the
			// original value so it comes back if bounds widen again. Only
			// non-clampable values (wrong type, string validators) fall back
			// to the boot default.
			clamped, ok := clampToBounds(spec, v)
			if !ok {
				s.log.Error("runtime_settings: persisted %q fails bounds (%v); falling back to boot default", r.Key, settingValueError(spec, err))
				continue
			}
			s.log.Warn("runtime_settings: persisted %q out of bounds (%v); clamped to %v", r.Key, settingValueError(spec, err), settingAuditValue(spec, clamped))
			v = clamped
		}
		s.overrides[r.Key] = persistedEntry{value: v, updatedAt: r.UpdatedAt, reason: r.Reason}
		if bootDefault, ok := s.defaults[r.Key]; ok && bootDefault != v {
			s.log.Warn(`runtime_setting %q override (%v) differs from boot flag (%v)`, r.Key, settingAuditValue(spec, v), settingAuditValue(spec, bootDefault))
		}
	}
	return nil
}

// Set saves one override with the same validation and atomicity as a batch.
// actor is the client address; SetAs also names the account.
func (s *RuntimeSettings) Set(key, rawValue, reason, actor string) error {
	return s.SetAs(key, rawValue, reason, AuditActor{IP: actor})
}

// SetAs is Set attributed to actor.
func (s *RuntimeSettings) SetAs(key, rawValue, reason string, actor AuditActor) error {
	return s.ApplyAs(map[string]string{key: rawValue}, nil, reason, actor)
}

// Reset removes the DB row and cache entry for the key.
func (s *RuntimeSettings) Reset(key, reason, actor string) error {
	return s.ResetAs(key, reason, AuditActor{IP: actor})
}

// ResetAs is Reset attributed to actor.
func (s *RuntimeSettings) ResetAs(key, reason string, actor AuditActor) error {
	return s.ApplyAs(nil, []string{key}, reason, actor)
}

// Apply is ApplyAs with only the client address known.
func (s *RuntimeSettings) Apply(values map[string]string, reset []string, reason, actor string) error {
	return s.ApplyAs(values, reset, reason, AuditActor{IP: actor})
}

// ApplyAs validates the whole mutation before writing, commits its rows in one
// transaction, then publishes them together. Set, Reset and snapshot share the
// same lock so a reader cannot combine different revisions of a profile.
func (s *RuntimeSettings) ApplyAs(values map[string]string, reset []string, reason string, actor AuditActor) error {
	if len(values)+len(reset) == 0 {
		return errors.New("no settings to update")
	}
	rows := make(map[string]models.RuntimeSetting, len(values))
	parsed := make(map[string]any, len(values))
	keys := make([]string, 0, len(values)+len(reset))
	now := time.Now()
	for key, raw := range values {
		spec, ok := s.specs[key]
		if !ok {
			return fmt.Errorf("%w: %q", ErrUnknownSetting, key)
		}
		v, err := parseSettingValue(spec, raw)
		if err != nil {
			return fmt.Errorf("parse %q: %w", key, settingValueError(spec, err))
		}
		if err := validateBounds(spec, v); err != nil {
			return fmt.Errorf("validate %q: %w", key, settingValueError(spec, err))
		}
		encoded, err := encodeSettingValue(string(spec.Type), v)
		if err != nil {
			return fmt.Errorf("encode %q: %w", key, settingValueError(spec, err))
		}
		rows[key] = models.RuntimeSetting{Key: key, ValueJSON: string(encoded), Reason: reason, UpdatedAt: now}
		parsed[key] = v
		keys = append(keys, key)
	}
	seen := make(map[string]bool, len(reset))
	for _, key := range reset {
		if _, ok := s.specs[key]; !ok {
			return fmt.Errorf("%w: %q", ErrUnknownSetting, key)
		}
		if _, set := values[key]; set || seen[key] {
			return fmt.Errorf("setting %q occurs more than once", key)
		}
		seen[key] = true
		keys = append(keys, key)
	}
	sort.Strings(keys)
	s.mu.Lock()
	// Suppress SQL/slow-query logs even on driver failure. Bound values and
	// driver error text can both contain credentials; return only the sentinel.
	err := s.db.Session(&gorm.Session{Logger: logger.Discard}).Transaction(func(tx *gorm.DB) error {
		for _, key := range keys {
			if row, set := rows[key]; set {
				// Insert the setting, or overwrite the stored one.
				if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error; err != nil {
					return err
				}
			} else if err := tx.Delete(&models.RuntimeSetting{}, "key = ?", key).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		s.mu.Unlock()
		return ErrSettingsStorage
	}
	oldValues := make(map[string]any, len(keys))
	for _, key := range keys {
		oldValues[key], _ = s.overrideOrDefaultLocked(key)
		if v, set := parsed[key]; set {
			s.overrides[key] = persistedEntry{value: v, updatedAt: now, reason: reason}
		} else {
			delete(s.overrides, key)
		}
	}
	a := s.auditor
	s.mu.Unlock()
	// Auditing uses another DB write, so it must happen after the settings
	// transaction releases SQLite's writer lock.
	if a != nil {
		for _, key := range keys {
			spec := s.specs[key]
			v, set := parsed[key]
			action, suffix := models.LogActionUpdate, ""
			if !set {
				v = s.defaults[key]
				action, suffix = models.LogActionReset, "reset; "
			}
			oldValue, newValue := settingAuditValue(spec, oldValues[key]), settingAuditValue(spec, v)
			msg := fmt.Sprintf("%s: %v → %v (%sreason: %s)", key, oldValue, newValue, suffix, reason)
			a.Audit(action, "runtime_setting", key, msg, map[string]any{
				"oldValue": oldValue, "newValue": newValue, "reason": reason, "type": string(spec.Type),
			}, actor)
		}
	}
	return nil
}

func settingValueError(spec SettingSpec, err error) error {
	if spec.Secret {
		return errors.New("invalid secret value")
	}
	return err
}

func settingAuditValue(spec SettingSpec, value any) any {
	if spec.Secret {
		return "[redacted]"
	}
	return value
}

// List returns a stable-order snapshot of all registered settings for the UI/API.
func (s *RuntimeSettings) List() []SettingView {
	s.mu.RLock()
	defer s.mu.RUnlock()
	views := make([]SettingView, 0, len(s.specs))
	// Stable display order: sort by (Group, Key).
	order := sortedSpecKeys(s.specs)
	for _, k := range order {
		spec := s.specs[k]
		view := SettingView{
			Key: spec.Key, Label: spec.Label, Description: spec.Description,
			Group: spec.Group, Type: spec.Type,
			BootDefault: s.defaults[k],
			Current:     s.defaults[k],
		}
		if spec.Type != SettingTypeString {
			view.MinNumeric = ptrInt64(spec.MinNumeric)
			view.MaxNumeric = ptrInt64(spec.MaxNumeric)
			view.AllowZero = spec.AllowZero
		}
		if entry, ok := s.overrides[k]; ok {
			view.Current = entry.value
			view.Overridden = true
			t := entry.updatedAt
			view.UpdatedAt = &t
			view.Reason = entry.reason
		}
		if reason, ok := s.unavailable[k]; ok {
			view.Unavailable, view.Reason = true, reason
		}
		if spec.Secret {
			view.Secret = true
			view.Configured = settingSecretConfigured(view.Current)
			view.BootConfigured = settingSecretConfigured(view.BootDefault)
			view.Current, view.BootDefault = nil, nil
		}
		views = append(views, view)
	}
	return views
}

func settingSecretConfigured(value any) bool {
	s, _ := value.(string)
	return s != ""
}

// snapshot is server-only: its raw values must never enter a public view.
func (s *RuntimeSettings) snapshot(keys []string) map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	values := make(map[string]any, len(keys))
	for _, key := range keys {
		values[key], _ = s.overrideOrDefaultLocked(key)
	}
	return values
}

// getRaw is the internal accessor that typed getters in Task 4 use.
func (s *RuntimeSettings) getRaw(key string) (any, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if entry, ok := s.overrides[key]; ok {
		return entry.value, true
	}
	if d, ok := s.defaults[key]; ok {
		return d, true
	}
	return nil, false
}

// SetAuditor configures the auditor used by Set/Reset. If nil (the default),
// no audit row is written — useful in unit tests that don't care.
func (s *RuntimeSettings) SetAuditor(a Auditor) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.auditor = a
}

// overrideOrDefaultLocked returns the current effective value under the lock.
// Caller must hold s.mu (read or write).
// The second return value is true when the value comes from an override,
// false when it falls back to the boot default.
func (s *RuntimeSettings) overrideOrDefaultLocked(key string) (any, bool) {
	if e, ok := s.overrides[key]; ok {
		return e.value, true
	}
	if d, ok := s.defaults[key]; ok {
		return d, false
	}
	return nil, false
}

// parseSettingValue turns the CLI/HTTP string form into the typed value.
// Accepts:
//
//	int64/int: decimal integer; byte suffixes (K, M, G, T; base 2) for size keys.
//	uint64:    decimal integer.
//	duration:  time.ParseDuration format (e.g. "30s", "5m", "2h").
//	string:    raw.
func parseSettingValue(spec SettingSpec, raw string) (any, error) {
	switch spec.Type {
	case SettingTypeInt64:
		n, err := parseIntWithByteSuffix(raw)
		if err != nil {
			return nil, err
		}
		return n, nil
	case SettingTypeInt:
		n, err := parseIntWithByteSuffix(raw)
		if err != nil {
			return nil, err
		}
		if n > int64(^uint(0)>>1) || n < -(int64(^uint(0)>>1)-1) {
			return nil, fmt.Errorf("value out of int range")
		}
		return int(n), nil
	case SettingTypeUint64:
		u, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("parse uint64: %w", err)
		}
		return u, nil
	case SettingTypeDuration:
		d, err := time.ParseDuration(raw)
		if err != nil {
			return nil, fmt.Errorf("parse duration: %w", err)
		}
		return d, nil
	case SettingTypeString:
		return raw, nil
	}
	return nil, fmt.Errorf("unknown type %q", spec.Type)
}

// parseIntWithByteSuffix accepts a decimal number with an optional K/M/G/T
// suffix (base 2: 1K = 1024). Plain integers also work. Negative values allowed.
func parseIntWithByteSuffix(raw string) (int64, error) {
	if len(raw) == 0 {
		return 0, fmt.Errorf("empty")
	}
	mult := int64(1)
	body := raw
	switch raw[len(raw)-1] {
	case 'K', 'k':
		mult, body = 1<<10, raw[:len(raw)-1]
	case 'M', 'm':
		mult, body = 1<<20, raw[:len(raw)-1]
	case 'G', 'g':
		mult, body = 1<<30, raw[:len(raw)-1]
	case 'T', 't':
		mult, body = 1<<40, raw[:len(raw)-1]
	}
	n, err := strconv.ParseInt(body, 10, 64)
	if err != nil {
		return 0, err
	}
	if mult > 1 && (n > math.MaxInt64/mult || n < math.MinInt64/mult) {
		return 0, fmt.Errorf("value %q is too large", raw)
	}
	return n * mult, nil
}

// clampToBounds returns v clamped into the spec's numeric bounds and true when
// the spec type is clampable. Strings (and type mismatches) return false. Used
// only by Load; Set keeps rejecting out-of-bounds values outright.
func clampToBounds(spec SettingSpec, v any) (any, bool) {
	clamp := func(n int64) int64 {
		if n < spec.MinNumeric {
			return spec.MinNumeric
		}
		if n > spec.MaxNumeric {
			return spec.MaxNumeric
		}
		return n
	}
	switch spec.Type {
	case SettingTypeInt64:
		n, ok := v.(int64)
		if !ok {
			return nil, false
		}
		return clamp(n), true
	case SettingTypeInt:
		n, ok := v.(int)
		if !ok {
			return nil, false
		}
		return int(clamp(int64(n))), true
	case SettingTypeUint64:
		n, ok := v.(uint64)
		if !ok {
			return nil, false
		}
		if int64(n) < 0 { // above MaxInt64: certainly over any spec max
			return uint64(spec.MaxNumeric), true
		}
		return uint64(clamp(int64(n))), true
	case SettingTypeDuration:
		d, ok := v.(time.Duration)
		if !ok {
			return nil, false
		}
		return time.Duration(clamp(int64(d))), true
	}
	return nil, false
}

func validateBounds(spec SettingSpec, v any) error {
	switch spec.Type {
	case SettingTypeInt64:
		n, ok := v.(int64)
		if !ok {
			return fmt.Errorf("validateBounds %q: want int64, got %T", spec.Key, v)
		}
		if n == 0 && spec.AllowZero {
			return nil
		}
		if n < spec.MinNumeric || n > spec.MaxNumeric {
			return fmt.Errorf("value %d out of bounds [%d, %d]", n, spec.MinNumeric, spec.MaxNumeric)
		}
	case SettingTypeInt:
		ni, ok := v.(int)
		if !ok {
			return fmt.Errorf("validateBounds %q: want int, got %T", spec.Key, v)
		}
		n := int64(ni)
		if n == 0 && spec.AllowZero {
			return nil
		}
		if n < spec.MinNumeric || n > spec.MaxNumeric {
			return fmt.Errorf("value %d out of bounds [%d, %d]", n, spec.MinNumeric, spec.MaxNumeric)
		}
	case SettingTypeUint64:
		u, ok := v.(uint64)
		if !ok {
			return fmt.Errorf("validateBounds %q: want uint64, got %T", spec.Key, v)
		}
		if u == 0 && spec.AllowZero {
			return nil
		}
		if int64(u) < spec.MinNumeric || int64(u) > spec.MaxNumeric {
			return fmt.Errorf("value %d out of bounds [%d, %d]", u, spec.MinNumeric, spec.MaxNumeric)
		}
	case SettingTypeDuration:
		dv, ok := v.(time.Duration)
		if !ok {
			return fmt.Errorf("validateBounds %q: want time.Duration, got %T", spec.Key, v)
		}
		d := int64(dv)
		if d < spec.MinNumeric || d > spec.MaxNumeric {
			return fmt.Errorf("duration %v out of bounds [%v, %v]", time.Duration(d), time.Duration(spec.MinNumeric), time.Duration(spec.MaxNumeric))
		}
	case SettingTypeString:
		s, ok := v.(string)
		if !ok {
			return fmt.Errorf("validateBounds %q: want string, got %T", spec.Key, v)
		}
		if spec.StringValidator != nil {
			return spec.StringValidator(s)
		}
	}
	return nil
}

// groupDisplayOrder sets the UI ordering. Groups not listed fall to the end in
// alphabetical order (safety net for any future group that forgets to register
// here).
var groupDisplayOrder = []SettingGroup{
	GroupUploads,
	GroupQueries,
	GroupRemoteDownloads,
	GroupJobs,
	GroupSharing,
	GroupDocs,
	GroupDeduplication,
	GroupAI,
	GroupExports,
}

func groupOrderIndex(g SettingGroup) int {
	for i, known := range groupDisplayOrder {
		if known == g {
			return i
		}
	}
	return len(groupDisplayOrder) // unknown → sorts after all known groups
}

func sortedSpecKeys(m map[string]SettingSpec) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := m[keys[i]], m[keys[j]]
		ai, bi := groupOrderIndex(a.Group), groupOrderIndex(b.Group)
		if ai != bi {
			return ai < bi
		}
		return a.Key < b.Key
	})
	return keys
}

func ptrInt64(v int64) *int64 { return &v }

func (s *RuntimeSettings) MaxUploadSize() int64 { v, _ := s.getRaw(KeyMaxUploadSize); return v.(int64) }
func (s *RuntimeSettings) MaxImportSize() int64 { v, _ := s.getRaw(KeyMaxImportSize); return v.(int64) }
func (s *RuntimeSettings) MRQLDefaultLimit() int {
	v, _ := s.getRaw(KeyMRQLDefaultLimit)
	return v.(int)
}
func (s *RuntimeSettings) MRQLPageQueryBudget() int {
	v, _ := s.getRaw(KeyMRQLPageQueryBudget)
	return v.(int)
}
func (s *RuntimeSettings) MRQLQueryTimeout() time.Duration {
	v, _ := s.getRaw(KeyMRQLQueryTimeout)
	return v.(time.Duration)
}
func (s *RuntimeSettings) ExportRetention() time.Duration {
	v, _ := s.getRaw(KeyExportRetention)
	return v.(time.Duration)
}
func (s *RuntimeSettings) RemoteConnectTimeout() time.Duration {
	v, _ := s.getRaw(KeyRemoteConnectTimeout)
	return v.(time.Duration)
}
func (s *RuntimeSettings) RemoteIdleTimeout() time.Duration {
	v, _ := s.getRaw(KeyRemoteIdleTimeout)
	return v.(time.Duration)
}

// RemoteUserAgent is the User-Agent the host's own fetches send. Empty means
// no operator has configured one, and the caller substitutes
// hostfetch.DefaultUserAgent.
func (s *RuntimeSettings) RemoteUserAgent() string {
	v, _ := s.getRaw(KeyRemoteUserAgent)
	ua, _ := v.(string)
	return ua
}

func (s *RuntimeSettings) RemoteOverallTimeout() time.Duration {
	v, _ := s.getRaw(KeyRemoteOverallTimeout)
	return v.(time.Duration)
}

// DownloadFailedRetention is how long a failed or cancelled download stays in
// the download history.
func (s *RuntimeSettings) DownloadFailedRetention() time.Duration {
	v, _ := s.getRaw(KeyDownloadFailedRetention)
	return v.(time.Duration)
}

// DownloadHistoryRetention is how long a completed download stays in the
// download history.
func (s *RuntimeSettings) DownloadHistoryRetention() time.Duration {
	v, _ := s.getRaw(KeyDownloadHistoryRetention)
	return v.(time.Duration)
}

// DownloadCockpitLimit is how many of the newest jobs the jobs panel renders.
func (s *RuntimeSettings) DownloadCockpitLimit() int {
	v, _ := s.getRaw(KeyDownloadCockpitLimit)
	return v.(int)
}

// JobReplayRetention is how long a finished Job's encrypted replay input stays
// readable after it finishes. It bounds the envelope, never the Job's history.
//
// Read with the two-value form the way RemoteUserAgent is, rather than the
// panicking one the numeric accessors use: this value is read on the Job
// lifecycle path, and a settings service built without it — a test fixture, an
// embed — must answer "not configured" so the caller falls back to the boot
// default, not panic inside a terminal transition.
func (s *RuntimeSettings) JobReplayRetention() time.Duration {
	v, ok := s.getRaw(KeyJobReplayRetention)
	if !ok {
		return 0
	}
	d, _ := v.(time.Duration)
	return d
}

// JobHistoryRetention is how long a succeeded or cancelled Job's history stays
// after it finishes. Read with the two-value form for the reason
// JobReplayRetention documents: this value is read on the Job lifecycle path, and
// a settings service built without it must answer "not configured" so the caller
// falls back to the default, not panic inside a terminal transition.
func (s *RuntimeSettings) JobHistoryRetention() time.Duration {
	v, ok := s.getRaw(KeyJobHistoryRetention)
	if !ok {
		return 0
	}
	d, _ := v.(time.Duration)
	return d
}

// JobAttentionRetention is how long a failed or interrupted Job's history stays
// after it finishes.
func (s *RuntimeSettings) JobAttentionRetention() time.Duration {
	v, ok := s.getRaw(KeyJobAttentionRetention)
	if !ok {
		return 0
	}
	d, _ := v.(time.Duration)
	return d
}

// JobPinLimit is how many Jobs one user may pin.
func (s *RuntimeSettings) JobPinLimit() int {
	v, ok := s.getRaw(KeyJobPinLimit)
	if !ok {
		return 0
	}
	n, _ := v.(int)
	return n
}

// UploadConcurrency is how many files the bulk upload widget sends at once.
func (s *RuntimeSettings) UploadConcurrency() int {
	v, _ := s.getRaw(KeyUploadConcurrency)
	return v.(int)
}

// UploadWidgetFileCount is the file count above which the create-resource page
// switches from the native multi-file post to the client-side upload widget.
func (s *RuntimeSettings) UploadWidgetFileCount() int {
	v, _ := s.getRaw(KeyUploadWidgetFileCount)
	return v.(int)
}

// UploadWidgetSizeBytes is the total selection size above which the
// create-resource page switches to the client-side upload widget.
func (s *RuntimeSettings) UploadWidgetSizeBytes() int64 {
	v, _ := s.getRaw(KeyUploadWidgetSizeBytes)
	return v.(int64)
}

// DownloadSettings adapter methods — satisfy download_queue.DownloadSettings
// without leaking the download_queue package into the service layer.
func (s *RuntimeSettings) ConnectTimeout() time.Duration { return s.RemoteConnectTimeout() }
func (s *RuntimeSettings) IdleTimeout() time.Duration    { return s.RemoteIdleTimeout() }
func (s *RuntimeSettings) OverallTimeout() time.Duration { return s.RemoteOverallTimeout() }
func (s *RuntimeSettings) UserAgent() string             { return s.RemoteUserAgent() }

// ExportRetention already exists on RuntimeSettings (see above).
func (s *RuntimeSettings) SharePublicURL() string {
	v, _ := s.getRaw(KeySharePublicURL)
	return v.(string)
}
func (s *RuntimeSettings) DocsSiteBaseURL() string {
	v, _ := s.getRaw(KeyDocsSiteBaseURL)
	return v.(string)
}
func (s *RuntimeSettings) DocsLinksDisabled() bool {
	v, _ := s.getRaw(KeyDocsLinksDisabled)
	n, _ := v.(int)
	return n != 0
}

// NoteAppsBrowserApproval is the stored strict-mode value. Whether it is in
// effect also depends on sign-in being on (MahresourcesContext.NoteAppsBrowserApproval).
func (s *RuntimeSettings) NoteAppsBrowserApproval() bool {
	v, _ := s.getRaw(KeyNoteAppsBrowserApproval)
	n, _ := v.(int)
	return n != 0
}

// PluginAIAllowPlainHTTP reports whether plugins may ask an AI over a connection
// on which the approval cannot be protected (setting == 1).
func (s *RuntimeSettings) PluginAIAllowPlainHTTP() bool {
	v, _ := s.getRaw(settingAIPluginAllowPlainHTTP)
	n, _ := v.(int)
	return n != 0
}

// MarkUnavailable records why a setting cannot take effect in this deployment.
// List reports it as Unavailable with the text in Reason, which the settings
// page shows beside a disabled control. The setting's value is untouched.
func (s *RuntimeSettings) MarkUnavailable(key, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.unavailable == nil {
		s.unavailable = map[string]string{}
	}
	if reason == "" {
		delete(s.unavailable, key)
		return
	}
	s.unavailable[key] = reason
}

func (s *RuntimeSettings) HashSimilarityThreshold() int {
	v, _ := s.getRaw(KeyHashSimilarityThreshold)
	return v.(int)
}
func (s *RuntimeSettings) HashAHashThreshold() uint64 {
	v, _ := s.getRaw(KeyHashAHashThreshold)
	return v.(uint64)
}

// HashBackfillPaused reports whether the v2 hash backfill is paused (setting == 1).
func (s *RuntimeSettings) HashBackfillPaused() bool {
	v, _ := s.getRaw(KeyHashBackfillPaused)
	n, _ := v.(int)
	return n != 0
}

// NewContextAuditor returns an Auditor that writes log_entries rows directly
// via the context's GORM handle. IPAddress is populated from the `actor`
// argument (callers pass the request's client IP). RequestPath and UserAgent
// are left empty — the runtime-settings flow doesn't thread the full
// *http.Request through RuntimeSettings.Set/Reset, so we preserve the single
// most-important audit signal (origin IP) rather than all three.
func NewContextAuditor(ctx *MahresourcesContext) Auditor {
	return &contextAuditor{ctx: ctx}
}

type contextAuditor struct{ ctx *MahresourcesContext }

func (a *contextAuditor) Audit(action, entityType, entityName, message string, details map[string]any, actor AuditActor) {
	var detailsJSON types.JSON
	if details != nil {
		if b, err := json.Marshal(details); err == nil {
			detailsJSON = types.JSON(b)
		}
	}
	entry := models.LogEntry{
		CreatedAt:  time.Now(),
		Level:      models.LogLevelInfo,
		Action:     action,
		EntityType: entityType,
		EntityID:   nil,
		EntityName: truncateString(entityName, 255),
		Message:    truncateString(message, 1000),
		Details:    detailsJSON,
		// Defensive truncation to LogEntry.IPAddress's 45-char limit: the
		// handler already normalizes via ClientIP but a mistaken caller
		// passing a raw RemoteAddr (host:port) or IPv6-with-port string must
		// not break the audit write on Postgres.
		IPAddress: truncateString(actor.IP, 45),
	}
	if actor.UserID != 0 {
		id := actor.UserID
		entry.UserID = &id
		entry.Username = actor.Username
	}
	// Logging failures never propagate — mirrors the existing Logger behavior.
	if err := a.ctx.db.Create(&entry).Error; err != nil {
		stdlog.Printf("runtime_settings audit: failed to write log_entry: %v", err)
	}
}
