package fts

import (
	"database/sql"
	"strings"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func setupTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=private"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open test db: %v", err)
	}
	db.Exec("CREATE TABLE items (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT, description TEXT)")
	return db
}

func TestFuzzyFallbackUnderscoreNotWildcard(t *testing.T) {
	fts := NewSQLiteFTS()

	t.Run("short term underscore treated as literal", func(t *testing.T) {
		db := setupTestDB(t)
		// "ax" does NOT contain the literal substring "_x"
		db.Exec("INSERT INTO items (name) VALUES ('ax')")
		// "b_x" DOES contain the literal substring "_x"
		db.Exec("INSERT INTO items (name) VALUES ('b_x')")

		var names []string
		fts.fuzzyFallback(db.Table("items"), "items", "_x").
			Pluck("name", &names)

		// Bug: "_x" in LIKE becomes a single-char wildcard, so "%_x%" matches "ax"
		// Expected: only "b_x" matches because it contains the literal substring "_x"
		if len(names) != 1 {
			t.Errorf("expected 1 match for literal '_x', got %d: %v", len(names), names)
		} else if names[0] != "b_x" {
			t.Errorf("expected match 'b_x', got %q", names[0])
		}
	})

	t.Run("long term exact match does not wildcard underscore", func(t *testing.T) {
		db := setupTestDB(t)
		db.Exec("INSERT INTO items (name) VALUES ('config_v2')")
		db.Exec("INSERT INTO items (name) VALUES ('configXv2')")
		db.Exec("INSERT INTO items (name) VALUES ('totally_unrelated')")

		var names []string
		fts.fuzzyFallback(db.Table("items"), "items", "config_v2").
			Pluck("name", &names)

		// "configXv2" may match through intentional fuzzy patterns (replacing
		// position 6 with _), and that's fine. But it must NOT match through
		// the exact substring clause treating the literal _ as a wildcard.
		//
		// "totally_unrelated" should never match — it has no resemblance.
		for _, n := range names {
			if n == "totally_unrelated" {
				t.Errorf("'totally_unrelated' should not match fuzzy search for 'config_v2'")
			}
		}

		// More directly: test that a name matching ONLY because of unescaped _
		// in the exact clause doesn't appear.
		// "configXv2" differs from "config_v2" at position 6 only, so a correct
		// fuzzy search SHOULD match it via the intentional wildcard at position 6.
		// But let's verify with a case where extra _ wildcards cause bad matches.
		db2 := setupTestDB(t)
		db2.Exec("INSERT INTO items (name) VALUES ('a_b_c')")
		db2.Exec("INSERT INTO items (name) VALUES ('aXbYc')") // matches only if both _'s are wildcards
		db2.Exec("INSERT INTO items (name) VALUES ('apple')") // 5 chars, but no resemblance

		var names2 []string
		fts.fuzzyFallback(db2.Table("items"), "items", "a_b_c").
			Pluck("name", &names2)

		// "apple" should never match a fuzzy search for "a_b_c"
		for _, n := range names2 {
			if n == "apple" {
				t.Errorf("'apple' should not match fuzzy search for 'a_b_c'")
			}
		}
	})
}

func TestFuzzyFallbackSearchesDescriptionAndOriginalName(t *testing.T) {
	ftsProvider := NewSQLiteFTS()

	t.Run("matches description on generic table", func(t *testing.T) {
		db := setupTestDB(t)
		// Insert a row where name does not match but description does
		db.Exec("INSERT INTO items (name, description) VALUES ('alpha', 'fuzzy target here')")
		db.Exec("INSERT INTO items (name, description) VALUES ('beta', 'nothing relevant')")

		var names []string
		ftsProvider.fuzzyFallback(db.Table("items"), "items", "target").
			Pluck("name", &names)

		found := false
		for _, n := range names {
			if n == "alpha" {
				found = true
			}
		}
		if !found {
			t.Errorf("expected 'alpha' to match via description, got: %v", names)
		}
	})

	t.Run("matches original_name on resources table", func(t *testing.T) {
		db := setupTestDBResources(t)
		db.Exec("INSERT INTO resources (name, description, original_name) VALUES ('renamed', 'some desc', 'original_fuzzy_file.txt')")
		db.Exec("INSERT INTO resources (name, description, original_name) VALUES ('other', 'other desc', 'unrelated.txt')")

		var names []string
		ftsProvider.fuzzyFallback(db.Table("resources"), "resources", "original_fuzzy").
			Pluck("name", &names)

		found := false
		for _, n := range names {
			if n == "renamed" {
				found = true
			}
		}
		if !found {
			t.Errorf("expected 'renamed' to match via original_name, got: %v", names)
		}
	})

	t.Run("short term searches description", func(t *testing.T) {
		db := setupTestDB(t)
		db.Exec("INSERT INTO items (name, description) VALUES ('foo', 'ab match')")
		db.Exec("INSERT INTO items (name, description) VALUES ('bar', 'no luck')")

		var names []string
		ftsProvider.fuzzyFallback(db.Table("items"), "items", "ab").
			Pluck("name", &names)

		found := false
		for _, n := range names {
			if n == "foo" {
				found = true
			}
		}
		if !found {
			t.Errorf("expected 'foo' to match via description for short term 'ab', got: %v", names)
		}
	})
}

func setupTestDBResources(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=private"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open test db: %v", err)
	}
	db.Exec("CREATE TABLE resources (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT, description TEXT, original_name TEXT)")
	return db
}

// Every search the parser accepts must reach FTS5 as a valid MATCH expression.
// A bareword grammar error (a dot, AND, a lone NOT) used to surface as a
// database error once search stopped swallowing per-type failures.
func TestSQLiteMatchExpressionIsAlwaysValid(t *testing.T) {
	provider := NewSQLiteFTS()
	db := setupTestDB(t)
	if err := db.Exec(`CREATE VIRTUAL TABLE items_fts USING fts5(name, description, content='items', content_rowid='id')`).Error; err != nil {
		t.Skipf("fts5 unavailable: %v", err)
	}
	names := []string{
		"Roll.txt", "Rock and Roll", "Rock", "NOT here", "NEAR miss", "Quote \"x\" y",
		"paren (a) b", "colon c1 d1", "wild star", "two-part name", "OR gate",
	}
	for _, n := range names {
		if err := db.Exec("INSERT INTO items (name, description) VALUES (?, '')", n).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Exec(`INSERT INTO items_fts(items_fts) VALUES('rebuild')`).Error; err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		input string
		want  string // a name that must be among the hits; "" means only "no error"
	}{
		{"Roll.txt", "Roll.txt"},
		{"roll.txt*", "Roll.txt"},
		{"=Roll.txt", "Roll.txt"},
		{"Rock AND Roll", "Rock and Roll"},
		{"Rock OR Roll", ""},
		{"NOT here", "NOT here"},
		{"NOT", "NOT here"},
		{"AND", "Rock and Roll"},
		{"NEAR miss", "NEAR miss"},
		{"NEAR", "NEAR miss"},
		{"OR gate", "OR gate"},
		{`"Quote "x" y"`, "Quote \"x\" y"},
		{`Quote "x" y`, "Quote \"x\" y"},
		{"paren (a) b", "paren (a) b"},
		{"(paren", "paren (a) b"},
		{"star* wild", ""},
		{"wild*", "wild star"},
		{"colon: c1", "colon c1 d1"},
		{"name:two", ""},
		{"c1:d1", ""},
		{"two-part", "two-part name"},
		{"-two", "two-part name"},
		{"two-", "two-part name"},
		{"it's", ""},
		{"..", ""},
		{"_", ""},
	}
	for _, tc := range cases {
		t.Run(tc.input, func(t *testing.T) {
			parsed := ParseSearchQuery(tc.input)
			var got []string
			err := db.Table("items").
				Scopes(provider.BuildSearchScope("items", parsed, false)).Pluck("items.name", &got).Error
			if err != nil {
				t.Fatalf("unrestricted scope: %v", err)
			}
			var gotRestricted []string
			err = db.Table("items").
				Scopes(provider.BuildSearchScope("items", parsed, true)).Pluck("items.name", &gotRestricted).Error
			if err != nil {
				t.Fatalf("restricted scope: %v", err)
			}
			expr, args := provider.GetRankExpr("items", nil, parsed)
			if expr != "0" {
				var rank []sql.NullFloat64
				if err := db.Table("items").Select(expr+" AS rank", args...).Pluck("rank", &rank).Error; err != nil {
					t.Fatalf("rank expression: %v", err)
				}
			}
			if tc.want == "" {
				return
			}
			for _, g := range [][]string{got, gotRestricted} {
				found := false
				for _, n := range g {
					found = found || n == tc.want
				}
				if !found {
					t.Errorf("hits %q do not include %q", g, tc.want)
				}
			}
		})
	}
}

func TestFtsMatchExpr(t *testing.T) {
	for _, tc := range []struct {
		term   string
		prefix bool
		want   string
	}{
		{"Rock AND Roll", false, `"Rock" "AND" "Roll"`},
		{"Roll.txt", true, `"Roll.txt"*`},
		{`a"b`, false, `"a""b"`},
		{"", false, ""},
	} {
		if got := ftsMatchExpr(tc.term, tc.prefix); got != tc.want {
			t.Errorf("ftsMatchExpr(%q, %v) = %q, want %q", tc.term, tc.prefix, got, tc.want)
		}
	}
}

// A long fuzzy term must not build a predicate past SQLite's expression-depth
// limit: one OR branch per rune per column used to fail the statement, and the
// search now reports a failed statement instead of showing no results.
func TestFuzzyFallbackLongTermStaysAValidStatement(t *testing.T) {
	db := setupTestDB(t)
	long := strings.Repeat("abcdefghij", 100)
	db.Exec("INSERT INTO items (name, description) VALUES (?, '')", "x"+long+"y")
	db.Exec("INSERT INTO items (name, description) VALUES ('other', '')")
	ftsProvider := &SQLiteFTS{}
	var names []string
	if err := ftsProvider.fuzzyFallback(db.Table("items"), "items", long).Pluck("name", &names).Error; err != nil {
		t.Fatalf("fuzzy search with a %d-rune term failed: %v", len(long), err)
	}
	if len(names) != 1 || names[0] != "x"+long+"y" {
		t.Fatalf("fuzzy search with a long term = %v, want the row containing it", names)
	}
}
