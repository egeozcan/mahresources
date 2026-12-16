package models

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// SavedSQLSchema is the PostgreSQL schema the server's tables live in, and the
// only one saved SQL may read from.
const SavedSQLSchema = "public"

// dangerousPredefinedRoles let a member read or write server files, run
// programs, read or write every table whatever its grants, see every session's
// queries and every setting, signal other backends, or run maintenance and
// subscriptions. A role a server version does not have simply never shows up
// among the memberships.
var dangerousPredefinedRoles = []string{
	"pg_read_server_files",
	"pg_write_server_files",
	"pg_execute_server_program",
	"pg_read_all_data",
	"pg_write_all_data",
	"pg_monitor",
	"pg_read_all_stats",
	"pg_read_all_settings",
	"pg_stat_scan_tables",
	"pg_signal_backend",
	"pg_maintain",
	"pg_checkpoint",
	"pg_create_subscription",
	"pg_use_reserved_connections",
}

// ReadOnlyRoleCheckError is what VerifyPostgresReadOnlyRole returns when the
// role behind the read-only handle can do more than saved SQL may. Failures
// names every check that failed, each with what was found.
type ReadOnlyRoleCheckError struct {
	Role     string
	Failures []string
}

func (e *ReadOnlyRoleCheckError) Error() string {
	role := e.Role
	if role == "" {
		role = "(unknown)"
	}
	return fmt.Sprintf("the DB_READONLY_DSN role %s is not restricted to the saved-SQL tables: %s; %s",
		role, strings.Join(e.Failures, "; "), e.fixHint())
}

// fixHint tells the operator how to repair the role: the generated script puts
// it back to exactly the grants the check accepts.
func (e *ReadOnlyRoleCheckError) fixHint() string {
	role := e.Role
	if role == "" || !postgresRoleName.MatchString(role) {
		role = "<role>"
	}
	return fmt.Sprintf("re-run `mahresources -print-readonly-role-sql=%s` and apply its output", role)
}

// maxListed caps how many tables or roles one failure names.
const maxListed = 10

func listNames(names []string) string {
	if len(names) <= maxListed {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:maxListed], ", "), len(names)-maxListed)
}

// VerifyPostgresReadOnlyRole checks, through the read-only handle itself, that
// the role it connects as can read the tables IsSavedSQLAllowedTable allows and
// nothing else. mainRole and mainDatabase are current_user and
// current_database() on the server's main connection. It returns nil, a
// *ReadOnlyRoleCheckError naming every check that failed, or the error that
// stopped it from checking.
//
// The role fails when it:
//   - is the main role, a member of it, or a member of any other non-predefined
//     role (a member can SET ROLE to it and use its grants);
//   - is a superuser or bypasses row-level security;
//   - is a member of a predefined role that reads or writes server files, runs
//     programs, reads or writes every table, monitors other sessions, reads
//     settings, signals backends, or runs maintenance, checkpoints or
//     subscriptions (dangerousPredefinedRoles);
//   - connects to a different database from the main connection;
//   - has CREATE on any schema;
//   - has INSERT, UPDATE, DELETE, TRUNCATE, REFERENCES or TRIGGER on any table,
//     view or sequence, or SELECT or USAGE on any sequence;
//   - can SELECT any column of a table, view or materialized view the allow-list
//     does not allow;
//   - can SELECT a credential column (IsCredentialColumn) of an allowed table;
//   - cannot SELECT some other column of an allowed table (a column a later
//     migration added after the role's column grants were made).
func VerifyPostgresReadOnlyRole(ctx context.Context, ro *sqlx.DB, mainRole, mainDatabase string) error {
	var self struct {
		Role      string `db:"role"`
		Database  string `db:"database"`
		Super     bool   `db:"rolsuper"`
		BypassRLS bool   `db:"rolbypassrls"`
	}
	if err := ro.GetContext(ctx, &self, `SELECT current_user AS role, current_database() AS database,
		r.rolsuper, r.rolbypassrls FROM pg_roles r WHERE r.rolname = current_user`); err != nil {
		return fmt.Errorf("connect to DB_READONLY_DSN to check its role: %w", err)
	}

	result := &ReadOnlyRoleCheckError{Role: self.Role}
	fail := func(format string, args ...any) {
		result.Failures = append(result.Failures, fmt.Sprintf(format, args...))
	}

	if self.Role == mainRole {
		fail("it is the main DB_DSN role")
	}
	if self.Super {
		fail("it is a superuser")
	}
	if self.BypassRLS {
		fail("it has BYPASSRLS")
	}
	if self.Database != mainDatabase {
		fail("it connects to database %q, not %q", self.Database, mainDatabase)
	}

	var memberOf []string
	if err := ro.SelectContext(ctx, &memberOf, `SELECT r.rolname FROM pg_roles r
		WHERE r.rolname <> current_user AND pg_has_role(current_user, r.oid, 'MEMBER')
		ORDER BY r.rolname`); err != nil {
		return fmt.Errorf("check the DB_READONLY_DSN role's memberships: %w", err)
	}
	var dangerous, other []string
	for _, role := range memberOf {
		switch {
		case role == mainRole:
			fail("it is a member of the main DB_DSN role %s", role)
		case isDangerousPredefinedRole(role):
			dangerous = append(dangerous, role)
		case strings.HasPrefix(role, "pg_"):
			// The other predefined roles (pg_database_owner, ...) grant
			// nothing saved SQL could use.
		default:
			other = append(other, role)
		}
	}
	if len(dangerous) > 0 {
		fail("it is a member of %s", listNames(dangerous))
	}
	if len(other) > 0 {
		fail("it is a member of role(s) %s, whose grants it can use", listNames(other))
	}

	var creatable []string
	if err := ro.SelectContext(ctx, &creatable, `SELECT n.nspname FROM pg_namespace n
		WHERE n.nspname <> 'information_schema' AND n.nspname NOT LIKE 'pg\_%'
		AND has_schema_privilege(n.oid, 'CREATE') ORDER BY n.nspname`); err != nil {
		return fmt.Errorf("check the DB_READONLY_DSN role's schema privileges: %w", err)
	}
	if len(creatable) > 0 {
		fail("it has CREATE on schema %s", listNames(creatable))
	}

	// Every relation outside the system schemas. Sequences answer only to
	// has_sequence_privilege; column-level grants only to has_any_column_privilege,
	// which has_table_privilege does not see.
	var relations []struct {
		Schema    string `db:"nspname"`
		Name      string `db:"relname"`
		Kind      string `db:"relkind"`
		CanRead   bool   `db:"can_read"`
		CanModify bool   `db:"can_modify"`
	}
	if err := ro.SelectContext(ctx, &relations, `SELECT n.nspname, c.relname, c.relkind::text AS relkind,
		CASE WHEN c.relkind = 'S' THEN has_sequence_privilege(c.oid, 'SELECT, USAGE')
		     ELSE has_any_column_privilege(c.oid, 'SELECT') END AS can_read,
		CASE WHEN c.relkind = 'S' THEN has_sequence_privilege(c.oid, 'UPDATE')
		     ELSE has_table_privilege(c.oid, 'INSERT, UPDATE, DELETE, TRUNCATE, REFERENCES, TRIGGER')
		          OR has_any_column_privilege(c.oid, 'INSERT, UPDATE, REFERENCES') END AS can_modify
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE c.relkind IN ('r', 'p', 'v', 'm', 'f', 'S')
		AND n.nspname <> 'information_schema' AND n.nspname NOT LIKE 'pg\_%'
		ORDER BY n.nspname, c.relname`); err != nil {
		return fmt.Errorf("check the DB_READONLY_DSN role's table privileges: %w", err)
	}
	var modifiable, readable []string
	for _, rel := range relations {
		name := rel.Schema + "." + rel.Name
		if rel.CanModify {
			modifiable = append(modifiable, name)
		}
		if !rel.CanRead {
			continue
		}
		allowed := rel.Kind != "S" && rel.Schema == SavedSQLSchema && IsSavedSQLAllowedTable(rel.Name) &&
			(rel.Kind == "r" || rel.Kind == "p")
		if !allowed {
			readable = append(readable, name)
		}
	}
	if len(modifiable) > 0 {
		fail("it can write to %s", listNames(modifiable))
	}

	// A table saved SQL may read can hold a credential in one column (#153).
	// The column-level check: has_any_column_privilege above passes a role
	// that can read only the rest of the table.
	var credentials []string
	for table, columns := range CredentialColumns() {
		for _, column := range columns {
			var readable bool
			if err := ro.GetContext(ctx, &readable, `SELECT coalesce(bool_or(has_column_privilege(c.oid, a.attnum, 'SELECT')), false)
				FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
				JOIN pg_attribute a ON a.attrelid = c.oid AND NOT a.attisdropped
				WHERE n.nspname = $1 AND c.relname = $2 AND a.attname = $3`, SavedSQLSchema, table, column); err != nil {
				return fmt.Errorf("check the DB_READONLY_DSN role's column privileges: %w", err)
			}
			if readable {
				credentials = append(credentials, SavedSQLSchema+"."+table+"."+column)
			}
		}
	}
	sort.Strings(credentials)
	for _, column := range credentials {
		fail("it can SELECT the credential column %s, which saved SQL may not read", column)
	}
	if len(readable) > 0 {
		fail("it can SELECT from %s, which saved SQL may not read", listNames(readable))
	}

	// The reverse: a column added to an allowed table after the role was
	// created (a migration) is not covered by a column-by-column grant, so
	// SELECT * on that table is refused. Credential columns are meant to be
	// unreadable and are skipped.
	var missing []string
	if err := ro.SelectContext(ctx, &missing, `SELECT c.relname || '.' || a.attname
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
		WHERE n.nspname = $1 AND c.relkind IN ('r', 'p') AND c.relname = ANY($2)
		AND NOT (c.relname || '.' || a.attname) = ANY($3)
		AND NOT has_column_privilege(c.oid, a.attnum, 'SELECT')
		ORDER BY c.relname, a.attname`, SavedSQLSchema, pq.Array(SavedSQLAllowedTables()), pq.Array(credentialColumnNames())); err != nil {
		return fmt.Errorf("check the DB_READONLY_DSN role can read every allowed column: %w", err)
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		fail("it cannot SELECT %s, which saved SQL may read (a column added since its grants were made)", listNames(missing))
	}

	if len(result.Failures) > 0 {
		return result
	}
	return nil
}

// credentialColumnNames lists every credential column as "table.column".
func credentialColumnNames() []string {
	var out []string
	for table, columns := range CredentialColumns() {
		for _, column := range columns {
			out = append(out, table+"."+column)
		}
	}
	sort.Strings(out)
	return out
}

func isDangerousPredefinedRole(role string) bool {
	for _, d := range dangerousPredefinedRoles {
		if role == d {
			return true
		}
	}
	return false
}

// IsReadOnlyRoleCheckFailure reports whether err is a verdict on the role (as
// opposed to a failure to check it).
func IsReadOnlyRoleCheckFailure(err error) bool {
	var check *ReadOnlyRoleCheckError
	return errors.As(err, &check)
}

var postgresRoleName = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

// PostgresReadOnlyRoleSQL returns the SQL that creates (or repairs) a role
// VerifyPostgresReadOnlyRole accepts: it may log in, may read the allowed
// tables, and may do nothing else. role must be a plain lower-case identifier.
func PostgresReadOnlyRoleSQL(role string) (string, error) {
	if !postgresRoleName.MatchString(role) {
		return "", fmt.Errorf("role name %q must be a lower-case identifier (letters, digits, underscores)", role)
	}
	quoted := `"` + role + `"`
	var b strings.Builder
	fmt.Fprintf(&b, `-- A read-only role for mahresources saved SQL queries (DB_READONLY_DSN).
--
-- Run this connected to the mahresources database as a superuser, after the
-- server has started at least once so that every table exists. CREATE ROLE and
-- the ALTER ROLE attributes below need a superuser (or at least CREATEROLE plus
-- the attributes being set), which the DB_DSN role normally is not. Running it
-- again is safe, and puts the role back to exactly these grants.
--
-- The server checks this role at startup and again at most a minute before a
-- saved query runs. With -auth, saved SQL is refused until the check passes.

DO $$
BEGIN
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = '%[1]s') THEN
    CREATE ROLE %[2]s LOGIN;
  END IF;
END
$$;
ALTER ROLE %[2]s LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;

REVOKE ALL ON ALL TABLES IN SCHEMA %[3]s FROM %[2]s;
REVOKE ALL ON ALL SEQUENCES IN SCHEMA %[3]s FROM %[2]s;
REVOKE CREATE ON SCHEMA %[3]s FROM %[2]s;
GRANT USAGE ON SCHEMA %[3]s TO %[2]s;

`, role, quoted, SavedSQLSchema)
	credentials := CredentialColumns()
	for _, table := range SavedSQLAllowedTables() {
		if len(credentials[table]) == 0 {
			fmt.Fprintf(&b, "GRANT SELECT ON %s.%q TO %s;\n", SavedSQLSchema, table, quoted)
		}
	}
	for _, table := range SavedSQLAllowedTables() {
		columns := credentials[table]
		if len(columns) == 0 {
			continue
		}
		quotedColumns := make([]string, len(columns))
		for i, column := range columns {
			quotedColumns[i] = "'" + column + "'"
		}
		// Every column but the credential ones, read from the live schema.
		fmt.Fprintf(&b, `DO $$
DECLARE cols text;
BEGIN
  SELECT string_agg(quote_ident(column_name), ', ' ORDER BY ordinal_position) INTO cols
  FROM information_schema.columns
  WHERE table_schema = '%[1]s' AND table_name = '%[2]s' AND column_name NOT IN (%[3]s);
  EXECUTE format('GRANT SELECT (%%s) ON %[1]s.%[4]q TO %%I', cols, '%[5]s');
END
$$;
`, SavedSQLSchema, table, strings.Join(quotedColumns, ", "), table, role)
	}
	fmt.Fprintf(&b, `
-- Tables created later get no grant, so they stay unreadable; no ALTER DEFAULT
-- PRIVILEGES is needed. A table with a credential column (notes.share_token,
-- the share server's bearer credential) is granted column by column without
-- it, so SELECT * from it is refused; a column added to it later is unreadable
-- until this script runs again.
--
-- Set the role's password, then point DB_READONLY_DSN at it:
--   \password %[1]s
--
-- The check also fails when the role can create objects in a schema. PostgreSQL
-- 14 and older grant CREATE on schema public to PUBLIC; if the server reports
-- that, grant CREATE to the DB_DSN role explicitly and revoke it from PUBLIC:
--   GRANT CREATE ON SCHEMA public TO <db_dsn_role>;
--   REVOKE CREATE ON SCHEMA public FROM PUBLIC;
-- It fails too when the role is a member of another role; revoke that
-- membership (REVOKE <other_role> FROM %[1]s).
`, role)
	return b.String(), nil
}
