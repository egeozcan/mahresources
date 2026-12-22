//go:build postgres

package mrql

import (
	"strings"
	"testing"

	"gorm.io/gorm"
)

func TestNumbersAndBooleansAgainstTextPG(t *testing.T) {
	runNumbersAgainstText(t, setupPostgresTestDB(t))
}

func TestZonedDatesPG(t *testing.T) {
	db := setupPostgresTestDB(t)
	for _, session := range []string{"UTC", "Asia/Tokyo"} {
		inSession(t, db, session, func(tx *gorm.DB) { runZonedDates(t, tx) })
	}
}

func TestNumericTextFromAnEntityPG(t *testing.T) {
	runNumericTextFromAnEntity(t, setupPostgresTestDB(t))
}

// Whatever value an entity has, PostgreSQL either answers or the query is
// refused with an error of its own.
func TestEveryBoundValueKindPG(t *testing.T) {
	db := setupPostgresTestDB(t)
	// PostgreSQL has no ~ for a number or a date, whatever the value.
	noPattern := map[string]bool{"id": true, "created": true, "owner": true, "fileSize": true, "width": true, "parent": true,
		"owner.id": true, "owner.created": true, "ancestors.id": true, "notes.id": true, "notes.created": true, "notes.startDate": true, "children.id": true}
	run := func(query string, value any) {
		t.Helper()
		q := bindAll(t, query, map[string]any{"meta.v": value}, nil)
		if Validate(q) != nil {
			return
		}
		q.EntityType = ExtractEntityType(q)
		fresh := db.Session(&gorm.Session{NewDB: true})
		if q.GroupBy != nil {
			if _, err := TranslateGroupBy(q, fresh, TranslateOptions{}); err != nil {
				t.Errorf("%s with %#v: %v", query, value, err)
			}
			return
		}
		tx, err := Translate(q, fresh)
		if err != nil {
			return
		}
		var ids []uint
		if err := tx.Pluck("id", &ids).Error; err != nil {
			t.Errorf("%s with %#v: %v", query, value, err)
		}
	}
	for _, value := range []any{2026.0, 1.5, -3.0, true, "1", "soon", "2026-03-04T23:30:00-05:00"} {
		for _, field := range []string{
			"id", "name", "description", "created", "meta.x", "tags", "tags.count", "owner", "contentType", "fileSize", "width", "hash", "originalName",
			"owner.name", "owner.id", "owner.created", "owner.tags", "owner.meta.x", "owner.parent.name", "ancestors.name", "ancestors.id", "ancestors.tags", "ancestors.meta.x",
			"notes", "notes.name", "notes.id", "notes.created", "notes.startDate", "notes.tags", "notes.meta.x", "notes.count", "group", "groups",
		} {
			for _, op := range []string{"=", "!=", ">", "~", "!~", "~*"} {
				if strings.Contains(op, "~") && noPattern[field] {
					continue
				}
				run("type = resource AND "+field+" "+op+" $this.meta.v", value)
			}
			run("type = resource AND "+field+" IN ($this.meta.v)", value)
			run("type = resource AND "+field+" NOT IN ($this.meta.v)", value)
			run("type = resource COUNT_IF("+field+" = $this.meta.v) AS n", value)
		}
		for _, field := range []string{"parent", "children.name", "children.id", "descendants.name", "url", "children.count", "parent.tags"} {
			for _, op := range []string{"=", "!=", ">", "~"} {
				if op == "~" && noPattern[field] {
					continue
				}
				run("type = group AND "+field+" "+op+" $this.meta.v", value)
			}
		}
		for _, agg := range []string{"COUNT()", "MAX(meta.x)", "MIN(meta.x)", "MAX(created)", "SUM(fileSize)", "AVG(meta.x)", "MEDIAN(width)", "COUNT(DISTINCT name)"} {
			run("type = resource GROUP BY name COUNT() HAVING "+agg+" >= $this.meta.v", value)
		}
	}
}
