//go:build postgres

package mrql

import (
	"regexp"
	"strings"
	"testing"

	"gorm.io/gorm"
)

func explainPlanPG(t *testing.T, db *gorm.DB, query string) string {
	t.Helper()
	statement := db.ToSQL(func(tx *gorm.DB) *gorm.DB {
		built, err := Translate(parseValidated(t, query), tx)
		if err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return built.Find(&[]map[string]any{})
	})
	var plan []string
	if err := db.Raw("EXPLAIN " + statement).Scan(&plan).Error; err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return strings.Join(plan, "\n")
}

// A negated condition on many linked rows must be a join: a NOT IN list that
// outgrows work_mem is read again for every row.
func TestPG_NegatedLinkedFieldsPlan(t *testing.T) {
	db := setupPostgresTestDB(t)
	for _, sql := range []string{
		`CREATE INDEX resources_by_owner ON resources (owner_id)`,
		`CREATE INDEX groups_by_owner ON groups (owner_id)`,
		`INSERT INTO groups (id, name, owner_id, meta, created_at) SELECT i, 'g', i / 4, '{}', now() FROM generate_series(100, 2100) i`,
		`INSERT INTO resources (id, name, owner_id, meta, file_size, content_type, created_at) SELECT i, 'Untitled', 100 + i % 2000, '{}', i, 'image/png', now() FROM generate_series(100, 20100) i`,
		`ANALYZE`,
		// The hash table of the resources does not fit, as with 400,000 of them
		// and the default setting.
		`SET work_mem = '64kB'`,
	} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	anti := regexp.MustCompile(`\bAnti Join\b`)
	for _, query := range []string{
		`type = group AND ownResources != "Untitled"`,
		`type = group AND ownResources.contentType !~ "image/*"`,
		`type = group AND NOT ownResources.fileSize > 5`,
		`type = group AND ownResources.fileSize NOT BETWEEN 5 AND 900000`,
		`type = resource AND owner.children.created NOT BETWEEN "2020-01-01" AND "2099-01-01"`,
		`type = group AND children.created NOT BETWEEN "2020-01-01" AND "2099-01-01"`,
	} {
		if plan := explainPlanPG(t, db, query); !anti.MatchString(plan) {
			t.Errorf("%s is not an anti join:\n%s", query, plan)
		}
	}
	// The rows below or above others come from a recursion, which cannot be a
	// join. Its list must fit a hash table.
	for _, query := range []string{
		`type = resource AND ancestors.created NOT BETWEEN "2020-01-01" AND "2099-01-01"`,
		`type = group AND descendants.name != "g"`,
	} {
		if plan := explainPlanPG(t, db, query); !strings.Contains(plan, "hashed SubPlan") {
			t.Errorf("%s reads its list again for every row:\n%s", query, plan)
		}
	}
	// IS NULL is an OR of two tests, which no join can answer. Each one looks up
	// the resources of its group.
	if plan := explainPlanPG(t, db, `type = group AND ownResources.fileSize IS NULL`); strings.Contains(plan, "Materialize") || !strings.Contains(plan, "Index Cond: (owner_id = groups.id)") {
		t.Errorf("IS NULL reads the resources more than once:\n%s", plan)
	}
}
