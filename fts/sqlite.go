package fts

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"
)

// SQLiteFTS implements FTSProvider for SQLite using FTS5 virtual tables
type SQLiteFTS struct{}

// NewSQLiteFTS creates a new SQLite FTS provider
func NewSQLiteFTS() *SQLiteFTS {
	return &SQLiteFTS{}
}

// Setup creates FTS5 tables and triggers for all configured entities
func (s *SQLiteFTS) Setup(db *gorm.DB) error {
	for entityType, config := range EntityConfigs {
		if err := s.setupTable(db, config); err != nil {
			return fmt.Errorf("failed to setup FTS for %s: %w", entityType, err)
		}
	}
	return nil
}

func (s *SQLiteFTS) setupTable(db *gorm.DB, config EntityFTSConfig) error {
	ftsTableName := config.TableName + "_fts"
	columns := strings.Join(config.Columns, ", ")

	// Check if FTS table already exists
	var count int
	db.Raw("SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?", ftsTableName).Scan(&count)

	if count == 0 {
		// Create FTS5 virtual table with external content
		createSQL := fmt.Sprintf(`
			CREATE VIRTUAL TABLE %s USING fts5(
				%s,
				content='%s',
				content_rowid='id'
			)`,
			ftsTableName, columns, config.TableName,
		)
		if err := db.Exec(createSQL).Error; err != nil {
			return fmt.Errorf("failed to create FTS table %s: %w", ftsTableName, err)
		}
	}

	// Always ensure triggers exist (idempotent via IF NOT EXISTS)
	if err := s.createTriggers(db, config); err != nil {
		return err
	}

	// Rebuild FTS index from source table to ensure it's in sync.
	// FTS5 'rebuild' re-reads all rows from the external content table.
	rebuildSQL := fmt.Sprintf("INSERT INTO %s(%s) VALUES('rebuild')", ftsTableName, ftsTableName)
	if err := db.Exec(rebuildSQL).Error; err != nil {
		return fmt.Errorf("failed to rebuild FTS table %s: %w", ftsTableName, err)
	}

	return nil
}

func (s *SQLiteFTS) createTriggers(db *gorm.DB, config EntityFTSConfig) error {
	ftsTableName := config.TableName + "_fts"
	columns := strings.Join(config.Columns, ", ")
	newColumns := s.buildPrefixedColumns(config.Columns, "new")
	oldColumns := s.buildPrefixedColumns(config.Columns, "old")

	// INSERT trigger
	insertTrigger := fmt.Sprintf(`
		CREATE TRIGGER IF NOT EXISTS %s_ai AFTER INSERT ON %s BEGIN
			INSERT INTO %s(rowid, %s) VALUES (new.id, %s);
		END`,
		config.TableName, config.TableName,
		ftsTableName, columns, newColumns,
	)
	if err := db.Exec(insertTrigger).Error; err != nil {
		return fmt.Errorf("failed to create insert trigger for %s: %w", config.TableName, err)
	}

	// DELETE trigger
	deleteTrigger := fmt.Sprintf(`
		CREATE TRIGGER IF NOT EXISTS %s_ad AFTER DELETE ON %s BEGIN
			INSERT INTO %s(%s, rowid, %s) VALUES('delete', old.id, %s);
		END`,
		config.TableName, config.TableName,
		ftsTableName, ftsTableName, columns, oldColumns,
	)
	if err := db.Exec(deleteTrigger).Error; err != nil {
		return fmt.Errorf("failed to create delete trigger for %s: %w", config.TableName, err)
	}

	// UPDATE trigger
	updateTrigger := fmt.Sprintf(`
		CREATE TRIGGER IF NOT EXISTS %s_au AFTER UPDATE ON %s BEGIN
			INSERT INTO %s(%s, rowid, %s) VALUES('delete', old.id, %s);
			INSERT INTO %s(rowid, %s) VALUES (new.id, %s);
		END`,
		config.TableName, config.TableName,
		ftsTableName, ftsTableName, columns, oldColumns,
		ftsTableName, columns, newColumns,
	)
	if err := db.Exec(updateTrigger).Error; err != nil {
		return fmt.Errorf("failed to create update trigger for %s: %w", config.TableName, err)
	}

	return nil
}

func (s *SQLiteFTS) buildPrefixedColumns(columns []string, prefix string) string {
	var result []string
	for _, col := range columns {
		result = append(result, prefix+"."+col)
	}
	return strings.Join(result, ", ")
}

// BuildSearchScope returns a GORM scope for FTS search
func (s *SQLiteFTS) BuildSearchScope(tableName string, query ParsedQuery, restricted bool) func(*gorm.DB) *gorm.DB {
	ftsTableName := tableName + "_fts"

	return func(db *gorm.DB) *gorm.DB {
		if query.Term == "" {
			return db
		}

		matchExpr := ftsMatchExpr(query.Term, query.Mode == ModePrefix)

		switch query.Mode {
		case ModeFuzzy:
			// SQLite FTS5 doesn't have built-in fuzzy search
			// Fallback to LIKE with single-character wildcards for basic typo tolerance
			return s.fuzzyFallback(db, tableName, EscapeForFTS(query.Term))
		}

		// With a subtree predicate SQLite can visit matches in owner-index
		// order. Keep that plan because position determines the result score.
		if restricted {
			return db.Where(fmt.Sprintf("%s.id IN (SELECT rowid FROM %s WHERE %s MATCH ?)",
				tableName, ftsTableName, ftsTableName), matchExpr)
		}

		// IN builds the entire list of hits before the outer LIMIT. SQLite
		// flattens this join and streams hits in the same rowid order.
		return db.Joins(fmt.Sprintf("JOIN (SELECT rowid AS hit_id FROM %s WHERE %s MATCH ?) AS hits ON hits.hit_id = %s.id",
			ftsTableName, ftsTableName, tableName), matchExpr).Order("hits.hit_id")
	}
}

// ftsMatchExpr builds an FTS5 MATCH expression from a sanitized search term.
// Every whitespace-separated word becomes an FTS5 string literal (double
// quoted, internal quotes doubled), so bareword grammar never applies: AND, OR,
// NOT and NEAR are searched as words, and a dot or any other character that is
// not valid in a bareword cannot make the expression a syntax error. Words are
// joined by a space, which FTS5 reads as an implicit AND. A literal is tokenized
// like indexed text, so "Roll.txt" matches the phrase "roll txt". With prefix
// set each literal gets a trailing "*", which FTS5 applies to the last token of
// the phrase.
func ftsMatchExpr(term string, prefix bool) string {
	words := strings.Fields(term)
	for i, w := range words {
		words[i] = fts5String(w, prefix)
	}
	return strings.Join(words, " ")
}

// fts5String quotes a word as an FTS5 string literal, a prefix one if asked.
func fts5String(word string, prefix bool) string {
	quoted := `"` + strings.ReplaceAll(word, `"`, `""`) + `"`
	if prefix {
		quoted += "*"
	}
	return quoted
}

// escapeLikeWildcards escapes SQL LIKE wildcard characters (% and _) so they
// are treated as literals. The caller must add ESCAPE '\\' to the LIKE clause.
func escapeLikeWildcards(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}

// maxFuzzyRunes is the longest term fuzzyFallback expands into one single-char
// wildcard pattern per position; a longer term is matched as a plain substring.
const maxFuzzyRunes = 64

// fuzzyFallback provides basic fuzzy matching for SQLite using LIKE patterns.
// It searches name and description columns, plus original_name for the resources table.
//
// BH-005a: wraps both column and pattern in LOWER() so the fuzzy match is
// case-insensitive, including across non-ASCII characters (SQLite's built-in
// LIKE case-folds ASCII only, not Unicode).
func (s *SQLiteFTS) fuzzyFallback(db *gorm.DB, tableName, term string) *gorm.DB {
	escaped := escapeLikeWildcards(term)
	likeEscape := " ESCAPE '\\'"

	// Determine which columns to search
	searchCols := []string{tableName + ".name", tableName + ".description"}
	if tableName == "resources" {
		searchCols = append(searchCols, tableName+".original_name")
	}

	if len(term) <= 2 || utf8.RuneCountInString(term) > maxFuzzyRunes {
		// For very short terms, just use contains across all columns. A long
		// term does the same: one OR branch per rune per column would pass
		// SQLite's expression-depth limit (1000) and fail the statement.
		var conditions []string
		var args []interface{}
		for _, col := range searchCols {
			conditions = append(conditions, "LOWER("+col+") LIKE LOWER(?)"+likeEscape)
			args = append(args, "%"+escaped+"%")
		}
		return db.Where(strings.Join(conditions, " OR "), args...)
	}

	// Build OR conditions for single-char wildcards at each position
	// For "test" -> match "t_st", "_est", "te_t", "tes_"
	runes := []rune(term)
	var conditions []string
	var args []interface{}

	for i := range runes {
		before := escapeLikeWildcards(string(runes[:i]))
		after := escapeLikeWildcards(string(runes[i+1:]))
		pattern := before + "_" + after // intentional single-char wildcard
		for _, col := range searchCols {
			conditions = append(conditions, "LOWER("+col+") LIKE LOWER(?)"+likeEscape)
			args = append(args, "%"+pattern+"%")
		}
	}

	// Also include exact substring match across all columns
	for _, col := range searchCols {
		conditions = append(conditions, "LOWER("+col+") LIKE LOWER(?)"+likeEscape)
		args = append(args, "%"+escaped+"%")
	}

	return db.Where(strings.Join(conditions, " OR "), args...)
}

// GetRankExpr returns a SQL expression for relevance ranking
func (s *SQLiteFTS) GetRankExpr(tableName string, columns []string, query ParsedQuery) (string, []interface{}) {
	if query.Term == "" {
		return "0", nil
	}

	ftsTableName := tableName + "_fts"
	switch query.Mode {
	case ModeFuzzy:
		// For fuzzy search fallback, we can't get proper ranking
		// Return a simple expression that prefers shorter names (more likely exact matches)
		return fmt.Sprintf("(1.0 / (1 + length(%s.name)))", tableName), nil

	case ModePrefix:
		// FTS5 bm25() returns negative values (lower = better match)
		// We negate it for consistent "higher is better" semantics
		matchExpr := ftsMatchExpr(query.Term, true)

		return fmt.Sprintf(
			"(SELECT -bm25(%s) FROM %s WHERE rowid = %s.id AND %s MATCH ?)",
			ftsTableName, ftsTableName, tableName, ftsTableName,
		), []interface{}{matchExpr}

	default: // ModeExact
		return fmt.Sprintf(
			"(SELECT -bm25(%s) FROM %s WHERE rowid = %s.id AND %s MATCH ?)",
			ftsTableName, ftsTableName, tableName, ftsTableName,
		), []interface{}{ftsMatchExpr(query.Term, false)}
	}
}

// SupportsFeature checks if a feature is supported
func (s *SQLiteFTS) SupportsFeature(feature string) bool {
	switch feature {
	case "prefix", "ranking":
		return true
	case "fuzzy":
		return false // Limited fallback only
	default:
		return false
	}
}
