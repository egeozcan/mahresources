package models

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"regexp"
	"strings"
	"time"

	"mahresources/constants"

	sqlite3 "github.com/mattn/go-sqlite3"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// plannedIndex is one index a list query is planned around, created outside
// AutoMigrate (see EnsureJobFilterIndexes for why).
type plannedIndex struct {
	name    string
	table   string
	columns string
}

// plannedIndexSpec pairs a plannedIndex with opt-in safety and deduplication
// policies:
//   - refuseOtherTable: when true, an existing index with the same name on
//     another table is rejected as a conflict instead of dropped and recreated
//     on table (used for newly introduced resource name-prefix indexes; legacy
//     index families keep false so stale backup-table copies such as
//     jobs_backup are repaired onto the live table).
//   - allowEquivalent: when true on PostgreSQL, an existing valid non-partial
//     B-tree index covering the same leading keys/collation satisfies the spec
//     without creating the canonical name (used only for
//     idx_resources_name_prefix and PostgreSQL idx_resources_owner_created;
//     other index families such as similarityDistanceIndexes require their
//     exact canonical names to exist).
type plannedIndexSpec struct {
	plannedIndex
	refuseOtherTable bool
	allowEquivalent  bool
}

// definitionMatches reports whether a database's spelling of an index (a
// pg_get_indexdef line or sqlite_master's sql) has exactly this index's key
// list: no extra leading or trailing column, no INCLUDE and no WHERE. The two
// databases respell an expression (casts, extra parentheses, case), so both
// sides are reduced to lower-case with spaces, parentheses, quotes and casts on
// literals removed.
func (p plannedIndex) definitionMatches(def string) bool {
	m := indexKeyList.FindStringSubmatch(def)
	if m == nil {
		return false
	}
	// Postgres spells the access method ("USING btree"); SQLite has none. An
	// index of another method (BRIN, hash) over the same keys cannot serve the
	// ordered seeks the planned index exists for.
	if m[1] != "" && !strings.EqualFold(m[1], "btree") {
		return false
	}
	return normalizeIndexDefinition(m[2]) == normalizeIndexDefinition(p.columns)
}

// indexKeyList captures what sits between the parentheses that open after
// "ON <table> [USING <method>]" and the last closing one. A trailing WHERE or
// INCLUDE is then part of the capture, and so never equals the planned columns.
//
// Both identifiers (the index's and the table's, possibly schema-qualified) are
// matched as runs of quoted names and plain characters, so a schema that needs
// quoting ("my library".resource_similarities) or a name containing "on" parses.
// The pattern is anchored at CREATE INDEX for the same reason: an unanchored
// "on" could be found inside a quoted index name.
var indexKeyList = regexp.MustCompile(`(?is)^\s*create\s+(?:unique\s+)?index\s+(?:concurrently\s+)?(?:if\s+not\s+exists\s+)?` + sqlIdentifier +
	`\s+on\s+(?:only\s+)?` + sqlIdentifier + `\s*(?:using\s+(\w+)\s*)?\((.*)\)\s*$`)

// sqlIdentifier is one possibly qualified, possibly quoted name: quoted parts may
// hold spaces, parentheses and doubled quotes.
const sqlIdentifier = `(?:"(?:[^"]|"")*"|[^\s("])+`

// Only a cast on a literal ('x'::text, 0::bigint) is Postgres respelling the
// same expression. A cast on a column or an expression changes its type, so it
// is kept and the definition no longer matches the planned one.
var (
	stringLiteralCast  = regexp.MustCompile(`('[^']*')::[a-z_]+`)
	numericLiteralCast = regexp.MustCompile(`(^|[^a-z0-9_.])([0-9]+)::[a-z_]+`)
)

// normalizeIndexDefinition reduces a key list to its keys joined by "|". The list
// is split at the commas outside any parenthesis first, because the commas inside
// COALESCE(a, b, c) are arguments of one key and the parentheses around a key are
// only a spelling: dropping the parentheses before the split would make
// (a, COALESCE(b, c, d)) read as the three keys a, b, c, d.
func normalizeIndexDefinition(s string) string {
	keys := splitTopLevel(strings.ToLower(s))
	for i, key := range keys {
		key = strings.NewReplacer(" ", "", "\n", "", "\t", "", "(", "", ")", "", `"`, "").Replace(key)
		key = stringLiteralCast.ReplaceAllString(key, "$1")
		keys[i] = numericLiteralCast.ReplaceAllString(key, "$1$2")
	}
	return strings.Join(keys, "|")
}

// splitTopLevel splits s at the commas that sit outside every parenthesis and
// outside a quoted name or string literal.
func splitTopLevel(s string) []string {
	var keys []string
	depth, start := 0, 0
	var quote rune
	for i, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0 // a doubled quote closes and reopens, which lands in the same state
			}
		case r == '"' || r == '\'':
			quote = r
		case r == '(':
			depth++
		case r == ')':
			depth--
		case r == ',' && depth == 0:
			keys = append(keys, s[start:i])
			start = i + 1
		}
	}
	return append(keys, s[start:])
}

// isExpression reports an index over an expression (its column list holds a
// parenthesis). The database spells such a definition back in its own way, so
// an existing one is accepted by name, table, validity and plainness rather
// than by comparing its columns.
func (i plannedIndex) isExpression() bool { return strings.Contains(i.columns, "(") }

// plannedIndexKey is one parsed key entry from plannedIndex.columns — either a
// plain column (column != "") or an expression (expr != ""), each with an
// optional COLLATE clause.
type plannedIndexKey struct {
	column          string
	expr            string
	collationSchema string // optional schema qualifier (e.g. "pg_catalog")
	collation       string // empty when no explicit COLLATE clause was given
}

func (k plannedIndexKey) postgresCollation() string {
	if k.collation == "" {
		return ""
	}
	if k.collationSchema != "" {
		return k.collationSchema + "." + k.collation
	}
	return "pg_catalog." + k.collation
}

// plannedKeySpec matches one simple column key with an optional COLLATE clause,
// such as `name`, `"name"`, `name COLLATE BINARY`, `name COLLATE "C"`, or
// `name COLLATE pg_catalog."C"`.
var plannedKeySpec = regexp.MustCompile(`(?i)^\s*(?:"([a-z_][a-z0-9_]*)"|([a-z_][a-z0-9_]*))(?:\s+collate\s+(?:(?:"([^"]+)"|([a-z_][a-z0-9_]*))\s*\.\s*)?(?:"([^"]+)"|([a-z_][a-z0-9_]*)))?\s*$`)

// trailingCollateSpec matches an optional COLLATE clause at the very end of a
// PostgreSQL index key expression (rejecting keys with trailing DESC, NULLS
// FIRST, or non-default operator classes).
var trailingCollateSpec = regexp.MustCompile(`(?i)\s+collate\s+(?:(?:"([^"]+)"|([a-z_][a-z0-9_]*))\s*\.\s*)?(?:"([^"]+)"|([a-z_][a-z0-9_]*))\s*$`)

func (p plannedIndex) parsedKeys() ([]plannedIndexKey, bool) {
	parts := splitTopLevel(p.columns)
	keys := make([]plannedIndexKey, 0, len(parts))
	for _, part := range parts {
		m := plannedKeySpec.FindStringSubmatch(part)
		if m == nil {
			return nil, false
		}
		col := m[1]
		if col == "" {
			col = strings.ToLower(m[2])
		}
		schema := m[3]
		if schema == "" && m[4] != "" {
			schema = strings.ToLower(m[4])
		}
		coll := m[5]
		if coll == "" {
			coll = m[6]
		}
		keys = append(keys, plannedIndexKey{
			column:          col,
			collationSchema: schema,
			collation:       coll,
		})
	}
	return keys, len(keys) > 0
}

// parsedPostgresKeys parses plain column keys and expression keys (each with an
// optional trailing COLLATE clause) for PostgreSQL index inspection and
// equivalence matching.
func (p plannedIndex) parsedPostgresKeys() ([]plannedIndexKey, bool) {
	parts := splitTopLevel(p.columns)
	keys := make([]plannedIndexKey, 0, len(parts))
	for _, part := range parts {
		if m := plannedKeySpec.FindStringSubmatch(part); m != nil {
			col := m[1]
			if col == "" {
				col = strings.ToLower(m[2])
			}
			schema := m[3]
			if schema == "" && m[4] != "" {
				schema = strings.ToLower(m[4])
			}
			coll := m[5]
			if coll == "" {
				coll = m[6]
			}
			keys = append(keys, plannedIndexKey{
				column:          col,
				collationSchema: schema,
				collation:       coll,
			})
			continue
		}
		trimmed := strings.TrimSpace(part)
		if !strings.Contains(trimmed, "(") {
			return nil, false
		}
		var schema, coll string
		exprPart := trimmed
		if cm := trailingCollateSpec.FindStringSubmatchIndex(trimmed); cm != nil {
			exprPart = strings.TrimSpace(trimmed[:cm[0]])
			sub := trailingCollateSpec.FindStringSubmatch(trimmed)
			schema = sub[1]
			if schema == "" && sub[2] != "" {
				schema = strings.ToLower(sub[2])
			}
			coll = sub[3]
			if coll == "" {
				coll = sub[4]
			}
		}
		if exprPart == "" || normalizePostgresKeyExpr(exprPart) == "" {
			return nil, false
		}
		keys = append(keys, plannedIndexKey{
			expr:            exprPart,
			collationSchema: schema,
			collation:       coll,
		})
	}
	return keys, len(keys) > 0
}

func stripBalancedOuterParens(s string) string {
	for {
		s = strings.TrimSpace(s)
		if len(s) < 2 || s[0] != '(' || s[len(s)-1] != ')' {
			return s
		}
		depth := 0
		var quote byte
		matchesOuter := true
		for i := 0; i < len(s); i++ {
			ch := s[i]
			if quote != 0 {
				if ch == quote {
					quote = 0
				}
				continue
			}
			switch ch {
			case '"', '\'':
				quote = ch
			case '(':
				depth++
			case ')':
				depth--
				if depth == 0 && i < len(s)-1 {
					matchesOuter = false
				}
			}
			if !matchesOuter {
				break
			}
		}
		if !matchesOuter || depth != 0 {
			return s
		}
		s = s[1 : len(s)-1]
	}
}

func isLowerASCIIIdent(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if i == 0 {
			if !((ch >= 'a' && ch <= 'z') || ch == '_') {
				return false
			}
		} else if !((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '_') {
			return false
		}
	}
	return true
}

// normalizePostgresKeyExpr normalizes a PostgreSQL index key expression for
// structural comparison: it unwraps redundant outer parentheses, removes
// literal type casts (e.g. 256::integer, 'x'::text), removes unquoted
// whitespace, unquotes strictly-lowercase double-quoted identifiers (which
// pg_get_indexdef emits for SQL keywords like "left"(name, 256)), and
// lowercases unquoted SQL tokens while preserving exact case and quoting of
// mixed-case or special double-quoted identifiers (e.g. "Name") and
// single-quoted string literals.
func normalizePostgresKeyExpr(s string) string {
	s = stripBalancedOuterParens(s)
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		ch := s[i]
		switch ch {
		case '"':
			end := i + 1
			for end < len(s) {
				if s[end] == '"' {
					if end+1 < len(s) && s[end+1] == '"' {
						end += 2
						continue
					}
					break
				}
				end++
			}
			if end >= len(s) {
				b.WriteString(s[i:])
				i = len(s)
				continue
			}
			inner := s[i+1 : end]
			if isLowerASCIIIdent(inner) {
				b.WriteString(inner)
			} else {
				b.WriteString(s[i : end+1])
			}
			i = end + 1
		case '\'':
			end := i + 1
			for end < len(s) {
				if s[end] == '\'' {
					if end+1 < len(s) && s[end+1] == '\'' {
						end += 2
						continue
					}
					break
				}
				end++
			}
			if end >= len(s) {
				b.WriteString(s[i:])
				i = len(s)
				continue
			}
			b.WriteString(s[i : end+1])
			i = end + 1
		case ' ', '\t', '\n', '\r':
			i++
		default:
			if ch >= 'A' && ch <= 'Z' {
				ch += 'a' - 'A'
			}
			b.WriteByte(ch)
			i++
		}
	}
	norm := b.String()
	norm = stringLiteralCast.ReplaceAllString(norm, "$1")
	norm = numericLiteralCast.ReplaceAllString(norm, "$1$2")
	return norm
}

// jobFilterIndexes serve the list filters added after the jobs tables were
// created:
//
//   - idx_jobs_state_phase and idx_jobs_visible_phase find the "partially
//     completed" Jobs (succeeded with phase partial), which can be a sliver of
//     the succeeded ones, for an administrator (whose reads carry no visibility
//     predicate) and an owner (whose reads lead with it, as idx_jobs_visible
//     does). accepted_at and id close both, as they close the other listing
//     indexes, so the newest-first page is read in index order.
//   - idx_job_links_inbound reads a link from its TO end ("has been retried",
//     "has not been retried"). The unique index leads with type and then from,
//     so it cannot narrow on to_job_id; this one carries from_job_id as well so
//     it covers the far-endpoint join, because SQLite prefers a covering index
//     and without it picked the unique one anyway.
//   - idx_jobs_state_entered and idx_jobs_visible_state_entered read one state
//     newest state change first, for an administrator and for an owner: the
//     listing in state-entered order reads each state of its filter as one
//     such seek (jobs.orderedBranches), which is how the Jobs panel reads its
//     groups on every refresh. idx_jobs_state_phase_entered and
//     idx_jobs_visible_phase_entered are their twins for the partial token,
//     which is a sliver of the succeeded Jobs, and idx_jobs_owner_state_entered
//     serves an administrator's own Jobs (owner=me), whose reads carry no
//     visibility predicate to lead with.
var jobFilterIndexes = []plannedIndex{
	{"idx_jobs_state_phase", "jobs", "state, phase, accepted_at, id"},
	{"idx_jobs_visible_phase", "jobs", "visibility_class, owner_user_id, state, phase, accepted_at, id"},
	{"idx_job_links_inbound", "job_links", "to_job_id, type, from_job_id"},
	{"idx_jobs_state_entered", "jobs", "state, state_entered_at, id"},
	{"idx_jobs_visible_state_entered", "jobs", "visibility_class, owner_user_id, state, state_entered_at, id"},
	{"idx_jobs_state_phase_entered", "jobs", "state, phase, state_entered_at, id"},
	{"idx_jobs_visible_phase_entered", "jobs", "visibility_class, owner_user_id, state, phase, state_entered_at, id"},
	{"idx_jobs_owner_state_entered", "jobs", "owner_user_id, state, state_entered_at, id"},
}

// jobFilterIndexLockKey is the PostgreSQL advisory lock one server holds while
// it builds these indexes.
const jobFilterIndexLockKey = int64(0x4D524A4F42494458)

// EnsureJobFilterIndexes creates the Job list filter indexes that are missing.
//
// They are not AutoMigrate tags because AutoMigrate builds an index with a plain
// CREATE INDEX, and on PostgreSQL that holds a lock blocking every write to the
// table for as long as the build takes — minutes, on a jobs table of millions of
// rows, while other servers sharing the database are trying to record work. On
// PostgreSQL they are built CONCURRENTLY instead, which does not block writes;
// on SQLite, which has one writer anyway, a plain build is the same thing.
//
// A concurrent build that failed leaves an invalid index behind under the name,
// which IF NOT EXISTS would then skip forever, so an invalid one is dropped and
// built again — as is a valid one on other columns, which a name check alone
// would accept. An in-progress build also reads as invalid, which is why the whole
// pass runs under an advisory lock on one reserved connection: a server that
// finds another one building waits for it and then checks the result itself,
// rather than skipping and trusting a build that may yet fail. On PostgreSQL the
// server runs this off the startup path, on a connection of its own
// (EnsureJobFilterIndexesOnOwnConnection, from main's migrateJobCore); the
// filters are correct, only slower, until it finishes.
func EnsureJobFilterIndexes(db *gorm.DB) error {
	return ensurePlannedIndexes(db, "job filter indexes", jobFilterIndexLockKey, jobFilterIndexes)
}

func ensurePostgresPlannedIndexSpecs(db *gorm.DB, what string, lockKey int64, resolve func(conn *gorm.DB) []plannedIndexSpec) error {
	return db.Connection(func(conn *gorm.DB) error {
		conn = conn.Session(&gorm.Session{})
		if err := pollAdvisoryLock(conn, lockKey); err != nil {
			return fmt.Errorf("lock %s: %w", what, err)
		}
		defer conn.Exec("SELECT pg_advisory_unlock(?)", lockKey)
		specs := resolve(conn)
		plannedNames := make(map[string]bool, len(specs))
		for _, spec := range specs {
			plannedNames[spec.name] = true
		}
		verified := make(map[string]bool, len(specs))
		for _, spec := range specs {
			if err := ensurePostgresPlannedIndex(conn, spec, plannedNames, verified); err != nil {
				return err
			}
			verified[spec.name] = true
		}
		return nil
	})
}

// ensurePlannedIndexSpecs is ensurePlannedIndexes with explicit per-index policies.
func ensurePlannedIndexSpecs(db *gorm.DB, what string, lockKey int64, specs []plannedIndexSpec) error {
	switch db.Dialector.Name() {
	case "postgres":
		return ensurePostgresPlannedIndexSpecs(db, what, lockKey, func(*gorm.DB) []plannedIndexSpec {
			return specs
		})
	default:
		for _, spec := range specs {
			if err := ensureSQLitePlannedIndex(db, spec); err != nil {
				return err
			}
		}
		return nil
	}
}

// ensurePlannedIndexes is EnsureJobFilterIndexes for any set of planned
// indexes; each set takes its own advisory lock.
func ensurePlannedIndexes(db *gorm.DB, what string, lockKey int64, indexes []plannedIndex) error {
	specs := make([]plannedIndexSpec, len(indexes))
	for i, index := range indexes {
		specs[i] = plannedIndexSpec{plannedIndex: index}
	}
	return ensurePlannedIndexSpecs(db, what, lockKey, specs)
}

type sqliteIndexKeyInfo struct {
	Name string
	Desc int
	Coll string
}

// asciiEqualFold reports whether a and b are equal under SQLite's ASCII-only
// case folding ('A'..'Z' <-> 'a'..'z'). Unlike strings.EqualFold, it does not
// fold non-ASCII Unicode characters such as U+017F ('ſ') to 's', which SQLite
// treats as distinct identifiers.
func asciiEqualFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

func sqliteIndexKeysMatch(index plannedIndex, actual []sqliteIndexKeyInfo) bool {
	planned, ok := index.parsedKeys()
	if !ok || len(actual) != len(planned) {
		return false
	}
	for i, want := range planned {
		got := actual[i]
		if !asciiEqualFold(got.Name, want.column) {
			return false
		}
		if got.Desc != 0 {
			return false
		}
		if want.collation != "" && !asciiEqualFold(got.Coll, want.collation) {
			return false
		}
	}
	return true
}

type sqliteIndexStatus int

const (
	sqliteIndexHealthy sqliteIndexStatus = iota
	sqliteIndexMissing
	sqliteIndexNeedsRepair
)

var (
	sqliteIndexRepairMaxWait    = 30 * time.Second
	sqliteIndexRepairMinBackoff = 50 * time.Millisecond
	sqliteIndexRepairMaxBackoff = 500 * time.Millisecond
)

func isSQLiteBusyError(err error) bool {
	if err == nil {
		return false
	}
	var sqliteErr sqlite3.Error
	if errors.As(err, &sqliteErr) {
		if sqliteErr.Code == sqlite3.ErrBusy || sqliteErr.Code == sqlite3.ErrLocked {
			return true
		}
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "database is locked") ||
		strings.Contains(msg, "database table is locked") ||
		strings.Contains(msg, "database schema is locked") ||
		strings.Contains(msg, "sqlite_busy") ||
		strings.Contains(msg, "sqlite_locked")
}

func clampSQLiteBusyTimeout(conn *gorm.DB, origBusyTimeout int, canClamp bool, remaining time.Duration) {
	if !canClamp {
		return
	}
	targetMs := int(remaining / time.Millisecond)
	if targetMs < 1 {
		targetMs = 1
	}
	if targetMs > origBusyTimeout {
		targetMs = origBusyTimeout
	}
	_ = conn.WithContext(context.Background()).Exec(fmt.Sprintf("PRAGMA busy_timeout = %d", targetMs)).Error
}

func retrySQLiteOnBusy(baseCtx context.Context, deadline time.Time, fn func(remaining time.Duration) error) error {
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	if ctxDeadline, ok := baseCtx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	backoff := sqliteIndexRepairMinBackoff
	var lastErr error
	for {
		if err := baseCtx.Err(); err != nil {
			return err
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			if lastErr != nil {
				return lastErr
			}
			return fmt.Errorf("database is locked (wait deadline exceeded): %w", context.DeadlineExceeded)
		}
		err := fn(remaining)
		if err == nil {
			return nil
		}
		if !isSQLiteBusyError(err) {
			return err
		}
		lastErr = err
		remaining = time.Until(deadline)
		if remaining <= 0 {
			return lastErr
		}
		sleep := backoff
		if jitterRange := backoff / 4; jitterRange > 0 {
			sleep += time.Duration(rand.Int64N(int64(jitterRange)))
		}
		if sleep >= remaining {
			// Sleeping until the deadline would leave no budget for another
			// attempt; return the busy error immediately instead of waiting
			// only to expire.
			return lastErr
		}
		timer := time.NewTimer(sleep)
		select {
		case <-baseCtx.Done():
			timer.Stop()
			return baseCtx.Err()
		case <-timer.C:
		}
		if !time.Now().Before(deadline) {
			return lastErr
		}
		backoff *= 2
		if backoff > sqliteIndexRepairMaxBackoff {
			backoff = sqliteIndexRepairMaxBackoff
		}
	}
}

// inspectSQLitePlannedIndex checks whether spec already exists with the
// planned shape on spec.table. It returns a conflict error if an index with
// the same name enforces uniqueness (UNIQUE / PK), or belongs to another table
// when spec.refuseOtherTable is set.
func inspectSQLitePlannedIndex(tx *gorm.DB, spec plannedIndexSpec) (sqliteIndexStatus, error) {
	var table []string
	if err := tx.Raw("SELECT tbl_name FROM sqlite_master WHERE type = 'index' AND name = ? COLLATE NOCASE", spec.name).Scan(&table).Error; err != nil {
		return sqliteIndexMissing, fmt.Errorf("inspect %s: %w", spec.name, err)
	}
	if len(table) == 0 {
		return sqliteIndexMissing, nil
	}
	onExpectedTable := asciiEqualFold(table[0], spec.table)
	if !onExpectedTable && spec.refuseOtherTable {
		return sqliteIndexNeedsRepair, fmt.Errorf("index %s already exists on table %s (expected %s); refusing to drop", spec.name, table[0], spec.table)
	}
	var listInfo []struct {
		Unique  int    `gorm:"column:unique"`
		Partial int    `gorm:"column:partial"`
		Origin  string `gorm:"column:origin"`
	}
	if err := tx.Raw(`SELECT "unique" AS "unique", partial, origin FROM pragma_index_list(?) WHERE name = ? COLLATE NOCASE`, table[0], spec.name).Scan(&listInfo).Error; err != nil {
		return sqliteIndexNeedsRepair, fmt.Errorf("inspect %s: %w", spec.name, err)
	}
	if len(listInfo) != 1 {
		return sqliteIndexNeedsRepair, fmt.Errorf("inspect %s: expected 1 pragma_index_list row on %s, got %d", spec.name, table[0], len(listInfo))
	}
	if listInfo[0].Unique != 0 || listInfo[0].Origin == "u" || listInfo[0].Origin == "pk" {
		return sqliteIndexNeedsRepair, fmt.Errorf("index %s on %s is unique; refusing to replace with non-unique index", spec.name, table[0])
	}
	if !onExpectedTable {
		return sqliteIndexNeedsRepair, nil
	}
	isPlain := listInfo[0].Partial == 0
	if spec.isExpression() {
		var sqls []string
		if err := tx.Raw("SELECT sql FROM sqlite_master WHERE type = 'index' AND name = ? COLLATE NOCASE", spec.name).Scan(&sqls).Error; err != nil {
			return sqliteIndexNeedsRepair, fmt.Errorf("inspect %s: %w", spec.name, err)
		}
		if isPlain && len(sqls) == 1 && spec.definitionMatches(sqls[0]) {
			return sqliteIndexHealthy, nil
		}
	} else {
		// Inspect key columns, sort direction, and collations via
		// pragma_index_xinfo (key = 1 excludes the implicit rowid column).
		var xinfo []sqliteIndexKeyInfo
		if err := tx.Raw(`SELECT COALESCE(name, '') AS name, "desc" AS "desc", coll FROM pragma_index_xinfo(?) WHERE key = 1 ORDER BY seqno`, spec.name).Scan(&xinfo).Error; err != nil {
			return sqliteIndexNeedsRepair, fmt.Errorf("inspect %s: %w", spec.name, err)
		}
		if isPlain && sqliteIndexKeysMatch(spec.plannedIndex, xinfo) {
			return sqliteIndexHealthy, nil
		}
	}
	return sqliteIndexNeedsRepair, nil
}

// ensureSQLitePlannedIndex inspects and, if needed, rebuilds one SQLite index.
//
// It first inspects inside a read-only transaction (with bounded retry/backoff
// on transient SQLite busy/schema-lock contention) so healthy indexes (and
// permanent conflicts) never acquire the writer lock at startup. Only when
// creation or repair is needed does it open a writer transaction (sharing the
// same bounded retry deadline) and re-inspect before dropping/creating so a
// failed CREATE rolls back the DROP and concurrent connections serialize
// cleanly.
func withSQLitePinnedConn(db *gorm.DB, baseCtx context.Context, deadline time.Time, fn func(conn *gorm.DB, origBusyTimeout int, canClamp bool) error) error {
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	if db.Statement != nil {
		if _, inTx := db.Statement.ConnPool.(gorm.TxCommitter); inTx {
			return fn(db, 0, false)
		}
	}
	acqCtx, acqCancel := context.WithDeadline(baseCtx, deadline)
	defer acqCancel()
	return db.WithContext(acqCtx).Connection(func(conn *gorm.DB) error {
		// Connection acquisition succeeded. Cancel acqCtx immediately to release
		// its timer and switch the pinned handle back to baseCtx so a legitimate
		// long-running CREATE INDEX is never cancelled by the acquisition/busy
		// deadline once the connection and writer lock are acquired.
		acqCancel()
		conn = conn.Session(&gorm.Session{Context: baseCtx})
		var origBusyTimeout int
		canClamp := false
		readCtx, readCancel := context.WithDeadline(baseCtx, deadline)
		err := conn.WithContext(readCtx).Raw("PRAGMA busy_timeout").Scan(&origBusyTimeout).Error
		readCancel()
		if err == nil && origBusyTimeout > 0 {
			canClamp = true
			defer func() {
				_ = conn.WithContext(context.Background()).Exec(fmt.Sprintf("PRAGMA busy_timeout = %d", origBusyTimeout)).Error
			}()
		}
		return fn(conn, origBusyTimeout, canClamp)
	})
}

func ensureSQLitePlannedIndex(db *gorm.DB, spec plannedIndexSpec) error {
	baseCtx := context.Background()
	if db.Statement != nil && db.Statement.Context != nil {
		baseCtx = db.Statement.Context
	}
	deadline := time.Now().Add(sqliteIndexRepairMaxWait)

	return withSQLitePinnedConn(db, baseCtx, deadline, func(conn *gorm.DB, origBusyTimeout int, canClamp bool) error {
		var status sqliteIndexStatus
		if err := retrySQLiteOnBusy(baseCtx, deadline, func(remaining time.Duration) error {
			clampSQLiteBusyTimeout(conn, origBusyTimeout, canClamp, remaining)
			attemptCtx, cancel := context.WithDeadline(baseCtx, deadline)
			defer cancel()
			return conn.WithContext(attemptCtx).Transaction(func(tx *gorm.DB) error {
				var err error
				status, err = inspectSQLitePlannedIndex(tx, spec)
				return err
			}, ReadOnlyTxOptions(conn)...)
		}); err != nil {
			return err
		}
		if status == sqliteIndexHealthy {
			return nil
		}

		return retrySQLiteOnBusy(baseCtx, deadline, func(remaining time.Duration) error {
			// Cap SQLite's busy_timeout to the remaining retry budget so
			// BEGIN IMMEDIATE never waits a full 10s busy_timeout past deadline
			// (SQLite's default busy handler ignores sqlite3_interrupt), while
			// keeping the transaction itself on baseCtx so a large CREATE INDEX
			// is never rolled back mid-build after acquiring the writer lock.
			clampSQLiteBusyTimeout(conn, origBusyTimeout, canClamp, remaining)
			return conn.WithContext(baseCtx).Transaction(func(tx *gorm.DB) error {
				// Re-inspect inside the writer transaction: a concurrent startup
				// may have already created or repaired the index while we waited.
				curStatus, err := inspectSQLitePlannedIndex(tx, spec)
				if err != nil {
					return err
				}
				if curStatus == sqliteIndexHealthy {
					return nil
				}
				if curStatus == sqliteIndexNeedsRepair {
					if err := tx.Exec("DROP INDEX IF EXISTS " + spec.name).Error; err != nil {
						return fmt.Errorf("drop %s: %w", spec.name, err)
					}
				}
				statement := fmt.Sprintf("CREATE INDEX %s ON %s (%s)", spec.name, spec.table, spec.columns)
				if err := tx.Exec(statement).Error; err != nil {
					return fmt.Errorf("create %s: %w", spec.name, err)
				}
				return nil
			})
		})
	})
}

// pollAdvisoryLock takes a session advisory lock by polling pg_try_advisory_lock
// rather than blocking in pg_advisory_lock. CREATE INDEX CONCURRENTLY waits for
// every transaction older than its own, and a session blocked in
// pg_advisory_lock is one: a second server waiting for the lock and the first
// server's build then wait on each other until Postgres aborts one as a
// deadlock. Between polls the waiter has no statement running.
func pollAdvisoryLock(conn *gorm.DB, key int64) error {
	return pollLockFor(func() (bool, error) {
		var locked bool
		err := conn.Raw("SELECT pg_try_advisory_lock(?)", key).Scan(&locked).Error
		return locked, err
	}, advisoryLockPoll, advisoryLockMaxWait)
}

// errAdvisoryLockTimeout says another server held the lock for the whole bounded
// wait. The caller logs it, releases its connection and tries again later, so a
// build that takes hours cannot pin a connection of this server's for as long.
var errAdvisoryLockTimeout = errors.New("another instance is still building these indexes; giving up this wait")

// advisoryLockMaxWait bounds one wait for the lock.
const advisoryLockMaxWait = 2 * time.Minute

func pollLockFor(try func() (bool, error), poll, max time.Duration) error {
	deadline := time.Now().Add(max)
	for {
		locked, err := try()
		if err != nil {
			return err
		}
		if locked {
			return nil
		}
		if time.Now().After(deadline) {
			return errAdvisoryLockTimeout
		}
		time.Sleep(poll)
	}
}

// advisoryLockPoll is how often a server waiting for another one's index
// build tries the lock again.
const advisoryLockPoll = 250 * time.Millisecond

// EnsureJobFilterIndexesOnOwnConnection is EnsureJobFilterIndexes on PostgreSQL
// through a one-connection handle of its own, opened from dsn and closed when the
// pass ends. The pass holds its connection for as long as it waits on another
// server's build and then builds three indexes; borrowed from the application's
// pool, that is a connection requests cannot have for minutes, and with a pool
// of one (-max-db-connections=1) it is all of them.
func EnsureJobFilterIndexesOnOwnConnection(dsn string) error {
	return onOwnConnection(dsn, "job filter index", EnsureJobFilterIndexes)
}

func onOwnConnection(dsn, what string, ensure func(*gorm.DB) error) error {
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		return fmt.Errorf("open the %s connection: %w", what, err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		return fmt.Errorf("open the %s connection: %w", what, err)
	}
	defer sqlDB.Close()
	sqlDB.SetMaxOpenConns(1)
	return ensure(db)
}

// PostgresOwnerNamePrefixKeyRunes bounds the prefix key length of PostgreSQL's
// composite (owner_id, left(name, N) COLLATE pg_catalog."C") index.
// 256 UTF-8 runes are at most 1,024 bytes (plus 8-byte owner_id and B-tree
// tuple overhead = ~1,056 bytes), far below PostgreSQL's 2,704-byte B-tree v4
// tuple limit, so inserting any name accepted by existing (name) indexes never
// fails on the composite owner+name index.
const PostgresOwnerNamePrefixKeyRunes = 256

// resourceListIndexes serve the resource list:
//
//   - idx_resources_owner_created reads one owner's resources newest first,
//     which is the default list order filtered by owner and the order of a
//     group's own resources. With only owner_id and created_at indexed, the
//     planner walks created_at and discards every other owner's rows; on a
//     library of 2.2M resources that was 639k rows, 401 ms, before the first
//     page of its largest owner.
//   - idx_resources_adjacent_created serves [adjacent]: one seek for the
//     previous or next resource with the same owner (or none) and the same
//     resource category, in created_at, id order. It sits in this set because a
//     concurrent build on resources must take the resources table lock.
//   - idx_resources_name_prefix and idx_resources_owner_name_prefix cover
//     prefix searches (?NamePrefix=/foo/bar/) on UTF-8 SQLite and UTF-8
//     PostgreSQL databases (databases with non-UTF-8 encodings such as UTF-16
//     SQLite or LATIN1/WIN1252 PostgreSQL use substring fallbacks and skip
//     these unused dedicated prefix indexes).
//     SQLite keeps any existing idx_resources_name untouched (so deployments
//     with a COLLATE NOCASE name column keep their ORDER BY name index) and
//     adds two dedicated covering BINARY prefix indexes:
//     (name COLLATE BINARY, created_at, id) for unscoped queries/counts and
//     (owner_id COLLATE BINARY, name COLLATE BINARY, created_at, id) for
//     owner-filtered and subtree-scoped queries/counts. PostgreSQL specifies
//     `name COLLATE pg_catalog."C"` on idx_resources_name_prefix and
//     `owner_id, left(name, 256) COLLATE pg_catalog."C"` on
//     idx_resources_owner_name_prefix so bytewise prefix ranges
//     (`COLLATE pg_catalog."C" >= ? AND < ?`) work across every locale —
//     including nondeterministic ICU collations where text_pattern_ops is
//     unsupported — owner+prefix intersections seek one composite B-tree
//     instead of intersecting two large bitmaps, and long names near the
//     single-column B-tree limit (~2,692 bytes) never trip the 2,704-byte
//     B-tree v4 tuple ceiling. PostgreSQL skips creating
//     idx_resources_name_prefix when an equivalent valid non-partial B-tree
//     index (such as idx_resources_name on a COLLATE "C" column) already
//     exists.
//   - idx_resources_owner_created_id (PostgreSQL) extends (owner_id, created_at)
//     with id so ORDER BY created_at DESC, id DESC LIMIT N on an owner with
//     thousands of tied created_at timestamps reads backward in index order with
//     no sort (SQLite's idx_resources_owner_created already carries id as the
//     implicit rowid). On PostgreSQL it is ordered ahead of
//     idx_resources_owner_created so fresh databases skip building a redundant
//     idx_resources_owner_created, while existing databases that already have a
//     healthy idx_resources_owner_created preserve it untouched.
var resourceListIndexes = []plannedIndex{
	{"idx_resources_owner_created", "resources", "owner_id, created_at"},
	{"idx_resources_adjacent_created", "resources", "owner_id, resource_category_id, created_at, id"},
	// The arrivals walk of the Reduction drift count seeks a (created_at, id) cursor.
	{"idx_resources_created_at_id", "resources", "created_at, id"},
}

var (
	resourceNamePrefixIndexesSQLite = []plannedIndexSpec{
		{
			plannedIndex:     plannedIndex{"idx_resources_name_prefix", "resources", "name COLLATE BINARY, created_at, id"},
			refuseOtherTable: true,
		},
		{
			plannedIndex:     plannedIndex{"idx_resources_owner_name_prefix", "resources", "owner_id COLLATE BINARY, name COLLATE BINARY, created_at, id"},
			refuseOtherTable: true,
		},
	}
	resourceOwnerCreatedIDPostgres = plannedIndexSpec{
		plannedIndex: plannedIndex{"idx_resources_owner_created_id", "resources", "owner_id, created_at, id"},
	}
	resourceNamePrefixIndexPostgres = plannedIndexSpec{
		plannedIndex:     plannedIndex{"idx_resources_name_prefix", "resources", `name COLLATE pg_catalog."C"`},
		refuseOtherTable: true,
		allowEquivalent:  true,
	}
	resourceOwnerNamePrefixIndexPostgres = plannedIndexSpec{
		plannedIndex: plannedIndex{
			"idx_resources_owner_name_prefix",
			"resources",
			fmt.Sprintf(`owner_id, left(name, %d) COLLATE pg_catalog."C"`, PostgresOwnerNamePrefixKeyRunes),
		},
		refuseOtherTable: true,
	}
)

func resourceListIndexesFor(dialect string, includePrefix bool) []plannedIndexSpec {
	if dialect == "postgres" {
		out := make([]plannedIndexSpec, 0, len(resourceListIndexes)+3)
		out = append(out, resourceOwnerCreatedIDPostgres)
		for _, idx := range resourceListIndexes {
			out = append(out, plannedIndexSpec{
				plannedIndex:    idx,
				allowEquivalent: idx.name == "idx_resources_owner_created",
			})
		}
		if includePrefix {
			out = append(out, resourceNamePrefixIndexPostgres, resourceOwnerNamePrefixIndexPostgres)
		}
		return out
	}
	out := make([]plannedIndexSpec, 0, len(resourceListIndexes)+len(resourceNamePrefixIndexesSQLite))
	for _, idx := range resourceListIndexes {
		out = append(out, plannedIndexSpec{plannedIndex: idx})
	}
	if includePrefix {
		out = append(out, resourceNamePrefixIndexesSQLite...)
	}
	return out
}

// sqliteShouldSkipPrefixIndexes probes PRAGMA encoding and returns true ONLY
// when the probe succeeds and reports a known non-UTF-8 SQLite encoding (such
// as UTF-16le or UTF-16be). Transient probe failures return false so dedicated
// prefix indexes are never erroneously skipped on UTF-8 databases.
func sqliteShouldSkipPrefixIndexes(db *gorm.DB) bool {
	baseCtx := context.Background()
	if db.Statement != nil && db.Statement.Context != nil {
		baseCtx = db.Statement.Context
	}
	probeCtx, cancel := context.WithTimeout(baseCtx, sqliteIndexRepairMaxWait)
	defer cancel()
	var enc string
	if err := db.WithContext(probeCtx).Raw("PRAGMA encoding").Scan(&enc).Error; err != nil {
		return false
	}
	enc = strings.TrimSpace(enc)
	if enc == "" {
		return false
	}
	return !asciiEqualFold(enc, "UTF-8")
}

// postgresShouldSkipPrefixIndexes probes SHOW server_encoding on conn and
// returns true ONLY when the probe succeeds and reports a known non-UTF-8
// PostgreSQL server_encoding (such as LATIN1, WIN1252, or SQL_ASCII). Transient
// probe failures return false so dedicated prefix indexes are never erroneously
// skipped on UTF-8 databases.
func postgresShouldSkipPrefixIndexes(conn *gorm.DB) bool {
	var enc string
	if err := conn.Raw("SHOW server_encoding").Scan(&enc).Error; err != nil {
		return false
	}
	enc = strings.TrimSpace(enc)
	if enc == "" {
		return false
	}
	return !asciiEqualFold(enc, "UTF8") && !asciiEqualFold(enc, "UTF-8")
}

// resourceListIndexLockKey is the PostgreSQL advisory lock one server holds
// while it builds resourceListIndexes. It is the FTS prefix indexes' lock, so a
// server building one set waits for another server building the other: both
// build CONCURRENTLY on the resources table, and two such builds deadlock, which
// aborts one of them until its retry minutes later.
const resourceListIndexLockKey = constants.ResourceTableIndexBuildLockKey

// EnsureResourceListIndexes creates the resource list indexes that are missing,
// the way EnsureJobFilterIndexes does: CONCURRENTLY on PostgreSQL, so a build on
// a large resources table does not block uploads, and before serving on SQLite.
func EnsureResourceListIndexes(db *gorm.DB) error {
	if db.Dialector.Name() == "postgres" {
		return ensurePostgresPlannedIndexSpecs(db, "resource list indexes", resourceListIndexLockKey, func(conn *gorm.DB) []plannedIndexSpec {
			return resourceListIndexesFor("postgres", !postgresShouldSkipPrefixIndexes(conn))
		})
	}
	if err := ensurePlannedIndexSpecs(db, "resource list indexes", resourceListIndexLockKey, resourceListIndexesFor("sqlite", false)); err != nil {
		return err
	}
	if sqliteShouldSkipPrefixIndexes(db) {
		return nil
	}
	return ensurePlannedIndexSpecs(db, "resource list prefix indexes", resourceListIndexLockKey, resourceNamePrefixIndexesSQLite)
}

// EnsureResourceListIndexesOnOwnConnection is EnsureResourceListIndexes on
// PostgreSQL through a one-connection handle of its own, for the reason
// EnsureJobFilterIndexesOnOwnConnection gives.
func EnsureResourceListIndexesOnOwnConnection(dsn string) error {
	return onOwnConnection(dsn, "resource list index", EnsureResourceListIndexes)
}

// siblingNavIndexes serve [adjacent] on notes and groups, as
// idx_resources_adjacent_created does on resources: the previous or next row
// with the same owner (or none) and the same note type or category, read as
// one seek in created_at, id order whatever the owner's child count.
var siblingNavIndexes = []plannedIndex{
	{"idx_notes_adjacent_created", "notes", "owner_id, note_type_id, created_at, id"},
	{"idx_groups_adjacent_created", "groups", "owner_id, category_id, created_at, id"},
}

// siblingNavIndexLockKey is the PostgreSQL advisory lock one server holds while
// it builds siblingNavIndexes. It is the resources table lock because the FTS
// prefix build also builds CONCURRENTLY on notes and groups, and two such builds
// on one table deadlock.
const siblingNavIndexLockKey = constants.ResourceTableIndexBuildLockKey

// EnsureSiblingNavIndexes creates the notes and groups sibling navigation
// indexes that are missing, the way EnsureJobFilterIndexes does: CONCURRENTLY
// on PostgreSQL, and before serving on SQLite.
func EnsureSiblingNavIndexes(db *gorm.DB) error {
	return ensurePlannedIndexes(db, "sibling navigation indexes", siblingNavIndexLockKey, siblingNavIndexes)
}

// EnsureSiblingNavIndexesOnOwnConnection is EnsureSiblingNavIndexes on
// PostgreSQL through a one-connection handle of its own, for the reason
// EnsureJobFilterIndexesOnOwnConnection gives.
func EnsureSiblingNavIndexesOnOwnConnection(dsn string) error {
	return onOwnConnection(dsn, "sibling navigation index", EnsureSiblingNavIndexes)
}

// resourceTagIndexes give resource_tags a resource_id-leading index. Its primary
// key is (tag_id, resource_id), so reading one resource's tags, or joining from a
// resource to its tags, otherwise scans the whole join table: the tag preload on
// every resource read, and the suggested-tag co-occurrence and group counts.
var resourceTagIndexes = []plannedIndex{
	{"idx_resource_tags_resource_tag", "resource_tags", "resource_id, tag_id"},
}

// resourceTagIndexLockKey is the PostgreSQL advisory lock one server holds while
// it builds resourceTagIndexes. A build on resource_tags conflicts with none on
// the resources table, but taking that lock keeps two servers from building the
// same index at once and needs no lock of its own.
const resourceTagIndexLockKey = constants.ResourceTableIndexBuildLockKey

// EnsureResourceTagIndexes creates the resource_tags indexes that are missing,
// the way EnsureJobFilterIndexes does: CONCURRENTLY on PostgreSQL, so a build on
// a large join table does not block tagging, and before serving on SQLite.
func EnsureResourceTagIndexes(db *gorm.DB) error {
	return ensurePlannedIndexes(db, "resource tag indexes", resourceTagIndexLockKey, resourceTagIndexes)
}

// EnsureResourceTagIndexesOnOwnConnection is EnsureResourceTagIndexes on
// PostgreSQL through a one-connection handle of its own, for the reason
// EnsureJobFilterIndexesOnOwnConnection gives.
func EnsureResourceTagIndexesOnOwnConnection(dsn string) error {
	return onOwnConnection(dsn, "resource tag index", EnsureResourceTagIndexes)
}

func postgresPlannedIndexMatches(index plannedIndex, def string, actualCollations, keyColumns []string) bool {
	if strings.HasPrefix(def, "CREATE UNIQUE") {
		return false
	}
	planned, ok := index.parsedPostgresKeys()
	if !ok {
		if index.isExpression() {
			return index.definitionMatches(def)
		}
		shape := fmt.Sprintf(" USING btree (%s)", index.columns)
		return strings.HasSuffix(def, shape)
	}
	m := indexKeyList.FindStringSubmatch(def)
	if m == nil || !strings.EqualFold(m[1], "btree") {
		return false
	}
	actualKeys := splitTopLevel(m[2])
	if len(actualKeys) != len(planned) || len(keyColumns) != len(planned) {
		return false
	}
	for i, want := range planned {
		gotKey := strings.TrimSpace(actualKeys[i])
		if want.expr != "" {
			// Expression key: pg_index.indkey[i] is 0 so keyColumns[i] MUST be "".
			// This also rejects an older plain-column index such as
			// (owner_id, name COLLATE "C") where keyColumns[1] == "name".
			if keyColumns[i] != "" {
				return false
			}
			var gotSchema, gotColl string
			exprPart := gotKey
			if cm := trailingCollateSpec.FindStringSubmatchIndex(gotKey); cm != nil {
				exprPart = strings.TrimSpace(gotKey[:cm[0]])
				sub := trailingCollateSpec.FindStringSubmatch(gotKey)
				gotSchema = sub[1]
				if gotSchema == "" && sub[2] != "" {
					gotSchema = strings.ToLower(sub[2])
				}
				gotColl = sub[3]
				if gotColl == "" {
					gotColl = sub[4]
				}
			}
			if normalizePostgresKeyExpr(exprPart) != normalizePostgresKeyExpr(want.expr) {
				return false
			}
			if want.collation != "" {
				wantPGColl := want.postgresCollation()
				if i >= len(actualCollations) || actualCollations[i] != wantPGColl {
					return false
				}
				wantSchema := want.collationSchema
				if wantSchema == "" {
					wantSchema = "pg_catalog"
				}
				if gotSchema != "" && gotSchema != wantSchema {
					return false
				}
				if gotColl != "" && gotColl != want.collation {
					return false
				}
			} else if gotColl != "" {
				return false
			}
			continue
		}
		// Exact case-sensitive comparison against pg_attribute.attname from
		// pg_index.indkey, so a quoted mixed-case column like "Name" never
		// matches lowercase column name (and expression keys with empty
		// attname are rejected).
		if keyColumns[i] != want.column {
			return false
		}
		if want.collation == "" {
			if strings.HasPrefix(gotKey, `"`) && strings.HasSuffix(gotKey, `"`) {
				if strings.Trim(gotKey, `"`) != want.column {
					return false
				}
			} else if !strings.EqualFold(gotKey, want.column) {
				return false
			}
			continue
		}
		// Require the schema-qualified collation identity from
		// pg_index.indcollation -> pg_collation + pg_namespace (e.g.
		// "pg_catalog.C"), rejecting any custom collation named "C" in another
		// schema regardless of search_path. When the column's own collation
		// already matches, pg_get_indexdef omits COLLATE and prints bare (name);
		// when pg_catalog."C" is shadowed on search_path, pg_get_indexdef prints
		// COLLATE pg_catalog."C".
		wantPGColl := want.postgresCollation()
		if i >= len(actualCollations) || actualCollations[i] != wantPGColl {
			return false
		}
		gm := plannedKeySpec.FindStringSubmatch(gotKey)
		if gm == nil {
			return false
		}
		if gm[1] != "" {
			if gm[1] != want.column {
				return false
			}
		} else if !strings.EqualFold(gm[2], want.column) {
			return false
		}
		gotSchema := gm[3]
		if gotSchema == "" && gm[4] != "" {
			gotSchema = strings.ToLower(gm[4])
		}
		gotColl := gm[5]
		if gotColl == "" {
			gotColl = gm[6]
		}
		wantSchema := want.collationSchema
		if wantSchema == "" {
			wantSchema = "pg_catalog"
		}
		if gotSchema != "" && gotSchema != wantSchema {
			return false
		}
		if gotColl != "" && gotColl != want.collation {
			return false
		}
	}
	return true
}

type postgresIndexCandidate struct {
	KeyColumns     []string
	KeyExprs       []string
	Collations     []string
	Options        []int
	DefaultOpclass []bool
	MatchesAttColl []bool
}

// postgresEquivalentIndexMatches reports whether an existing valid, ready,
// non-partial PostgreSQL B-tree index on the target table already covers
// index's leading key columns/expressions with matching schema-qualified
// collations, default ASC/NULLS LAST ordering, and default B-tree operator
// classes.
func postgresEquivalentIndexMatches(index plannedIndex, cand postgresIndexCandidate) bool {
	planned, ok := index.parsedPostgresKeys()
	if !ok || len(planned) == 0 {
		return false
	}
	if len(cand.KeyColumns) < len(planned) ||
		len(cand.Collations) < len(planned) ||
		len(cand.Options) < len(planned) ||
		len(cand.DefaultOpclass) < len(planned) ||
		len(cand.MatchesAttColl) < len(planned) {
		return false
	}
	for i, want := range planned {
		// indoption == 0 requires standard ASC NULLS LAST (no DESC, no NULLS FIRST).
		if cand.Options[i] != 0 {
			return false
		}
		// Require the default B-tree opclass (rejects text_pattern_ops, etc.).
		if !cand.DefaultOpclass[i] {
			return false
		}
		if want.expr != "" {
			// Expression key: must have empty attname and matching expression.
			if cand.KeyColumns[i] != "" || i >= len(cand.KeyExprs) {
				return false
			}
			if normalizePostgresKeyExpr(cand.KeyExprs[i]) != normalizePostgresKeyExpr(want.expr) {
				return false
			}
			if want.collation != "" && cand.Collations[i] != want.postgresCollation() {
				return false
			}
			continue
		}
		// Reject expression keys (empty attname) and mismatched column names.
		if cand.KeyColumns[i] == "" || cand.KeyColumns[i] != want.column {
			return false
		}
		if want.collation != "" {
			if cand.Collations[i] != want.postgresCollation() {
				return false
			}
		} else if !cand.MatchesAttColl[i] {
			return false
		}
	}
	return true
}

func postgresEquivalentIndexExists(conn *gorm.DB, index plannedIndex, plannedNames, verified map[string]bool) (bool, error) {
	planned, ok := index.parsedPostgresKeys()
	if !ok || len(planned) == 0 {
		return false, nil
	}
	var rows []struct {
		IndexName      string
		KeyColumns     string
		KeyExprs       string
		Collations     string
		KeyOptions     string
		DefaultOpclass string
		MatchesAttColl string
	}
	if err := conn.Raw(`SELECT
		c.relname AS index_name,
		COALESCE((
			SELECT json_agg(COALESCE(a.attname, '') ORDER BY k.ord)::text
			FROM unnest(i.indkey) WITH ORDINALITY AS k(attnum, ord)
			LEFT JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = k.attnum
			WHERE k.ord <= i.indnkeyatts
		), '[]') AS key_columns,
		COALESCE((
			SELECT json_agg(COALESCE(pg_get_indexdef(i.indexrelid, k.ord::int, true), '') ORDER BY k.ord)::text
			FROM generate_series(1, i.indnkeyatts) AS k(ord)
		), '[]') AS key_exprs,
		COALESCE((
			SELECT json_agg(CASE WHEN col.oid IS NULL THEN '' ELSE cn.nspname || '.' || col.collname END ORDER BY k.ord)::text
			FROM unnest(i.indcollation) WITH ORDINALITY AS k(colloid, ord)
			LEFT JOIN pg_collation col ON col.oid = k.colloid
			LEFT JOIN pg_namespace cn ON cn.oid = col.collnamespace
			WHERE k.ord <= i.indnkeyatts
		), '[]') AS collations,
		COALESCE((
			SELECT json_agg(k.opt ORDER BY k.ord)::text
			FROM unnest(i.indoption) WITH ORDINALITY AS k(opt, ord)
			WHERE k.ord <= i.indnkeyatts
		), '[]') AS key_options,
		COALESCE((
			SELECT json_agg(COALESCE(opc.opcdefault, false) ORDER BY k.ord)::text
			FROM unnest(i.indclass) WITH ORDINALITY AS k(opclass, ord)
			LEFT JOIN pg_opclass opc ON opc.oid = k.opclass
			WHERE k.ord <= i.indnkeyatts
		), '[]') AS default_opclass,
		COALESCE((
			SELECT json_agg(COALESCE(k.colloid = a.attcollation, false) ORDER BY k.ord)::text
			FROM unnest(i.indcollation) WITH ORDINALITY AS k(colloid, ord)
			JOIN unnest(i.indkey) WITH ORDINALITY AS akey(attnum, ord) ON akey.ord = k.ord
			LEFT JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = akey.attnum
			WHERE k.ord <= i.indnkeyatts
		), '[]') AS matches_att_coll
		FROM pg_index i
		JOIN pg_class c ON c.oid = i.indexrelid
		JOIN pg_am am ON am.oid = c.relam
		JOIN pg_class t ON t.oid = ?::regclass
		WHERE i.indrelid = t.oid
		  AND am.amname = 'btree'
		  AND i.indisvalid
		  AND i.indisready
		  AND i.indpred IS NULL
		  AND i.indnkeyatts >= ?`, index.table, len(planned)).Scan(&rows).Error; err != nil {
		return false, fmt.Errorf("inspect equivalent indexes for %s: %w", index.name, err)
	}
	for _, r := range rows {
		// Never treat another planned index in the current batch as equivalent
		// until it has already been verified/built in this pass: a malformed
		// sibling (e.g. idx_resources_name_prefix mistakenly indexing
		// (created_at, id)) will be dropped and rebuilt later in the same pass,
		// which would leave this planned index missing.
		if plannedNames[r.IndexName] && !verified[r.IndexName] {
			continue
		}
		var cand postgresIndexCandidate
		if err := json.Unmarshal([]byte(r.KeyColumns), &cand.KeyColumns); err != nil {
			continue
		}
		if err := json.Unmarshal([]byte(r.KeyExprs), &cand.KeyExprs); err != nil {
			continue
		}
		if err := json.Unmarshal([]byte(r.Collations), &cand.Collations); err != nil {
			continue
		}
		if err := json.Unmarshal([]byte(r.KeyOptions), &cand.Options); err != nil {
			continue
		}
		if err := json.Unmarshal([]byte(r.DefaultOpclass), &cand.DefaultOpclass); err != nil {
			continue
		}
		if err := json.Unmarshal([]byte(r.MatchesAttColl), &cand.MatchesAttColl); err != nil {
			continue
		}
		if postgresEquivalentIndexMatches(index, cand) {
			return true, nil
		}
	}
	return false, nil
}

func ensurePostgresPlannedIndex(conn *gorm.DB, spec plannedIndexSpec, plannedNames, verified map[string]bool) error {
	var found []struct {
		RelKind    string
		Valid      bool
		Unique     bool
		Partial    bool
		HasInclude bool
		OnTable    bool
		TableName  string
		Def        string
		Qualified  string
		Collations string
		KeyColumns string
	}
	// Looked up in the table's own schema, where CREATE INDEX puts it, which
	// current_schema() need not be: a search_path can name an existing schema
	// ahead of the one holding the tables. For the same reason a repair drops
	// it by its schema-qualified name: unqualified, the DROP would resolve
	// through search_path to a same-named index in another schema.
	// LEFT JOIN pg_index so a non-index relation (table, sequence, view, etc.)
	// occupying the same name in the schema is surfaced as a conflict instead
	// of letting CREATE INDEX CONCURRENTLY IF NOT EXISTS silently skip it.
	if err := conn.Raw(`SELECT c.relkind::text AS rel_kind,
		COALESCE(i.indisvalid, false) AS valid,
		COALESCE(i.indisunique, false) AS unique,
		(i.indpred IS NOT NULL) AS partial,
		COALESCE(i.indnatts <> i.indnkeyatts, false) AS has_include,
		COALESCE(i.indrelid = t.oid, false) AS on_table,
		COALESCE(rel.relname, '') AS table_name,
		COALESCE(pg_get_indexdef(i.indexrelid), '') AS def,
		format('%I.%I', n.nspname, c.relname) AS qualified,
		COALESCE((
			SELECT json_agg(CASE WHEN col.oid IS NULL THEN '' ELSE cn.nspname || '.' || col.collname END ORDER BY k.ord)::text
			FROM unnest(i.indcollation) WITH ORDINALITY AS k(colloid, ord)
			LEFT JOIN pg_collation col ON col.oid = k.colloid
			LEFT JOIN pg_namespace cn ON cn.oid = col.collnamespace
			WHERE k.ord <= i.indnkeyatts
		), '[]') AS collations,
		COALESCE((
			SELECT json_agg(COALESCE(a.attname, '') ORDER BY k.ord)::text
			FROM unnest(i.indkey) WITH ORDINALITY AS k(attnum, ord)
			LEFT JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = k.attnum
			WHERE k.ord <= i.indnkeyatts
		), '[]') AS key_columns
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		LEFT JOIN pg_index i ON i.indexrelid = c.oid
		LEFT JOIN pg_class rel ON rel.oid = i.indrelid
		JOIN pg_class t ON t.oid = ?::regclass
		WHERE c.relname = ? AND c.relnamespace = t.relnamespace`, spec.table, spec.name).Scan(&found).Error; err != nil {
		return fmt.Errorf("inspect %s: %w", spec.name, err)
	}
	if len(found) == 1 {
		if found[0].RelKind != "i" && found[0].RelKind != "I" {
			return fmt.Errorf("relation %s already exists in schema as relkind %q; refusing to skip index %s", found[0].Qualified, found[0].RelKind, spec.name)
		}
		if !found[0].OnTable && spec.refuseOtherTable {
			return fmt.Errorf("index %s already exists on table %s (expected %s); refusing to drop", spec.name, found[0].TableName, spec.table)
		}
		if found[0].Valid && found[0].Unique {
			targetTable := spec.table
			if !found[0].OnTable && found[0].TableName != "" {
				targetTable = found[0].TableName
			}
			return fmt.Errorf("index %s on %s is unique; refusing to replace with non-unique index", spec.name, targetTable)
		}
		if found[0].OnTable && found[0].Valid && !found[0].Unique && !found[0].Partial && !found[0].HasInclude {
			var keyCols, collations []string
			if err := json.Unmarshal([]byte(found[0].KeyColumns), &keyCols); err == nil {
				if err := json.Unmarshal([]byte(found[0].Collations), &collations); err == nil &&
					postgresPlannedIndexMatches(spec.plannedIndex, found[0].Def, collations, keyCols) {
					return nil
				}
			}
		}
		// Invalid — left behind by a concurrent build that failed, and this
		// server holds the lock, so nothing else is building it — or a valid
		// non-unique index on other columns/collation/options (or on a backup
		// table when !spec.refuseOtherTable).
		if err := conn.Exec("DROP INDEX CONCURRENTLY IF EXISTS " + found[0].Qualified).Error; err != nil {
			return fmt.Errorf("drop %s: %w", spec.name, err)
		}
	}
	if spec.allowEquivalent {
		if exists, err := postgresEquivalentIndexExists(conn, spec.plannedIndex, plannedNames, verified); err != nil {
			return err
		} else if exists {
			return nil
		}
	}
	statement := fmt.Sprintf("CREATE INDEX CONCURRENTLY IF NOT EXISTS %s ON %s (%s)", spec.name, spec.table, spec.columns)
	if err := conn.Exec(statement).Error; err != nil {
		return fmt.Errorf("create %s: %w", spec.name, err)
	}
	return nil
}
