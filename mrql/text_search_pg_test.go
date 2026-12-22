//go:build postgres

package mrql

import (
	"fmt"
	"strings"
	"testing"

	"gorm.io/gorm"
)

// setupTextSearchPG adds the search_vector column fts/ generates.
func setupTextSearchPG(t *testing.T) *gorm.DB {
	t.Helper()
	db := setupPostgresTestDB(t)
	seedTextSearch(t, db)
	if err := db.Exec(`ALTER TABLE resources ADD COLUMN search_vector tsvector GENERATED ALWAYS AS (
		setweight(to_tsvector('english', coalesce(name,'')), 'A') ||
		setweight(to_tsvector('english', coalesce(description,'')), 'C') ||
		setweight(to_tsvector('english', coalesce(original_name,'')), 'B')) STORED`).Error; err != nil {
		t.Fatalf("add search_vector: %v", err)
	}
	return db
}

func TestPG_TextSearchWords(t *testing.T) {
	db := setupTextSearchPG(t)
	runTextSearchCases(t, db, textSearchCases)
	runTextSearchCases(t, db, textSearchIndexCases)
	runTextSearchCases(t, db, []textSearchCase{
		{"über", "uber"},
		{"ÜBER", "uber"},
		// Accents count.
		{"uber", ""},
		// Whole words are stemmed, and a star finds what the word alone finds.
		{"invoices", "invoice photo"},
		{"invoices*", "invoice photo"},
		// English drops "the" and "not": beside other words they ask nothing.
		{"the invoice", "invoice photo"},
		{"the invoi*", "invoice photo"},
		{"the", ""},
		{"(invoice)", "invoice photo"},
		// A file name is one word, so its start needs a star.
		{"report", ""},
		{"report*", "report"},
	})
	if got := textSearchKeys(t, db, `TEXT ~ " "`); got != allTextSearchKeys() {
		t.Errorf("an empty text = %q, want every row", got)
	}
}

func TestPG_TextSearchWithoutIndex(t *testing.T) {
	db := setupPostgresTestDB(t)
	seedTextSearch(t, db)
	runTextSearchFallbackCases(t, db)
}

func TestPG_TextSearchHostile(t *testing.T) {
	runTextSearchHostileCases(t, setupTextSearchPG(t))
}

// The rank's inlined words stay quoted where a backslash is an escape in a plain
// literal too. The database is its own, since a connection reuses statements it
// prepared before the setting changed.
func TestPG_TextSearchHostileEscapeStrings(t *testing.T) {
	db := setupTextSearchPG(t)
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL standard_conforming_strings = off").Error; err != nil {
			return err
		}
		for _, text := range []string{`o'brien\\`, `o\\'brien`, `o\\'brien;DROP`, `o'br* \\bye*`, `o\\'br*`} {
			var names []string
			q := parseAndTranslate(t, `type = resource AND id > 200 AND TEXT ~ "`+text+`" ORDER BY RANK`, EntityResource, tx)
			if err := q.Pluck("name", &names).Error; err != nil {
				return fmt.Errorf("%s: %w", text, err)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestPG_TextSearchRank(t *testing.T) {
	db := setupTextSearchPG(t)
	runTextSearchRankCases(t, db)
	// The name weighs more than the description, for the start of a word too.
	for _, text := range []string{"invoice", "invoi*"} {
		if got := textSearchKeys(t, db, `TEXT ~ "`+text+`" ORDER BY RANK`); got != "invoice photo" {
			t.Errorf("rank of %q = %q, want the name first", text, got)
		}
	}
}

func TestPG_TextSearchManyWords(t *testing.T) {
	db := setupTextSearchPG(t)
	words := make([]string, MaxTextSearchWords)
	for i := range words {
		words[i] = "word" + strings.Repeat("x", i) + "*"
	}
	runTextSearchManyWords(t, db, `type = resource AND TEXT ~ "`+strings.Join(words, " ")+`" ORDER BY RANK`)
}
