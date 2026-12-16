//go:build fts5

package application_context

import (
	"testing"

	"mahresources/models"
	"mahresources/models/query_models"
)

// checkLargeScopeFTS runs the large-subtree search through FTS, which needs the
// fts5 build tag; without it the LIKE search above is the only search checked.
func checkLargeScopeFTS(t *testing.T, ctx *MahresourcesContext, s *MahresourcesContext, f *largeScopeFixture) {
	t.Helper()
	// The same search through FTS, whose MATCH statement carries the subtree
	// predicate beside the allow-list parameter. Operator-looking and dotted
	// terms must reach it as plain words.
	// The sqlite context does not migrate queries, which FTS setup indexes.
	if err := ctx.db.AutoMigrate(&models.Query{}); err != nil {
		t.Fatalf("migrate queries: %v", err)
	}
	if err := ctx.InitFTS(); err != nil {
		t.Fatalf("InitFTS: %v", err)
	}
	if !ctx.ftsAvailable() {
		t.Fatal("FTS is not available after InitFTS")
	}
	for _, term := range []string{"largescope", "largescopeinsidenote", "largescope AND largescopeinsidenote", "largescope.inside"} {
		ftsFound, err := s.GlobalSearch(&query_models.GlobalSearchQuery{Query: term, Types: []string{"note"}})
		if err != nil {
			t.Fatalf("FTS GlobalSearch(%q): %v", term, err)
		}
		for _, hit := range ftsFound.Results {
			if hit.ID == f.outNote.ID {
				t.Fatalf("FTS GlobalSearch(%q) returned the outside note", term)
			}
		}
		if term == "largescope" && (ftsFound.Total != 1 || ftsFound.Results[0].ID != f.inNote.ID) {
			t.Fatalf("FTS GlobalSearch = %+v, want the inside note only", ftsFound.Results)
		}
	}
}

// The FTS path propagates a genuine database failure too: with the index gone
// the MATCH statement errors, and that is not reported as "no results".
func TestGlobalSearchReportsAFailedFTSQuery(t *testing.T) {
	ctx := createTestContextWithPlugins(t, "")
	if err := ctx.db.AutoMigrate(&models.Query{}); err != nil {
		t.Fatalf("migrate queries: %v", err)
	}
	if err := ctx.db.Create(&models.Note{Name: "ftserrnote"}).Error; err != nil {
		t.Fatalf("create note: %v", err)
	}
	if err := ctx.InitFTS(); err != nil {
		t.Fatalf("InitFTS: %v", err)
	}
	q := &query_models.GlobalSearchQuery{Query: "ftserr", Types: []string{"note"}}
	if res, err := ctx.GlobalSearch(q); err != nil || res.Total != 1 {
		t.Fatalf("GlobalSearch before the failure = %+v, %v; want the note", res, err)
	}
	ctx.ClearSearchCache()
	if err := ctx.db.Exec("DROP TABLE notes_fts").Error; err != nil {
		t.Fatalf("drop notes_fts: %v", err)
	}
	if res, err := ctx.GlobalSearch(q); err == nil {
		t.Fatalf("GlobalSearch = %+v, nil error; want the failed FTS query's error", res)
	}
}

// Ordinary searches that look like FTS grammar must succeed and find the
// obvious row: filenames with dots, operator words, quotes, parentheses,
// asterisks, colons and hyphens. Runs on whichever engine the context uses.
func runGlobalSearchTreatsGrammarAsText(t *testing.T, ctx *MahresourcesContext) {
	t.Helper()
	if err := ctx.db.AutoMigrate(&models.Query{}); err != nil {
		t.Fatalf("migrate queries: %v", err)
	}
	cases := []struct{ name, query string }{
		{"Roll.txt", "Roll.txt"},
		{"Roll.txt", "=Roll.txt"},
		{"Rock and Roll or not near band", "Rock AND Roll"},
		{"Rock and Roll or not near band", "rock OR roll"},
		{"Rock and Roll or not near band", "NOT roll"},
		{"Rock and Roll or not near band", "NEAR roll"},
		{"Quoted \"phrase\" note", "\"phrase\""},
		{"Quoted \"phrase\" note", "Quoted \"phrase"},
		{"Paren (group) note", "(group)"},
		{"Paren (group) note", "Paren (group"},
		{"Wild star note", "sta*"},
		{"Wild star note", "wild * star"},
		{"Colon key: value note", "key: value"},
		{"Colon key: value note", "Colon:"},
		{"Hyphen-word note", "Hyphen-word"},
		{"Hyphen-word note", "-Hyphen"},
	}
	seen := map[string]bool{}
	for _, c := range cases {
		if !seen[c.name] {
			seen[c.name] = true
			if err := ctx.db.Create(&models.Note{Name: c.name}).Error; err != nil {
				t.Fatalf("create note %q: %v", c.name, err)
			}
		}
	}
	if err := ctx.InitFTS(); err != nil {
		t.Fatalf("InitFTS: %v", err)
	}
	for _, c := range cases {
		res, err := ctx.GlobalSearch(&query_models.GlobalSearchQuery{Query: c.query, Types: []string{"note"}})
		if err != nil {
			t.Errorf("GlobalSearch(%q): %v", c.query, err)
			continue
		}
		found := false
		for _, hit := range res.Results {
			found = found || hit.Name == c.name
		}
		if !found {
			t.Errorf("GlobalSearch(%q) = %d hits, none named %q", c.query, len(res.Results), c.name)
		}
	}
}

func TestGlobalSearchTreatsGrammarAsText(t *testing.T) {
	runGlobalSearchTreatsGrammarAsText(t, createTestContextWithPlugins(t, ""))
}
