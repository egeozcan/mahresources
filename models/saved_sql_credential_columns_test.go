package models

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/jmoiron/sqlx"
)

const savedSQLTestShareToken = "0123456789abcdef0123456789abcdef"

// credentialColumnFixture adds to savedSQLFixture a notes table shaped like the
// app's (share_token with its unique index), with note 1 shared.
func credentialColumnFixture(t *testing.T) string {
	t.Helper()
	path := savedSQLFixture(t)
	writer, err := sqlx.Open(SQLiteDriverName, path)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	for _, statement := range []string{
		"CREATE TABLE notes (id INTEGER PRIMARY KEY, name TEXT, share_token TEXT, share_created_at DATETIME)",
		"CREATE UNIQUE INDEX idx_notes_share_token ON notes(share_token)",
		"CREATE INDEX idx_notes_name_token ON notes(name, share_token)",
		"INSERT INTO notes (id, name, share_token) VALUES (1, 'shared', '" + savedSQLTestShareToken + "'), (2, 'private', NULL)",
	} {
		if _, err := writer.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	return path
}

// savedSQLRows runs query and returns its rows, or the error.
func savedSQLRows(ro *sqlx.DB, query string) ([][]any, error) {
	rows, err := ro.Queryx(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out [][]any
	for rows.Next() {
		row, err := rows.SliceScan()
		if err != nil {
			return nil, err
		}
		for i, v := range row {
			if b, ok := v.([]byte); ok {
				row[i] = string(b)
			}
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// #153: notes is readable by saved SQL, but its share_token column is the
// share server's bearer credential. No saved query may read it: not directly,
// not through * or an aggregate, not as a predicate (an oracle for a guess),
// and not through the USING/NATURAL join columns the authorizer is not told
// about. A query either fails or answers the same whatever token it names, and
// the token never comes back.
func TestSavedSQLHandleNeverReadsShareToken(t *testing.T) {
	path := credentialColumnFixture(t)
	ro := openSavedSQLHandle(t, "file:"+path+"?mode=ro")

	guesses := []string{savedSQLTestShareToken, "ffffffffffffffffffffffffffffffff"}
	for _, tmpl := range []string{
		"SELECT * FROM notes",
		"SELECT share_token FROM notes",
		"SELECT notes.share_token FROM notes",
		"SELECT max(share_token), group_concat(share_token) FROM notes",
		"SELECT id FROM notes WHERE share_token = '%s'",
		"SELECT id FROM notes WHERE share_token >= '%s' ORDER BY id",
		"SELECT id FROM notes WHERE share_token IS NOT NULL",
		"SELECT id FROM notes ORDER BY share_token LIMIT 1",
		"SELECT id FROM notes INDEXED BY idx_notes_share_token WHERE share_token = '%s'",
		"SELECT share_token FROM (SELECT 1 AS share_token WHERE 0) FULL JOIN notes USING (share_token)",
		"SELECT share_token FROM (SELECT NULL AS share_token WHERE 0) RIGHT JOIN notes USING (share_token)",
		"SELECT * FROM (SELECT 1 AS share_token WHERE 0) NATURAL FULL JOIN notes",
		"SELECT count(*) FROM (SELECT '%s' AS share_token) NATURAL JOIN notes",
		"SELECT id FROM (SELECT '%s' AS share_token) JOIN notes USING (share_token)",
		"SELECT id FROM (SELECT '%s' AS share_token) JOIN notes INDEXED BY idx_notes_share_token USING (share_token)",
		"WITH t AS (SELECT share_token FROM (SELECT 1 AS share_token WHERE 0) FULL JOIN notes USING (share_token)) SELECT * FROM t",
		"SELECT (SELECT share_token FROM notes WHERE id = 1)",
	} {
		var first [][]any
		var firstErr error
		for i, guess := range guesses {
			query := tmpl
			if strings.Contains(tmpl, "%s") {
				query = fmt.Sprintf(tmpl, guess)
			}
			rows, err := savedSQLRows(ro, query)
			if err != nil && !strings.Contains(err.Error(), "not authorized") {
				t.Errorf("%q failed for the wrong reason: %v", query, err)
			}
			if s := fmt.Sprint(rows); strings.Contains(s, savedSQLTestShareToken) {
				t.Errorf("%q returned the share token: %s", query, s)
			}
			if i == 0 {
				first, firstErr = rows, err
			} else if (err == nil) != (firstErr == nil) || !reflect.DeepEqual(rows, first) {
				t.Errorf("%q answers depend on the guessed token: %v (%v) vs %v (%v)", tmpl, first, firstErr, rows, err)
			}
		}
	}

	// Positive controls: the rest of notes stays readable, * included, with
	// share_token read as NULL.
	rows, err := savedSQLRows(ro, "SELECT * FROM notes ORDER BY id")
	if err != nil || len(rows) != 2 || rows[0][1] != "shared" || rows[0][2] != nil {
		t.Fatalf("SELECT * FROM notes = %v, %v; want both notes with a NULL share_token", rows, err)
	}
	for _, query := range []string{
		"SELECT name FROM notes WHERE id = 1",
		// A forced index lookup that stops at the name prefix of (name,
		// share_token) never reads the credential column.
		"SELECT name FROM notes INDEXED BY idx_notes_name_token WHERE name = 'shared'",
		"SELECT name FROM notes WHERE name = 'shared' AND share_created_at IS NULL",
		"SELECT n.name FROM notes n JOIN resources r ON r.id = n.id",
	} {
		var name string
		if err := ro.Get(&name, query); err != nil || name != "shared" {
			t.Errorf("%q: name=%q err=%v", query, name, err)
		}
	}
}
