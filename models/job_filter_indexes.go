package models

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"mahresources/constants"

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

// ensurePlannedIndexes is EnsureJobFilterIndexes for any set of planned
// indexes; each set takes its own advisory lock.
func ensurePlannedIndexes(db *gorm.DB, what string, lockKey int64, indexes []plannedIndex) error {
	switch db.Dialector.Name() {
	case "postgres":
		return db.Connection(func(conn *gorm.DB) error {
			conn = conn.Session(&gorm.Session{})
			if err := pollAdvisoryLock(conn, lockKey); err != nil {
				return fmt.Errorf("lock %s: %w", what, err)
			}
			defer conn.Exec("SELECT pg_advisory_unlock(?)", lockKey)
			for _, index := range indexes {
				if err := ensurePostgresPlannedIndex(conn, index); err != nil {
					return err
				}
			}
			return nil
		})
	default:
		for _, index := range indexes {
			var table []string
			if err := db.Raw("SELECT tbl_name FROM sqlite_master WHERE type = 'index' AND name = ?", index.name).Scan(&table).Error; err != nil {
				return fmt.Errorf("inspect %s: %w", index.name, err)
			}
			if index.isExpression() {
				var sqls []string
				if err := db.Raw("SELECT sql FROM sqlite_master WHERE type = 'index' AND name = ?", index.name).Scan(&sqls).Error; err != nil {
					return fmt.Errorf("inspect %s: %w", index.name, err)
				}
				if len(table) == 1 && table[0] == index.table && len(sqls) == 1 && index.definitionMatches(sqls[0]) {
					continue
				}
				if err := db.Exec("DROP INDEX IF EXISTS " + index.name).Error; err != nil {
					return fmt.Errorf("drop %s: %w", index.name, err)
				}
				if err := db.Exec(fmt.Sprintf("CREATE INDEX IF NOT EXISTS %s ON %s (%s)", index.name, index.table, index.columns)).Error; err != nil {
					return fmt.Errorf("create %s: %w", index.name, err)
				}
				continue
			}
			var columns []string
			if err := db.Raw("SELECT name FROM pragma_index_info(?) ORDER BY seqno", index.name).Scan(&columns).Error; err != nil {
				return fmt.Errorf("inspect %s: %w", index.name, err)
			}
			// A unique or partial index on the right columns is not the index
			// either, as the PostgreSQL check below also refuses: a partial one
			// serves only the rows its WHERE admits.
			var plain []bool
			if len(table) == 1 {
				if err := db.Raw(`SELECT "unique" = 0 AND partial = 0 FROM pragma_index_list(?) WHERE name = ?`, table[0], index.name).Scan(&plain).Error; err != nil {
					return fmt.Errorf("inspect %s: %w", index.name, err)
				}
			}
			if len(table) == 1 && table[0] == index.table && strings.Join(columns, ", ") == index.columns && len(plain) == 1 && plain[0] {
				continue
			}
			// Missing, or under the name on another table, other columns, or with a
			// UNIQUE or a WHERE.
			if err := db.Exec("DROP INDEX IF EXISTS " + index.name).Error; err != nil {
				return fmt.Errorf("drop %s: %w", index.name, err)
			}
			statement := fmt.Sprintf("CREATE INDEX %s ON %s (%s)", index.name, index.table, index.columns)
			if err := db.Exec(statement).Error; err != nil {
				return fmt.Errorf("create %s: %w", index.name, err)
			}
		}
		return nil
	}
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
//   - idx_resources_name (SQLite) / idx_resources_name_prefix (PostgreSQL)
//     covers prefix searches (?NamePrefix=/foo/bar/). SQLite's plain BINARY
//     B-tree on name serves `name >= ? AND name < ?` directly (and matches
//     GORM's idx_resources_name tag when AutoMigrate already created it). On
//     PostgreSQL a plain B-tree uses the database's default collation (often
//     en_US.UTF-8), which cannot serve bytewise prefix ranges (`~>=~` / `~<~`)
//     or `LIKE 'prefix%'`; `name text_pattern_ops` covers both in every locale.
var resourceListIndexes = []plannedIndex{
	{"idx_resources_owner_created", "resources", "owner_id, created_at"},
	{"idx_resources_adjacent_created", "resources", "owner_id, resource_category_id, created_at, id"},
	// The arrivals walk of the Reduction drift count seeks a (created_at, id) cursor.
	{"idx_resources_created_at_id", "resources", "created_at, id"},
}

var (
	resourceNamePrefixIndexSQLite   = plannedIndex{"idx_resources_name", "resources", "name"}
	resourceNamePrefixIndexPostgres = plannedIndex{"idx_resources_name_prefix", "resources", "name text_pattern_ops"}
)

func resourceListIndexesFor(dialect string) []plannedIndex {
	out := make([]plannedIndex, 0, len(resourceListIndexes)+1)
	out = append(out, resourceListIndexes...)
	if dialect == "postgres" {
		out = append(out, resourceNamePrefixIndexPostgres)
	} else {
		out = append(out, resourceNamePrefixIndexSQLite)
	}
	return out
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
	return ensurePlannedIndexes(db, "resource list indexes", resourceListIndexLockKey, resourceListIndexesFor(db.Dialector.Name()))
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

func ensurePostgresPlannedIndex(conn *gorm.DB, index plannedIndex) error {
	var found []struct {
		Valid     bool
		Def       string
		Qualified string
	}
	// Looked up in the table's own schema, where CREATE INDEX puts it, which
	// current_schema() need not be: a search_path can name an existing schema
	// ahead of the one holding the tables. For the same reason a repair drops
	// it by its schema-qualified name: unqualified, the DROP would resolve
	// through search_path to a same-named index in another schema.
	if err := conn.Raw(`SELECT i.indisvalid AS valid, pg_get_indexdef(i.indexrelid) AS def,
		format('%I.%I', n.nspname, c.relname) AS qualified FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_index i ON i.indexrelid = c.oid
		JOIN pg_class t ON t.oid = ?::regclass
		WHERE c.relname = ? AND c.relnamespace = t.relnamespace`, index.table, index.name).Scan(&found).Error; err != nil {
		return fmt.Errorf("inspect %s: %w", index.name, err)
	}
	// The expected shape is a plain btree on the table over exactly these
	// columns; pg_get_indexdef spells it "... ON <schema>.<table> USING btree
	// (<columns>)".
	shape := fmt.Sprintf(" USING btree (%s)", index.columns)
	if len(found) == 1 && found[0].Valid && !strings.HasPrefix(found[0].Def, "CREATE UNIQUE") &&
		(index.isExpression() && index.definitionMatches(found[0].Def) || !index.isExpression() && strings.HasSuffix(found[0].Def, shape)) &&
		strings.Contains(found[0].Def, "."+index.table+" USING") {
		return nil
	}
	if len(found) == 1 {
		// Invalid — left behind by a concurrent build that failed, and this
		// server holds the lock, so nothing else is building it — or valid on
		// other columns, which is not the index the filters are planned around.
		if err := conn.Exec("DROP INDEX CONCURRENTLY IF EXISTS " + found[0].Qualified).Error; err != nil {
			return fmt.Errorf("drop %s: %w", index.name, err)
		}
	}
	statement := fmt.Sprintf("CREATE INDEX CONCURRENTLY IF NOT EXISTS %s ON %s (%s)", index.name, index.table, index.columns)
	if err := conn.Exec(statement).Error; err != nil {
		return fmt.Errorf("create %s: %w", index.name, err)
	}
	return nil
}
