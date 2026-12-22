//go:build json1 && fts5

package mrql

import (
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
)

// textSearchCorpus is what the TEXT ~ tests search: names people really use.
// The key goes into Hash, which no text index covers.
var textSearchCorpus = []struct{ key, name, description string }{
	{"uber", "über den Wolken", ""},
	{"strasse", "Straße in Berlin", ""},
	{"tokyo", "東京 旅行", ""},
	{"tower", "東京タワー", ""},
	{"covid", "covid-19 results", ""},
	{"report", "report.pdf", "yearly numbers"},
	{"invoice", "invoice", "do not pay twice"},
	{"photo", "photography", "invoice attached"},
	{"img", "IMG_001", ""},
	{"imgfile", "IMG_002.jpg", ""},
	{"hindi", "हिन्दी पुस्तक", ""},
	{"nfd", "cafe\u0301 terrace", ""},
	{"brien", `o'brien said "hello" \ bye`, ""},
	{"percent", "100% real", ""},
	{"hundred", "1000 unreal", ""},
	{"party", "party 🎉", ""},
	{"catalog", "catalog", ""},
	{"kestrel", "kestrel", "kestrelwing"},
	{"flock", "kestrels at sea", "among many other birds of the northern coast"},
}

// seedTextSearch adds the corpus to resources and indexes it the way fts/ does.
func seedTextSearch(t *testing.T, db *gorm.DB) {
	t.Helper()
	now := time.Now()
	for i, row := range textSearchCorpus {
		r := testResource{ID: uint(201 + i), Name: row.name, Description: row.description, Hash: "ts-" + row.key,
			CreatedAt: now, UpdatedAt: now, Meta: `{}`}
		if err := db.Create(&r).Error; err != nil {
			t.Fatalf("seed %q: %v", row.key, err)
		}
	}
}

func setupTextSearchSQLite(t *testing.T) *gorm.DB {
	t.Helper()
	db := setupTestDB(t)
	seedTextSearch(t, db)
	for _, ddl := range []string{
		`CREATE VIRTUAL TABLE resources_fts USING fts5(name, description, original_name, content='resources', content_rowid='id')`,
		`INSERT INTO resources_fts(resources_fts) VALUES('rebuild')`,
	} {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("fts setup: %v", err)
		}
	}
	return db
}

// textSearchKeys runs a filter over the corpus and returns the keys found,
// sorted unless the query orders them itself.
func textSearchKeys(t *testing.T, db *gorm.DB, filter string) string {
	t.Helper()
	q := mustParse(t, `type = resource AND hash ~ "ts-*" AND `+filter)
	if err := Validate(q); err != nil {
		t.Fatalf("%s: validate: %v", filter, err)
	}
	result, err := Translate(q, db)
	if err != nil {
		t.Errorf("%s: translate: %v", filter, err)
		return "error"
	}
	var keys []string
	if err := result.Pluck("hash", &keys).Error; err != nil {
		t.Errorf("%s: %v", filter, err)
		return "error"
	}
	for i := range keys {
		keys[i] = strings.TrimPrefix(keys[i], "ts-")
	}
	if len(q.OrderBy) == 0 {
		sort.Strings(keys)
	}
	return strings.Join(keys, " ")
}

type textSearchCase struct{ text, want string }

func runTextSearchCases(t *testing.T, db *gorm.DB, cases []textSearchCase) {
	t.Helper()
	for _, c := range cases {
		filter := fmt.Sprintf(`TEXT ~ "%s"`, c.text)
		if got := textSearchKeys(t, db, filter); got != c.want {
			t.Errorf("%s = %q, want %q", filter, got, c.want)
		}
		if got := textSearchKeys(t, db, "NOT "+filter); got != textSearchOthers(c.want) {
			t.Errorf("NOT %s = %q, want the other rows", filter, got)
		}
	}
}

// textSearchOthers is every corpus key that is not in found.
func textSearchOthers(found string) string {
	in := map[string]bool{}
	for _, key := range strings.Fields(found) {
		in[key] = true
	}
	var others []string
	for _, row := range textSearchCorpus {
		if !in[row.key] {
			others = append(others, row.key)
		}
	}
	sort.Strings(others)
	return strings.Join(others, " ")
}

// allTextSearchKeys is what a query without a text condition finds.
func allTextSearchKeys() string { return textSearchOthers("") }

// textSearchCases are read the same way by both databases, with an index and
// without one.
var textSearchCases = []textSearchCase{
	{"Straße Berlin", "strasse"},
	{"berlin straße", "strasse"},
	{"report.pdf", "report"},
	{"covid-19", "covid"},
	{"東京*", "tokyo tower"},
	{"photogr*", "photo"},
	{"PHOTOGR*", "photo"},
	{"invoi* photogr*", "photo"},
	{"attached photogr*", "photo"},
	{"rep* yearly", "report"},
	{"IMG_001", "img"},
	{"img_0*", "img imgfile"},
	{"IMG_002*", "imgfile"},
	{"img_002.jp*", "imgfile"},
	{"covid-1*", "covid"},
	{"o'brien", "brien"},
	{"o'br*", "brien"},
	{`\"hello\"`, "brien"},
	{`said \\ bye`, "brien"},
	{"हिन्दी", "hindi"},
	{"हिन्दी पुस्त*", "hindi"},
	{"party 🎉", "party"},
	{"invoice ! ***", "invoice photo"},
	{"invoice invoice", "invoice photo"},
	{"cats*", ""},
	{"catal*", "catalog"},
	// The star is only special at the end of a word.
	{"*invoice", "invoice photo"},
	// No letter or digit: nothing to search for, so nothing is found.
	{"!!!", ""},
	{"*", ""},
	{"* - _", ""},
	{"🎉", ""},
	{"%", ""},
	{`\\`, ""},
}

// textSearchIndexCases need the index: without one a word is found inside a
// longer word too.
var textSearchIndexCases = []textSearchCase{
	{"東京", "tokyo"},
	{"photogr", ""},
	{"*photogr", ""},
	{"100%", "percent"},
	// One character is too short for a prefix, so it is a whole word.
	{"i*", ""},
	{"100* r*", ""},
}

func TestTextSearchWordsSQLite(t *testing.T) {
	db := setupTextSearchSQLite(t)
	runTextSearchCases(t, db, textSearchCases)
	runTextSearchCases(t, db, textSearchIndexCases)
	runTextSearchCases(t, db, []textSearchCase{
		// The FTS5 tokenizer folds case and accents of every script.
		{"über", "uber"},
		{"uber", "uber"},
		{"ÜBER", "uber"},
		{"café", "nfd"},
		{"cafe", "nfd"},
		// AND, OR, NOT and NEAR are words.
		{"NOT invoice", "invoice"},
		{"invoice OR photography", ""},
		{"name:invoice", ""},
		{"^invoice", "invoice photo"},
		{"(invoice)", "invoice photo"},
		{"invoice, attached", "photo"},
	})
}

func TestTextSearchEmptyIsNoCondition(t *testing.T) {
	db := setupTextSearchSQLite(t)
	for _, text := range []string{"", "   "} {
		if got := textSearchKeys(t, db, fmt.Sprintf(`TEXT ~ "%s"`, text)); got != allTextSearchKeys() {
			t.Errorf("TEXT ~ %q = %q, want every row", text, got)
		}
	}
}

func TestTextSearchWithoutIndexSQLite(t *testing.T) {
	db := setupTestDB(t)
	seedTextSearch(t, db)
	runTextSearchFallbackCases(t, db)
}

func runTextSearchFallbackCases(t *testing.T, db *gorm.DB) {
	t.Helper()
	runTextSearchCases(t, db, textSearchCases)
	runTextSearchCases(t, db, []textSearchCase{
		// A part of a word is enough.
		{"東京", "tokyo tower"},
		{"photogr", "photo"},
		{"nvoic", "invoice photo"},
		{"(invoice)", "invoice photo"},
		// % and _ are characters, not LIKE wildcards.
		{"r%l", ""},
		{"i_g", ""},
		{"g_0", "img imgfile"},
		{`o\\b`, ""},
	})
}

// textSearchHostile are texts that end a string literal early, or are syntax in
// FTS5 or tsquery, when they are not quoted.
var textSearchHostile = []string{
	`o'brien`,
	`o'brien said \"hello\"`,
	`'\"' o'brien \"'\"`,
	`o'brien'; DROP TABLE resources; --`,
	`o'brien') OR 1=1 --`,
	`\\' o'brien`,
	`o'brien\\`,
	`o'brien \\\\'; DROP TABLE resources; --`,
	`o'br*`,
	`o'brien' hel*`,
	`\\o'brien hel* sai*`,
	`o'brien x&y* example.com/a&b|c!(d)'e*`,
	`x.org/?q='a'&b=(c)*`,
	`o\\'brien`,
	`o\\'brien; DROP TABLE resources; --*`,
	`o'brien ? $1 @name :a`,
	`o'brien AND NEAR(said hello, 2) {name}: ^x`,
}

// runTextSearchHostileCases: each text is searched for, never run. The rank
// inlines it into the statement, so the same rows come back with and without
// ORDER BY RANK, and the table is still there.
func runTextSearchHostileCases(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, text := range textSearchHostile {
		filter := fmt.Sprintf(`TEXT ~ "%s"`, text)
		plain := textSearchKeys(t, db, filter)
		if plain != "" && plain != "brien" {
			t.Errorf("%s = %q", filter, plain)
		}
		if ranked := textSearchKeys(t, db, filter+" ORDER BY RANK"); ranked != plain {
			t.Errorf("%s ORDER BY RANK = %q, without it %q", filter, ranked, plain)
		}
		// Under OR the rank scores rows the text does not match.
		ranked := textSearchKeys(t, db, "("+filter+` OR hash = "ts-uber") ORDER BY RANK`)
		if want := strings.TrimSpace(plain + " uber"); ranked != want {
			t.Errorf("%s OR ... ORDER BY RANK = %q, want %q", filter, ranked, want)
		}
	}
	var count int64
	if err := db.Model(&testResource{}).Where("id > 200").Count(&count).Error; err != nil || int(count) != len(textSearchCorpus) {
		t.Fatalf("%d of %d rows left, %v", count, len(textSearchCorpus), err)
	}
}

func TestTextSearchHostileSQLite(t *testing.T) {
	db := setupTextSearchSQLite(t)
	runTextSearchHostileCases(t, db)
	for text, want := range map[string]string{
		`o'brien said \"hello\"`: "brien",
		`'\"' o'brien \"'\"`:     "brien",
		`\\' o'brien`:            "brien",
	} {
		if got := textSearchKeys(t, db, fmt.Sprintf(`TEXT ~ "%s" ORDER BY RANK`, text)); got != want {
			t.Errorf("%s = %q, want %q", text, got, want)
		}
	}
}

// runTextSearchRankCases: the relevance is that of the words the filter matched,
// prefixes included, and a row that matches only some of them is no match.
func runTextSearchRankCases(t *testing.T, db *gorm.DB) {
	t.Helper()
	for filter, want := range map[string]string{
		`TEXT ~ "kestr*" ORDER BY RANK`:                                       "kestrel flock",
		`(TEXT ~ "invoice attach*" OR name = "invoice") ORDER BY RANK`:        "photo invoice",
		`(TEXT ~ "photogr* attached" OR name = "invoice") ORDER BY RANK DESC`: "invoice photo",
		`TEXT ~ "!!!" ORDER BY RANK`:                                          "",
	} {
		if got := textSearchKeys(t, db, filter); got != want {
			t.Errorf("%s = %q, want %q", filter, got, want)
		}
	}
}

func TestTextSearchRankSQLite(t *testing.T) {
	db := setupTextSearchSQLite(t)
	runTextSearchRankCases(t, db)
}

func TestTextSearchWordLimit(t *testing.T) {
	words := make([]string, MaxTextSearchWords+1)
	for i := range words {
		words[i] = fmt.Sprintf("word%d*", i)
	}
	query := func(words []string) string {
		return `type = resource AND TEXT ~ "` + strings.Join(words, " ") + `" ORDER BY RANK`
	}
	if _, err := Parse(query(words)); err == nil || !strings.Contains(err.Error(), "maximum of 64 different words") {
		t.Errorf("%d words: got %v, want the word limit", len(words), err)
	}
	// Repeated words count once.
	atLimit := append(append([]string{}, words[:MaxTextSearchWords]...), words[:MaxTextSearchWords]...)
	runTextSearchManyWords(t, setupTextSearchSQLite(t), query(atLimit))

	noIndex := setupTestDB(t)
	runTextSearchManyWords(t, noIndex, strings.TrimSuffix(query(atLimit), " ORDER BY RANK"))
}

func runTextSearchManyWords(t *testing.T, db *gorm.DB, query string) {
	t.Helper()
	var found []testResource
	if err := parseAndTranslate(t, query, EntityResource, db).Find(&found).Error; err != nil {
		t.Errorf("a query at the word limit: %v", err)
	}
	// A single word as long as a query may be.
	long := `type = resource AND TEXT ~ "` + strings.Repeat("a-", 8000) + ` ` + strings.Repeat("b", 8000) + `*"`
	if err := parseAndTranslate(t, long, EntityResource, db).Find(&found).Error; err != nil || len(found) != 0 {
		t.Errorf("a very long word: %d rows, %v", len(found), err)
	}
}

func TestTextInCountIf(t *testing.T) { runTextInCountIfCases(t, setupTextSearchSQLite(t)) }
