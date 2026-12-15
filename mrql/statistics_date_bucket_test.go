package mrql

import (
	"testing"
	"time"

	"gorm.io/gorm"
)

// runDateBucketsAreUTC: rows written with a -02:00 offset land in the bucket of
// their UTC instant, whatever time zone the database session uses. SQLite's
// strftime converts the stored offset text to UTC; PostgreSQL's to_char used the
// session zone, so a session in America/Sao_Paulo bucketed 2026-01-31T23:30-02:00
// (01:30 UTC on 2026-02-01) into January. query runs a statement on a
// connection that has the session zone applied.
func runDateBucketsAreUTC(t *testing.T, db *gorm.DB, withSession func(func(tx *gorm.DB))) {
	west := time.FixedZone("UTC-2", -2*3600)
	for id, at := range map[uint]time.Time{
		200: time.Date(2026, 1, 31, 23, 30, 0, 0, west),  // 2026-02-01 01:30 UTC
		201: time.Date(2024, 12, 31, 23, 30, 0, 0, west), // 2025-01-01 01:30 UTC
		202: time.Date(2026, 3, 1, 22, 30, 0, 0, west),   // Sunday 2026-03-02 00:30 UTC: Monday week 2026-03-02
	} {
		if err := db.Create(&testResource{ID: id, Name: "bucket", CreatedAt: at, UpdatedAt: at, Meta: `{}`}).Error; err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		query string
		want  []string
	}{
		{`type = resource AND id = 200 GROUP BY created.month COUNT()`, []string{"2026-02"}},
		{`type = resource AND id = 200 GROUP BY created.day COUNT()`, []string{"2026-02-01"}},
		{`type = resource AND id = 201 GROUP BY created.year COUNT()`, []string{"2025"}},
		{`type = resource AND id = 202 GROUP BY created.week COUNT()`, []string{"2026-03-02"}},
	}
	withSession(func(tx *gorm.DB) {
		for _, c := range cases {
			q := shapesQuery(t, c.query)
			result, err := TranslateGroupBy(q, tx.Session(&gorm.Session{NewDB: true}), TranslateOptions{})
			if err != nil {
				t.Fatalf("%s: %v", c.query, err)
			}
			derefRows(result.Rows)
			if len(result.Rows) != 1 {
				t.Fatalf("%s: rows %v", c.query, result.Rows)
			}
			key := q.GroupBy.Fields[0].Name()
			if got := result.Rows[0][key]; got != c.want[0] {
				t.Errorf("%s: bucket %v, want %s", c.query, got, c.want[0])
			}
		}
	})
}

func TestDateBucketsAreUTC_SQLite(t *testing.T) {
	db := setupTestDB(t)
	runDateBucketsAreUTC(t, db, func(fn func(*gorm.DB)) { fn(db) })
}
