//go:build postgres && json1 && fts5

package application_context

import (
	"fmt"
	"strings"
	"testing"

	"gorm.io/gorm"

	"mahresources/models"
	"mahresources/mrql"
)

func newMRQLCompletionPGContext(t *testing.T) *MahresourcesContext {
	t.Helper()
	ctx := newMassEditPGContext(t)
	if err := models.EnsureResourceListIndexes(ctx.db); err != nil {
		t.Fatalf("resource list indexes: %v", err)
	}
	if err := models.EnsureSiblingNavIndexes(ctx.db); err != nil {
		t.Fatalf("sibling navigation indexes: %v", err)
	}
	if err := ctx.InitFTS(); err != nil {
		t.Fatalf("full-text search: %v", err)
	}
	return ctx
}

func TestMRQLCompletionValues_Postgres(t *testing.T) {
	runMRQLCompletionValues(t, newMRQLCompletionPGContext(t))
}

func TestMRQLCompletionStaysInScope_Postgres(t *testing.T) {
	runMRQLCompletionStaysInScope(t, newMRQLCompletionPGContext(t))
}

// The planner settings are for the completion's own transaction only.
func TestMRQLCompletionLeavesSessionSettings_Postgres(t *testing.T) {
	ctx := newMRQLCompletionPGContext(t)
	sqlDB, _ := ctx.db.DB()
	sqlDB.SetMaxOpenConns(1)
	ctx.CompleteMRQL(`tags = "va`, 10)
	var seqscan, timeout string
	if err := ctx.db.Raw("SELECT current_setting('enable_seqscan')").Scan(&seqscan).Error; err != nil {
		t.Fatal(err)
	}
	if err := ctx.db.Raw("SELECT current_setting('statement_timeout')").Scan(&timeout).Error; err != nil {
		t.Fatal(err)
	}
	if seqscan != "on" || timeout != "0" {
		t.Errorf("enable_seqscan=%s statement_timeout=%s after a completion", seqscan, timeout)
	}
}

// No completion statement reads a table of tags, groups, resources or notes
// from the front, with and without statistics.
func TestMRQLCompletionQueryPlans_Postgres(t *testing.T) {
	ctx := newMRQLCompletionPGContext(t)
	db := ctx.db
	exec := func(sql string) {
		t.Helper()
		if err := db.Exec(sql).Error; err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	exec(`INSERT INTO tags (name, created_at, updated_at) SELECT 'tag ' || md5(i::text), now(), now() FROM generate_series(1, 20000) i`)
	exec(`INSERT INTO groups (name, owner_id, meta, created_at, updated_at) SELECT 'group ' || md5(i::text), NULL, '{}', now(), now() FROM generate_series(1, 20000) i`)
	exec(`UPDATE groups SET owner_id = (SELECT MIN(id) FROM groups) WHERE id > (SELECT MAX(id) - 5 FROM groups)`)
	for _, table := range []string{"resources", "notes"} {
		columns, values := "name, owner_id, meta, created_at, updated_at", `'x', (SELECT MIN(id) FROM groups) + i % 3 * 10, '{"a":1}', now(), now()`
		if table == "resources" {
			columns += ", content_type, resource_category_id"
			values += ", 'type/' || i % 7, 1"
		}
		exec(fmt.Sprintf("INSERT INTO %s (%s) SELECT %s FROM generate_series(1, 20000) i", table, columns, values))
	}
	// A bulk insert leaves the trigram entries in the index's pending list, which
	// the planner prices as a full read until autovacuum has merged it.
	exec("SELECT gin_clean_pending_list('idx_tags_trgm'), gin_clean_pending_list('idx_groups_trgm')")
	var root uint
	if err := db.Raw("SELECT MIN(id) FROM groups").Scan(&root).Error; err != nil {
		t.Fatal(err)
	}

	all := &mrqlCompleter{db: db, postgres: true}
	confined := &mrqlCompleter{db: db, postgres: true, root: root}
	explain := func(c *mrqlCompleter, sql string, args []any) string {
		var plan []string
		if err := c.read(func(tx *gorm.DB) error {
			return tx.Raw("EXPLAIN "+sql, args...).Scan(&plan).Error
		}); err != nil {
			t.Fatalf("explain %s: %v", sql, err)
		}
		return strings.Join(plan, "\n")
	}
	check := func(name string, c *mrqlCompleter, sql string, args []any, want string) {
		t.Helper()
		plan := explain(c, sql, args)
		if strings.Contains(plan, "Seq Scan") || !strings.Contains(plan, want) {
			t.Errorf("%s: want %q and no sequential scan in\n%s", name, want, plan)
		}
	}
	for _, analysed := range []bool{false, true} {
		if analysed {
			exec("ANALYZE")
		}
		t.Run(fmt.Sprintf("analysed=%v", analysed), func(t *testing.T) {
			run := func(name string, c *mrqlCompleter, want string, build func() (string, []any)) {
				t.Helper()
				sql, args := build()
				check(name, c, sql, args, want)
			}
			// Until the first ANALYZE the planner expects many matches for any
			// prefix, and walks the names in order instead.
			trigram := map[bool]string{true: "_trgm", false: "Index"}[analysed]
			run("rare tag prefix", all, trigram, func() (string, []any) { return all.tagPrefixQuery("vac", 20) })
			run("common tag prefix", all, "Index Scan", func() (string, []any) { return all.tagPrefixQuery("tag", 20) })
			run("any tag", all, "idx_tags_lower_name", func() (string, []any) { return all.tagPrefixQuery("", 20) })
			run("tag contains", all, "idx_tags_trgm", func() (string, []any) { return all.tagContainsQuery("abcde", 20) })
			run("rare group prefix", all, trigram, func() (string, []any) { return all.groupQuery("acme", 20) })
			run("any group", all, "idx_groups_lower_name", func() (string, []any) { return all.groupQuery("", 20) })
			run("confined groups", confined, "Index", func() (string, []any) { return confined.groupQuery("group a", 20) })
			run("content types", all, "idx_resources_content_type", func() (string, []any) { return mrqlContentTypeQuery, []any{50} })
			for _, entity := range []mrql.EntityType{mrql.EntityResource, mrql.EntityNote, mrql.EntityGroup} {
				table := mrqlEntityTables[entity]
				run("sample "+table, all, "Index Scan Backward using "+table+"_pkey", func() (string, []any) { return all.sampleQuery(entity) })
				run("confined sample "+table, confined, "Index", func() (string, []any) { return confined.sampleQuery(entity) })
			}
		})
	}
}
