package database_scopes

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
	"weak"

	"gorm.io/gorm"
	"mahresources/models"
	"mahresources/models/query_models"
	"mahresources/models/types"
)

// ErrInvalidDateFilter is a sentinel error for invalid date filter values.
// Handlers should check for this error using errors.Is and return HTTP 400.
var ErrInvalidDateFilter = fmt.Errorf("invalid date filter value")

// ValidateDateString checks whether a string is a valid date for use in date range filters.
// Accepted formats: "2006-01-02" (date only) and RFC 3339 (e.g., "2006-01-02T15:04:05Z07:00").
func ValidateDateString(s string) bool {
	if s == "" {
		return false
	}
	_, _, ok := parseDateBound(s)
	return ok
}

// SortColumnMatcher validates sort column strings to prevent SQL injection.
// Matches: column_name, column_name desc, column_name asc, meta->>'key', meta->>'key' desc
var SortColumnMatcher = regexp.MustCompile(`^(meta->>?'[a-z_]+'|[a-z_]+)(\s(desc|asc))?$`)

// metaSortMatcher extracts the key from meta sort expressions like meta->>'key_name'
var metaSortMatcher = regexp.MustCompile(`^meta->>?'([a-z_]+)'(\s+(desc|asc))?$`)

// groupSubtreeCTE selects all group IDs in the subtree rooted at the single
// placeholder ID (including the root itself). UNION (not UNION ALL)
// deduplicates, so ownership cycles terminate. Works on SQLite and Postgres.
const groupSubtreeCTE = `WITH RECURSIVE group_subtree(id) AS (
	SELECT id FROM groups WHERE id = ?
	UNION
	SELECT g.id FROM groups g INNER JOIN group_subtree gs ON g.owner_id = gs.id
) SELECT id FROM group_subtree`

// GetLikeOperator returns "ILIKE" for Postgres (case-insensitive), "LIKE" for others.
func GetLikeOperator(db *gorm.DB) string {
	if db.Config.Dialector.Name() == "postgres" {
		return "ILIKE"
	}
	return "LIKE"
}

// ValidateSortColumn checks if a sort string is safe for use in ORDER BY clauses.
// A credential column (models.IsCredentialColumnName) is refused: ordering by
// it would let a lister compare share tokens it cannot read (#165).
func ValidateSortColumn(sort string) bool {
	match := SortColumnMatcher.FindStringSubmatch(sort)
	if sort == "" || match == nil {
		return false
	}
	return !models.IsCredentialColumnName(match[1])
}

// resourceSortColumns enumerates the real database columns on models.Resource.
// Keeping this explicit allowlist prevents SQL reserved words (e.g. "order",
// "select", "group"), SQL literals (e.g. "null", "true", "false"), and
// nonexistent column names from slipping past SortColumnMatcher into ORDER BY.
var resourceSortColumns = map[string]struct{}{
	"id":                   {},
	"created_at":           {},
	"updated_at":           {},
	"created_by_user_id":   {},
	"guid":                 {},
	"name":                 {},
	"original_name":        {},
	"original_location":    {},
	"hash":                 {},
	"hash_type":            {},
	"location":             {},
	"storage_location":     {},
	"description":          {},
	"meta":                 {},
	"width":                {},
	"height":               {},
	"file_size":            {},
	"category":             {},
	"content_type":         {},
	"content_category":     {},
	"resource_category_id": {},
	"series_id":            {},
	"own_meta":             {},
	"owner_id":             {},
	"current_version_id":   {},
}

// ValidateResourceSortColumn checks that sort is either a validated metadata
// sort expression (meta->>'key' / meta->'key' with optional asc/desc) or a real
// column on the resources table (with optional asc/desc).
func ValidateResourceSortColumn(sort string) bool {
	if !ValidateSortColumn(sort) {
		return false
	}
	if metaSortMatcher.MatchString(sort) {
		return true
	}
	match := SortColumnMatcher.FindStringSubmatch(sort)
	if match == nil {
		return false
	}
	_, ok := resourceSortColumns[match[1]]
	return ok
}

// convertMetaSortForSQLite converts meta->>'key' to json_extract(meta, '$.key') for SQLite.
// SQLite 3.38+ supports ->> but older versions (like the one bundled with go-sqlite3) don't.
// tablePrefix (e.g., "groups.") is prepended to disambiguate the meta column in JOINed queries.
func convertMetaSortForSQLite(sort, tablePrefix string) string {
	matches := metaSortMatcher.FindStringSubmatch(sort)
	if matches == nil {
		return sort
	}
	// matches[1] is the key name, matches[2] is the direction (with leading space) or empty
	key := matches[1]
	direction := strings.TrimSpace(matches[2])
	result := "json_extract(" + tablePrefix + "meta, '$." + key + "')"
	if direction != "" {
		result += " " + direction
	}
	return result
}

// convertMetaSortForPostgres changes the public/meta-sort syntax from text
// extraction (->>) to type-preserving JSONB extraction (->). Keeping the JSON
// scalar type is important for schema-defined numeric fields: ->> would sort
// values such as 9 and 10 as strings.
func convertMetaSortForPostgres(sort, tablePrefix string) string {
	matches := metaSortMatcher.FindStringSubmatch(sort)
	if matches == nil {
		return sort
	}
	key := matches[1]
	direction := strings.TrimSpace(matches[2])
	result := tablePrefix + "meta->'" + key + "'"
	if direction != "" {
		result += " " + direction
	}
	return result
}

// likeEscapeClause is the suffix that makes `\` the escape character of a LIKE
// expression, so a caller can pass a pattern containing an escaped wildcard.
const likeEscapeClause = ` ESCAPE '\'`

// LikeTermIsUnmatchable reports whether a search term can match no stored text
// at all, so a caller can answer it without asking the database.
//
// Both cases are bytes Postgres refuses inside a text parameter outright
// (SQLSTATE 22021, "invalid byte sequence for encoding UTF8"): a NUL, and any
// sequence that is not valid UTF-8. A term carrying either answered HTTP 500
// rather than "no matches" — and stored text is valid UTF-8 containing no NUL,
// so "no matches" is both the safe answer and the true one.
func LikeTermIsUnmatchable(term string) bool {
	return strings.ContainsRune(term, 0) || !utf8.ValidString(term)
}

// LikePattern builds a LIKE pattern with proper escaping of wildcard characters.
// Returns the escaped pattern and the ESCAPE clause suffix to append to the LIKE expression.
func LikePattern(term string) (pattern string, escapeClause string) {
	escaped := strings.ReplaceAll(term, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `%`, `\%`)
	escaped = strings.ReplaceAll(escaped, `_`, `\_`)
	return "%" + escaped + "%", likeEscapeClause
}

// dbBoolCache caches an immutable boolean property per *sql.DB handle without
// retaining a strong reference to the handle. Entries are automatically
// evicted via runtime.AddCleanup when the *sql.DB is garbage-collected.
type dbBoolCache struct {
	m sync.Map // map[weak.Pointer[sql.DB]]bool
}

func (c *dbBoolCache) Load(db *sql.DB) (bool, bool) {
	if db == nil {
		return false, false
	}
	v, ok := c.m.Load(weak.Make(db))
	if !ok {
		return false, false
	}
	return v.(bool), true
}

func (c *dbBoolCache) Store(db *sql.DB, val bool) {
	if db == nil {
		return
	}
	wk := weak.Make(db)
	if _, loaded := c.m.LoadOrStore(wk, val); !loaded {
		runtime.AddCleanup(db, func(k weak.Pointer[sql.DB]) {
			c.m.Delete(k)
		}, wk)
		return
	}
	c.m.Store(wk, val)
}

func (c *dbBoolCache) Delete(db *sql.DB) {
	if db == nil {
		return
	}
	c.m.Delete(weak.Make(db))
}

// sqliteUTF8Cache caches PRAGMA encoding == "UTF-8" per *sql.DB handle.
// SQLite's database encoding is immutable once any table exists, so a single
// check per *sql.DB avoids repeated PRAGMA round trips on hot list queries.
var sqliteUTF8Cache dbBoolCache

// postgresUTF8Cache caches SHOW server_encoding == "UTF8" per *sql.DB handle.
// A PostgreSQL database's server_encoding is immutable after CREATE DATABASE,
// so a single check per *sql.DB avoids repeated round trips on hot list queries.
var postgresUTF8Cache dbBoolCache

func underlyingSQLDB(db *gorm.DB) *sql.DB {
	if db == nil {
		return nil
	}
	if db.Config != nil && db.Config.ConnPool != nil {
		if sqlDB, ok := db.Config.ConnPool.(*sql.DB); ok && sqlDB != nil {
			return sqlDB
		}
		if getter, ok := db.Config.ConnPool.(gorm.GetDBConnector); ok && getter != nil {
			if sqlDB, err := getter.GetDBConn(); err == nil && sqlDB != nil {
				return sqlDB
			}
		}
	}
	if sqlDB, err := db.DB(); err == nil && sqlDB != nil {
		return sqlDB
	}
	return nil
}

// activeConnPool returns the active connection pool for probing encoding on db,
// preferring db.Statement.ConnPool so an open *sql.Tx on a single-connection
// pool (SetMaxOpenConns(1)) never deadlocks waiting for a second connection.
func activeConnPool(db *gorm.DB, sqlDB *sql.DB) gorm.ConnPool {
	if db.Statement != nil && db.Statement.ConnPool != nil {
		return db.Statement.ConnPool
	}
	if db.Config != nil && db.Config.ConnPool != nil {
		return db.Config.ConnPool
	}
	if sqlDB != nil {
		return sqlDB
	}
	return nil
}

// SQLiteSupportsBinaryUTF8Prefix reports whether db is a SQLite database using
// UTF-8 text encoding, where COLLATE BINARY compares strings in UTF-8 byte
// order (matching Unicode scalar order and PrefixRangeBounds).
//
// On UTF-16LE / UTF-16BE SQLite databases, COLLATE BINARY compares UTF-16
// bytes, so UTF-8 range bounds produce false positives and missed matches.
// Returns true only for an explicit DryRun SQLite session when no live
// connection is available to probe; on a live connection, any PRAGMA encoding
// failure fails closed (returns false without caching) so queries fall back to
// the encoding-independent substr(...) COLLATE BINARY = ? predicate.
func SQLiteSupportsBinaryUTF8Prefix(db *gorm.DB) bool {
	if db == nil || db.Config == nil || db.Config.Dialector == nil || db.Config.Dialector.Name() != "sqlite" {
		return false
	}
	sqlDB := underlyingSQLDB(db)
	if sqlDB != nil {
		if v, ok := sqliteUTF8Cache.Load(sqlDB); ok {
			return v
		}
	}
	pool := activeConnPool(db, sqlDB)
	if pool == nil {
		return db.DryRun
	}
	ctx := context.Background()
	if db.Statement != nil && db.Statement.Context != nil {
		ctx = db.Statement.Context
	}
	var enc string
	if err := pool.QueryRowContext(ctx, "PRAGMA encoding").Scan(&enc); err != nil {
		return db.DryRun
	}
	isUTF8 := strings.EqualFold(strings.TrimSpace(enc), "UTF-8")
	if sqlDB != nil {
		sqliteUTF8Cache.Store(sqlDB, isUTF8)
	}
	return isUTF8
}

// PostgresSupportsBinaryUTF8Prefix reports whether db is a PostgreSQL database
// using UTF-8 server_encoding, where COLLATE pg_catalog."C" compares strings in
// UTF-8 byte order (matching Unicode scalar order and PrefixRangeBounds).
//
// On non-UTF-8 PostgreSQL databases (such as WIN1252, LATIN1, or SQL_ASCII),
// COLLATE pg_catalog."C" compares server-encoded bytes, so Unicode-scalar
// successor bounds from PrefixRangeBounds can falsely admit intermediate bytes
// (e.g. WIN1252 0x93 between 'Ž' 0x8E and 'ž' 0x9E) or fail to encode into the
// server encoding at all (e.g. U+0100 'Ā' as successor of U+00FF 'ÿ' on LATIN1).
// Returns true only for an explicit DryRun PostgreSQL session when no live
// connection is available to probe; on a live connection, any probe failure
// fails closed (returns false without caching) so queries fall back to the
// encoding-independent left(column, char_length(?)) COLLATE pg_catalog."C" = ?
// predicate.
func PostgresSupportsBinaryUTF8Prefix(db *gorm.DB) bool {
	if db == nil || db.Config == nil || db.Config.Dialector == nil || db.Config.Dialector.Name() != "postgres" {
		return false
	}
	sqlDB := underlyingSQLDB(db)
	if sqlDB != nil {
		if v, ok := postgresUTF8Cache.Load(sqlDB); ok {
			return v
		}
	}
	pool := activeConnPool(db, sqlDB)
	if pool == nil {
		return db.DryRun
	}
	ctx := context.Background()
	if db.Statement != nil && db.Statement.Context != nil {
		ctx = db.Statement.Context
	}
	var enc string
	if err := pool.QueryRowContext(ctx, "SHOW server_encoding").Scan(&enc); err != nil {
		return db.DryRun
	}
	trimmed := strings.TrimSpace(enc)
	isUTF8 := strings.EqualFold(trimmed, "UTF8") || strings.EqualFold(trimmed, "UTF-8")
	if sqlDB != nil {
		postgresUTF8Cache.Store(sqlDB, isUTF8)
	}
	return isUTF8
}

// PrefixRangeBounds returns the inclusive lower bound and optional exclusive
// upper bound for matching valid UTF-8 strings that start with prefix in
// byte/codepoint order. Because UTF-8 preserves Unicode scalar order, a valid
// UTF-8 string s starts with prefix iff s >= lower (and s < upper when
// hasUpper is true) under UTF-8 SQLite COLLATE BINARY or PostgreSQL
// COLLATE pg_catalog."C".
//
// Stepping at the rune level (skipping the surrogate range U+D800..U+DFFF)
// guarantees upper is always valid UTF-8, which PostgreSQL requires of text
// parameters.
func PrefixRangeBounds(prefix string) (lower, upper string, hasUpper bool) {
	lower = prefix
	for i := len(prefix); i > 0; {
		r, size := utf8.DecodeLastRuneInString(prefix[:i])
		i -= size
		if r < utf8.MaxRune {
			next := r + 1
			if next == 0xD800 {
				next = 0xE000
			}
			return lower, prefix[:i] + string(next), true
		}
	}
	return lower, "", false
}

// truncateRunes returns the first maxRunes UTF-8 runes of s and reports whether
// s had more than maxRunes runes.
func truncateRunes(s string, maxRunes int) (string, bool) {
	if maxRunes <= 0 {
		return "", len(s) > 0
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i], true
		}
		count++
	}
	return s, false
}

// ApplyPrefixFilter restricts column to rows starting with prefix using an
// exact, case-sensitive prefix predicate on both SQLite and PostgreSQL.
//
// On UTF-8 SQLite databases, explicit COLLATE BINARY with >= / < seeks the
// BINARY B-tree index and preserves exact-case semantics even if the column
// was declared COLLATE NOCASE. On UTF-16LE / UTF-16BE SQLite databases,
// COLLATE BINARY orders by UTF-16 bytes rather than UTF-8 bytes, so an
// encoding-independent substr(column, 1, runeLen) COLLATE BINARY = ? predicate
// is used instead.
//
// On UTF-8 PostgreSQL databases, explicit COLLATE pg_catalog."C" with >= / <
// seeks the (column COLLATE pg_catalog."C") index regardless of database locale
// or search_path (immune to custom collations named "C" in another schema),
// even when the column uses a nondeterministic ICU collation and under generic
// prepared-statement plans. On non-UTF-8 PostgreSQL databases (e.g. WIN1252,
// LATIN1, or SQL_ASCII), binding prefix as text fails with a server encoding
// error when prefix contains characters unrepresentable in the server encoding
// (such as emoji on LATIN1), so prefix is bound as UTF-8 bytea and compared
// against substring(convert_to(column, 'UTF8') FROM 1 FOR ?) = ? instead.
func ApplyPrefixFilter(db *gorm.DB, column, prefix string) *gorm.DB {
	if prefix == "" {
		return db
	}
	if LikeTermIsUnmatchable(prefix) {
		return db.Where("1 = 0")
	}
	lower, upper, hasUpper := PrefixRangeBounds(prefix)
	if db.Config.Dialector.Name() == "postgres" {
		if !PostgresSupportsBinaryUTF8Prefix(db) {
			prefixBytes := []byte(prefix)
			return db.Where("substring(convert_to("+column+", 'UTF8') FROM 1 FOR ?) = ?", len(prefixBytes), prefixBytes)
		}
		if hasUpper {
			return db.Where(column+` COLLATE pg_catalog."C" >= ? AND `+column+` COLLATE pg_catalog."C" < ?`, lower, upper)
		}
		return db.Where(column+` COLLATE pg_catalog."C" >= ?`, lower)
	}
	if db.Config.Dialector.Name() == "sqlite" && !SQLiteSupportsBinaryUTF8Prefix(db) {
		return db.Where("substr("+column+", 1, ?) COLLATE BINARY = ?", utf8.RuneCountInString(prefix), prefix)
	}
	if hasUpper {
		return db.Where(column+" COLLATE BINARY >= ? AND "+column+" COLLATE BINARY < ?", lower, upper)
	}
	return db.Where(column+" COLLATE BINARY >= ?", lower)
}

// ApplyOwnerPrefixFilter is ApplyPrefixFilter for resource queries that also
// filter by owner (OwnerId, ShowWithoutOwner, or a subtree-scoped principal).
//
// On UTF-8 PostgreSQL databases:
//   - For prefixes up to models.PostgresOwnerNamePrefixKeyRunes (256) runes,
//     left(column, 256) COLLATE pg_catalog."C" >= lower [AND < upper] is
//     mathematically equivalent to the full-column prefix predicate (because
//     the first 256 runes fully determine any prefix of length <= 256), while
//     seeking the bounded composite idx_resources_owner_name_prefix directly
//     without triggering a redundant BitmapAnd against idx_resources_name_prefix
//     under generic prepared-statement plans.
//   - For prefixes longer than 256 runes, it emits BOTH an equality seek on
//     left(column, 256) COLLATE pg_catalog."C" = head256 AND the full-column
//     residual predicate on column COLLATE pg_catalog."C", guaranteeing exact
//     prefix semantics for prefixes of any length.
//
// On SQLite and non-UTF-8 PostgreSQL databases, it delegates directly to
// ApplyPrefixFilter.
func ApplyOwnerPrefixFilter(db *gorm.DB, column, prefix string) *gorm.DB {
	if prefix == "" {
		return db
	}
	if LikeTermIsUnmatchable(prefix) {
		return db.Where("1 = 0")
	}
	if db.Config.Dialector.Name() == "postgres" && PostgresSupportsBinaryUTF8Prefix(db) {
		keyExpr := fmt.Sprintf(`left(%s, %d) COLLATE pg_catalog."C"`, column, models.PostgresOwnerNamePrefixKeyRunes)
		if head, truncated := truncateRunes(prefix, models.PostgresOwnerNamePrefixKeyRunes); truncated {
			return ApplyPrefixFilter(db.Where(keyExpr+" = ?", head), column, prefix)
		}
		lower, upper, hasUpper := PrefixRangeBounds(prefix)
		if hasUpper {
			return db.Where(keyExpr+" >= ? AND "+keyExpr+" < ?", lower, upper)
		}
		return db.Where(keyExpr+" >= ?", lower)
	}
	return ApplyPrefixFilter(db, column, prefix)
}

// deduplicateUints returns a new slice with duplicate values removed, preserving order.
func deduplicateUints(ids []uint) []uint {
	seen := make(map[uint]bool, len(ids))
	result := make([]uint, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			result = append(result, id)
		}
	}
	return result
}

// applyDateRangeOn adds a date range filter on one column. label names the
// filter in the error message, so a caller sees the parameter it actually sent
// rather than the column the scope happens to use.
// Invalid date strings cause an error on the *gorm.DB via AddError, which propagates through the chain.
func applyDateRangeOn(db *gorm.DB, column, label, before, after string) *gorm.DB {
	if before != "" {
		if !ValidateDateString(before) {
			_ = db.AddError(fmt.Errorf("%w: %sBefore=%q is not a valid date (expected YYYY-MM-DD or RFC 3339)", ErrInvalidDateFilter, label, before))
			return db
		}
		db = applyDateBound(db, column, before, upperBound)
	}
	if after != "" {
		if !ValidateDateString(after) {
			_ = db.AddError(fmt.Errorf("%w: %sAfter=%q is not a valid date (expected YYYY-MM-DD or RFC 3339)", ErrInvalidDateFilter, label, after))
			return db
		}
		db = applyDateBound(db, column, after, lowerBound)
	}
	return db
}

// Which end of the range a bound is. It decides what a bound outside every
// storable year means, and the two answers are opposites.
type dateBoundEnd int

const (
	upperBound dateBoundEnd = iota
	lowerBound
)

// applyDateBound adds one end of a date range.
//
// A bound outside the years the databases can hold is answered here rather than
// sent to the engine, because Go's RFC 3339 is wider than both of them: year
// zero exists to Go and not to Postgres (SQLSTATE 22008), and
// `9999-12-31T23:00:00-14:00` is year 10000 once it is in UTC, whose five-digit
// string destroys the fixed-width lexical ordering SQLite compares on.
//
// The answer depends on which end it is, which is why it is not a clamp: a lower
// bound below every stored row is no restriction at all, and the *same string*
// as an upper bound excludes everything. Clamping to the nearest representable
// instant gets both wrong at the boundary, since a row sitting exactly on the
// clamped instant then satisfies a bound that names something beyond it.
//
// "No restriction" is still `IS NOT NULL` rather than no predicate: completed_at
// is nullable, and a download that never finished is outside every window that
// names a finish time — a property the ordinary comparison gives for free and
// that dropping the predicate would quietly reverse.
func applyDateBound(db *gorm.DB, column, bound string, end dateBoundEnd) *gorm.DB {
	switch outOfStorableRange(bound) {
	case below:
		if end == lowerBound {
			return db.Where(column + " IS NOT NULL")
		}
		return db.Where("1 = 0")
	case above:
		if end == upperBound {
			return db.Where(column + " IS NOT NULL")
		}
		return db.Where("1 = 0")
	}

	lhs, value := dateComparison(db, column, bound)
	if end == upperBound {
		return db.Where(lhs+" <= ?", value)
	}
	return db.Where(lhs+" >= ?", value)
}

// Where a bound sits relative to the four-digit years both engines can express.
type storableRangePosition int

const (
	within storableRangePosition = iota
	below
	above
)

// outOfStorableRange reports whether a bound names a year no database here can
// hold. The comparison is made in UTC, because that is the frame both the
// Postgres parameter and the SQLite normalisation end up in: an offset can move
// a four-digit local year out of range and a five-digit one in.
func outOfStorableRange(bound string) storableRangePosition {
	at, _, ok := parseDateBound(bound)
	if !ok {
		return within
	}
	switch {
	case at.UTC().Year() < 1:
		return below
	case at.UTC().Year() > 9999:
		return above
	}
	return within
}

// parseDateBound parses either shape a date filter admits, and reports which one
// it was. Which layout parsed is the answer to "is this a bare day or an
// instant?"; sniffing the string for a "T" was not, because the two questions
// come apart on any input Go's layouts happen to read differently.
//
// The grammar is deliberately Go's RFC 3339 and no wider, although §5.6 of the
// RFC permits a lower-case separator and zone. ValidateDateString is shared with
// scopes that validate a bound and then compare the caller's *raw string*
// lexically (note_scope's four start/end bounds), so admitting a spelling here
// admits it into a comparison that reads it wrong and answers no error at all.
// A stricter validator refuses it, which is the safe half of that trade.
func parseDateBound(bound string) (at time.Time, isInstant bool, ok bool) {
	if day, err := time.Parse(dateOnlyFormat, bound); err == nil {
		return day, false, true
	}
	if instant, err := time.Parse(time.RFC3339, bound); err == nil {
		return instant, true, true
	}
	return time.Time{}, false, false
}

// sqliteInstantFormat is how both sides of an RFC 3339 comparison are written on
// SQLite: UTC, fixed width, whole seconds.
//
// Whole seconds because strftime's millisecond field cannot be matched from Go.
// It rounds — .9009 reads back as .901 — except at a second boundary, where it
// clamps instead: .9999 reads back as .999, not the .000 of the next second that
// rounding would give. Go has no formatting verb with that behaviour, and a
// bound formatted with either rule disagrees with the column under the other.
// %S truncates unconditionally, on both sides, so the two agree everywhere.
//
// The cost is that a bound is accurate to the second and the second it names is
// wholly inside the range at either end — the same shape as a bare date naming a
// whole day, and finer than anything this app's date inputs can express.
const sqliteInstantFormat = "2006-01-02 15:04:05"

// dateOnlyFormat is the bare-day shape the date inputs emit.
const dateOnlyFormat = "2006-01-02"

// dateComparison decides how one side of a date bound is compared, returning the
// expression to compare and the value to bind.
//
// SQLite has no date type: go-sqlite3 stores a time as `2006-01-02 15:04:05...`
// with a space, and the comparison is then lexical. A bare YYYY-MM-DD bound
// sorts correctly against that, so it is left alone — bare column, index intact,
// and it is the only shape the date inputs emit.
//
// An RFC 3339 bound does not. It carries a `T` where the stored text has a
// space, and a space sorts *below* every digit, so
// `2026-03-03 14:00:00+00:00 <= 2026-03-03T13:00:00Z` is true and an afternoon
// download is reported as having finished before lunch. Both bounds were wrong,
// in opposite directions, and neither reported an error.
//
// Such a bound is therefore normalised on both sides: strftime rewrites the
// column into UTC, and the parameter is rendered the same way *in Go*, at the
// granularity sqliteInstantFormat explains. Parsing it here rather than handing
// the caller's text to the database matters on both engines — Go's RFC 3339 accepts a comma fraction
// (`13:00:00,5Z`) that SQLite's date functions answer NULL for, silently
// matching no rows, and that Postgres rejects outright with a 500. Wrapping the
// column costs its index, which is why only this path pays it.
//
// Postgres has a real timestamp type, so there the bound is only re-emitted in
// canonical UTC form and the column is left bare and indexed. UTC, not the
// offset the caller wrote: Go's RFC 3339 admits offsets out to ±23:59 and
// Postgres refuses anything past ±15:59 with SQLSTATE 22009, so a valid bound
// answered 500.
//
// One asymmetry remains by choice: a bare date is compared against the stored
// text, an RFC 3339 bound against a normalised instant. The two diverge only
// where the database stores a non-UTC offset, and closing it would mean putting
// the common, indexed path through strftime as well.
func dateComparison(db *gorm.DB, column, bound string) (lhs, value string) {
	at, isInstant, ok := parseDateBound(bound)
	if !ok {
		// ValidateDateString admitted it, so this is unreachable; comparing the
		// raw text is what the caller would have got anyway.
		return column, bound
	}
	if !isInstant {
		// A bare date is compared as written — bare column, index intact.
		return column, bound
	}
	at = at.UTC()
	if db.Config.Dialector.Name() == "postgres" {
		return column, at.Format(time.RFC3339Nano)
	}
	return "strftime('%Y-%m-%d %H:%M:%S', " + column + ")", at.Format(sqliteInstantFormat)
}

// instantWindowMargin is how far the indexed text window of InstantRange reaches
// past each end. A stored time's wall clock is within fourteen hours of its
// instant (the widest zone offsets are -12:00 and +14:00), so its calendar date
// is at most one day away from the instant's UTC date. Two days leaves the date
// prefix alone to decide every comparison with the window's ends, whatever
// separator or offset notation follows it.
const instantWindowMargin = 2 * 24 * time.Hour

// InstantRange is a scope restricting column to the instants in [start, end).
//
// PostgreSQL stores timestamptz and compares instants, so there the bounds are
// bound as they are. SQLite has no timestamp type: go-sqlite3 stores a time as
// text in the offset it was given, and GORM stamps rows in the server's zone, so
// comparing the column with a bound written in another offset compares wall
// clocks. A row created at 00:30 +02:00 sorted after a bucket ending at 00:00 UTC
// although it was two hours earlier. julianday() reads the offset and yields the
// instant, but a column wrapped in it loses its index, so the SQLite predicate
// first bounds the bare column by a text window wide enough to hold every
// instant of the range in any offset, which the index answers, and then compares
// instants inside it. julianday() resolves milliseconds, so a row within half a
// millisecond of a bound may be counted on its other side.
func InstantRange(column string, start, end time.Time) func(db *gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		if db.Config.Dialector.Name() != "sqlite" {
			return db.Where(column+" >= ? AND "+column+" < ?", start, end)
		}
		return db.Where(
			column+" >= ? AND "+column+" < ? AND julianday("+column+") >= julianday(?) AND julianday("+column+") < julianday(?)",
			start.UTC().Add(-instantWindowMargin).Format(dateOnlyFormat),
			end.UTC().Add(instantWindowMargin).Format(dateOnlyFormat),
			start.UTC().Format(sqliteJulianFormat),
			end.UTC().Format(sqliteJulianFormat),
		)
	}
}

// InstantAfter is a scope keeping the rows whose later column holds a later
// instant than their earlier one.
//
// SQLite stores timestamps as text in the offset, separator and precision used
// when each value was written. Compare a fixed-width key made from the UTC whole
// second and the fractional nanoseconds, so equivalent instants have the same
// key and sub-millisecond writes keep their order. Numeric legacy values retain
// SQLite's existing native comparison. The scope adds no range of its own, so
// it rides on one that already bounds the scan, InstantRange's for one;
// PostgreSQL compares timestamptz values natively.
func InstantAfter(later, earlier string) func(db *gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		if db.Config.Dialector.Name() != "sqlite" {
			return db.Where(later + " > " + earlier)
		}
		return db.Where(
			"(((typeof(" + later + ") <> 'text' OR typeof(" + earlier + ") <> 'text') AND " + later + " > " + earlier + ") OR " +
				"(typeof(" + later + ") = 'text' AND typeof(" + earlier + ") = 'text' AND " +
				sqliteInstantOrderKey(later) + " > " + sqliteInstantOrderKey(earlier) + "))",
		)
	}
}

const sqliteInstantEpochBias = 1_000_000_000_000

// sqliteInstantOrderKey returns a lexically sortable key for the text formats
// the SQLite driver reads: a signed UTC whole second plus up to nine fractional
// digits, with an epoch bias that keeps years 0000 through 9999 nonnegative.
// SQLite's date functions round fractional input to milliseconds, so extract
// the nanoseconds separately with integer arithmetic and remove the numeric
// offset from the wall second.
func sqliteInstantOrderKey(column string) string {
	wallSecond := "CAST(strftime('%s', substr(" + column + ", 1, 19)) AS INTEGER)"
	offsetSign := "(CASE WHEN substr(" + column + ", -6, 1) = '+' AND substr(" + column +
		", -3, 1) = ':' THEN 1 WHEN substr(" + column + ", -6, 1) = '-' AND substr(" + column +
		", -3, 1) = ':' THEN -1 ELSE 0 END)"
	offsetSeconds := "(" + offsetSign + " * (CAST(substr(" + column + ", -5, 2) AS INTEGER) * 3600 + " +
		"CAST(substr(" + column + ", -2, 2) AS INTEGER) * 60))"
	fractionText := "CASE WHEN substr(" + column + ", -1, 1) = 'Z' THEN substr(" + column +
		", 21, length(" + column + ") - 21) WHEN " + offsetSign + " <> 0 THEN substr(" + column +
		", 21, length(" + column + ") - 26) ELSE substr(" + column + ", 21) END"
	fractionDigits := "substr((" + fractionText + ") || '000000000', 1, 9)"
	fractionalNanos := "(CASE WHEN substr(" + column + ", 20, 1) IN ('.', ',') THEN " +
		"CAST(" + fractionDigits + " AS INTEGER) ELSE 0 END)"
	return "(CASE WHEN strftime('%s', substr(" + column + ", 1, 19)) IS NULL THEN NULL ELSE " +
		"printf('%013d%09d', " + wallSecond + " - " + offsetSeconds + " + " +
		fmt.Sprint(sqliteInstantEpochBias) + ", " + fractionalNanos + ") END)"
}

// sqliteJulianFormat writes a bound julianday() reads as UTC: no offset, and the
// milliseconds it resolves.
const sqliteJulianFormat = "2006-01-02 15:04:05.000"

// The two kinds of timeline bar: rows created in a bucket, and rows edited in it.
const (
	TimelineCreated = "created"
	TimelineUpdated = "updated"
)

// TimelineBucket is a scope keeping the rows one timeline bar counts: those
// whose prefix+created_at (TimelineCreated) or prefix+updated_at
// (TimelineUpdated) instant is in [start, end), and for an updated bar only the
// rows edited after they were created. The chart's counts and the list a bar
// drills down to both go through it, so the two cannot disagree (#242).
func TimelineBucket(prefix, mode string, start, end time.Time) func(db *gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		if mode == TimelineUpdated {
			db = InstantRange(prefix+"updated_at", start, end)(db)
			return InstantAfter(prefix+"updated_at", prefix+"created_at")(db)
		}
		return InstantRange(prefix+"created_at", start, end)(db)
	}
}

// ApplyTimelineBucket applies the TimelineBucket, TimelineBucketStart and
// TimelineBucketEnd filters, the bar a timeline drill-down names. A bucket is
// all three or none of them: a partial or malformed one is refused rather than
// ignored, since ignoring it would list every row under the bar's heading.
func ApplyTimelineBucket(db *gorm.DB, prefix, mode, start, end string) *gorm.DB {
	if mode == "" && start == "" && end == "" {
		return db
	}
	if mode != TimelineCreated && mode != TimelineUpdated {
		_ = db.AddError(fmt.Errorf("%w: TimelineBucket=%q must be %q or %q", ErrInvalidDateFilter, mode, TimelineCreated, TimelineUpdated))
		return db
	}
	from, ok := parseTimelineBucketBound(start)
	if !ok {
		_ = db.AddError(fmt.Errorf("%w: TimelineBucketStart=%q is not a valid date (expected YYYY-MM-DD or RFC 3339)", ErrInvalidDateFilter, start))
		return db
	}
	to, ok := parseTimelineBucketBound(end)
	if !ok {
		_ = db.AddError(fmt.Errorf("%w: TimelineBucketEnd=%q is not a valid date (expected YYYY-MM-DD or RFC 3339)", ErrInvalidDateFilter, end))
		return db
	}
	return TimelineBucket(prefix, mode, from, to)(db)
}

// parseTimelineBucketBound reads one end of a bucket. A bare date is its UTC
// midnight, as bucket boundaries are. A year outside the ones both engines can
// store is refused: Postgres rejects year zero with SQLSTATE 22008, and no
// bucket the server generates names one. So is the last stretch of year 9999,
// whose SQLite text window (instantWindowMargin past it) would be a five-digit
// year that sorts below every stored timestamp and so match nothing.
func parseTimelineBucketBound(s string) (time.Time, bool) {
	at, _, ok := parseDateBound(s)
	if !ok || outOfStorableRange(s) != within {
		return time.Time{}, false
	}
	at = at.UTC()
	if at.Add(instantWindowMargin).Year() > 9999 {
		return time.Time{}, false
	}
	return at, true
}

// ApplyDateRange adds created_at filters for the given column prefix if provided.
// The prefix should be empty string for simple table queries, or "tablename." for joined queries.
func ApplyDateRange(db *gorm.DB, prefix, before, after string) *gorm.DB {
	return applyDateRangeOn(db, prefix+"created_at", "created", before, after)
}

// ApplyUpdatedDateRange adds updated_at filters for the given column prefix if provided.
// The prefix should be empty string for simple table queries, or "tablename." for joined queries.
func ApplyUpdatedDateRange(db *gorm.DB, prefix, before, after string) *gorm.DB {
	return applyDateRangeOn(db, prefix+"updated_at", "updated", before, after)
}

// ApplyCompletedDateRange adds completed_at filters for the given column prefix
// if provided. A NULL completed_at fails both comparisons, which is what an
// unfinished row deserves: it is outside every window that names a finish time.
func ApplyCompletedDateRange(db *gorm.DB, prefix, before, after string) *gorm.DB {
	return applyDateRangeOn(db, prefix+"completed_at", "completed", before, after)
}

// ApplyMetaQuery applies MetaQuery filters to a GORM query. Same-key EQ entries
// are grouped into an OR clause (for multi-select enum semantics), while
// different-key entries and non-EQ operators are AND'd as before.
func ApplyMetaQuery(db *gorm.DB, metaQuery []query_models.ColumnMeta, column string) *gorm.DB {
	if len(metaQuery) == 0 {
		return db
	}

	// Group same-key EQ entries for OR semantics
	type eqGroup struct {
		values []any
	}
	eqGroups := make(map[string]*eqGroup)
	var nonGrouped []query_models.ColumnMeta

	for _, v := range metaQuery {
		if v.Key == "" {
			continue
		}
		if v.Operation == "EQ" || v.Operation == "" {
			g, ok := eqGroups[v.Key]
			if !ok {
				g = &eqGroup{}
				eqGroups[v.Key] = g
			}
			g.values = append(g.values, v.Value)
		} else {
			nonGrouped = append(nonGrouped, v)
		}
	}

	// Apply grouped EQ entries: if a key has multiple values, OR them
	for key, g := range eqGroups {
		if len(g.values) == 1 {
			db = db.Where(types.JSONQuery(column).Operation(types.OperatorEquals, g.values[0], key))
		} else {
			// Build OR clause for multiple values
			orDB := db.Session(&gorm.Session{NewDB: true})
			for i, val := range g.values {
				if i == 0 {
					orDB = orDB.Where(types.JSONQuery(column).Operation(types.OperatorEquals, val, key))
				} else {
					orDB = orDB.Or(types.JSONQuery(column).Operation(types.OperatorEquals, val, key))
				}
			}
			db = db.Where(orDB)
		}
	}

	// Apply non-grouped entries normally (AND)
	for _, v := range nonGrouped {
		db = db.Where(types.JSONQuery(column).Operation(getOperationType(v.Operation), v.Value, v.Key))
	}

	return db
}

// ApplyPrefixedMetaQuery applies parent./child. prefixed MetaQuery entries
// using subqueries on the "groups p" alias table. Same-key EQ entries are
// grouped into OR within a single subquery, matching ApplyMetaQuery behavior.
//
// joinCondition links alias "p" to the main "groups" table
// (e.g., "groups.owner_id = p.id"). countOp compares the count
// (e.g., "= 1" or ">= 1").
func ApplyPrefixedMetaQuery(db, originalDB *gorm.DB, entries []query_models.ColumnMeta, joinCondition, countOp string) *gorm.DB {
	if len(entries) == 0 {
		return db
	}

	// Group same-key EQ entries for OR semantics
	type eqGroup struct{ values []any }
	eqGroups := make(map[string]*eqGroup)
	var nonGrouped []query_models.ColumnMeta

	for _, e := range entries {
		if e.Operation == "EQ" || e.Operation == "" {
			g, ok := eqGroups[e.Key]
			if !ok {
				g = &eqGroup{}
				eqGroups[e.Key] = g
			}
			g.values = append(g.values, e.Value)
		} else {
			nonGrouped = append(nonGrouped, e)
		}
	}

	// Apply grouped EQ entries
	for key, g := range eqGroups {
		if len(g.values) == 1 {
			subSelect := originalDB.
				Table("groups p").
				Select("count(*)").
				Where(types.JSONQuery("p.meta").Operation(types.OperatorEquals, g.values[0], key)).
				Where(joinCondition)
			db = db.Where("(?) "+countOp, subSelect)
		} else {
			subSelect := originalDB.
				Table("groups p").
				Select("count(*)")
			orDB := originalDB.Session(&gorm.Session{NewDB: true})
			for i, val := range g.values {
				if i == 0 {
					orDB = orDB.Where(types.JSONQuery("p.meta").Operation(types.OperatorEquals, val, key))
				} else {
					orDB = orDB.Or(types.JSONQuery("p.meta").Operation(types.OperatorEquals, val, key))
				}
			}
			subSelect = subSelect.Where(orDB).Where(joinCondition)
			db = db.Where("(?) "+countOp, subSelect)
		}
	}

	// Apply non-grouped entries
	for _, e := range nonGrouped {
		subSelect := originalDB.
			Table("groups p").
			Select("count(*)").
			Where(types.JSONQuery("p.meta").Operation(getOperationType(e.Operation), e.Value, e.Key)).
			Where(joinCondition)
		db = db.Where("(?) "+countOp, subSelect)
	}

	return db
}

// ApplySortColumns validates and applies multiple ORDER BY clauses.
// tablePrefix should be "tablename." for joined queries, or empty string for simple queries.
// defaultSort is applied as the final tiebreaker sort (e.g., "created_at desc").
func ApplySortColumns(db *gorm.DB, sortBy []string, tablePrefix, defaultSort string) *gorm.DB {
	return applySortColumns(db, sortBy, tablePrefix, defaultSort, nil)
}

// applySortColumns is ApplySortColumns with an optional rewrite of a plain
// column's ORDER BY expression: rewrite receives the unprefixed column and
// returns the full expression to use (the direction is appended after it) and
// true, or false to keep the prefixed column.
func applySortColumns(db *gorm.DB, sortBy []string, tablePrefix, defaultSort string, rewrite func(col string) (string, bool)) *gorm.DB {
	isSQLite := db.Config.Dialector.Name() == "sqlite"

	for _, sort := range sortBy {
		sort = strings.TrimSpace(sort)
		if !ValidateSortColumn(sort) {
			continue
		}

		if strings.HasPrefix(sort, "meta") {
			// Meta sort: preserve the JSON scalar type so schema-defined numbers
			// are ordered numerically rather than lexicographically.
			if isSQLite {
				sort = convertMetaSortForSQLite(sort, tablePrefix)
			} else {
				sort = convertMetaSortForPostgres(sort, tablePrefix)
			}
			db = db.Order(sort)
		} else if tablePrefix != "" {
			// Regular column: add table prefix. SortColumnMatcher accepts any
			// whitespace before the direction, so split on any whitespace: a
			// tab must not hide the column from rewrite.
			parts := strings.Fields(sort)
			prefixedSort := tablePrefix + parts[0]
			if rewrite != nil {
				if expr, ok := rewrite(parts[0]); ok {
					prefixedSort = expr
				}
			}
			if len(parts) > 1 {
				prefixedSort += " " + parts[1]
			}
			db = db.Order(prefixedSort)
		} else {
			db = db.Order(sort)
		}
	}

	// Apply default sort as final tiebreaker
	if defaultSort != "" {
		db = db.Order(defaultSort)
	}

	return db
}
