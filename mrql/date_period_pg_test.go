//go:build postgres

package mrql

import (
	"slices"
	"testing"
	"time"

	"gorm.io/gorm"
)

func TestDateOperandsPG(t *testing.T) {
	db := setupPostgresTestDB(t)
	inSession(t, db, "UTC", func(tx *gorm.DB) { runDateOperands(t, tx) })
}

// inSession runs fn on one connection whose time zone is zone, and rolls back.
func inSession(t *testing.T, db *gorm.DB, zone string, fn func(tx *gorm.DB)) {
	t.Helper()
	tx := db.Begin()
	defer tx.Rollback()
	if err := tx.Exec("SET LOCAL TIME ZONE '" + zone + "'").Error; err != nil {
		t.Fatal(err)
	}
	fn(tx)
}

// The server runs in Auckland and the database session in Los Angeles. A
// function names the server's day, like START_OF_DAY(); a typed date names the
// session's day, and so does each end of it.
func TestDatesWithOtherSessionZonePG(t *testing.T) {
	db := setupPostgresTestDB(t)
	server, err := time.LoadLocation("Pacific/Auckland")
	if err != nil {
		t.Fatal(err)
	}
	session, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	inSession(t, db, session.String(), func(tx *gorm.DB) {
		if err := tx.Exec("DELETE FROM resources").Error; err != nil {
			t.Fatal(err)
		}
		// Both days have a clock change: 27 September 2026 in Auckland and
		// 1 November 2026 in Los Angeles.
		for id, at := range map[uint]time.Time{
			1: time.Date(2026, 9, 26, 23, 59, 59, 0, server),
			2: time.Date(2026, 9, 27, 0, 0, 0, 0, server),
			3: time.Date(2026, 9, 27, 23, 59, 59, 0, server),
			4: time.Date(2026, 9, 28, 0, 0, 0, 0, server),
			5: time.Date(2026, 10, 31, 23, 59, 59, 0, session),
			6: time.Date(2026, 11, 1, 0, 0, 0, 0, session),
			7: time.Date(2026, 11, 1, 23, 59, 59, 0, session),
			8: time.Date(2026, 11, 2, 0, 0, 0, 0, session),
		} {
			if err := tx.Create(&testResource{ID: id, CreatedAt: at, UpdatedAt: at, Meta: `{}`}).Error; err != nil {
				t.Fatal(err)
			}
		}
		opts := TranslateOptions{Now: time.Date(2026, 9, 27, 12, 0, 0, 0, server)}
		for filter, want := range map[string][]uint{
			`created = TODAY()`:                                  {2, 3},
			`created >= TODAY() AND created <= TODAY()`:          {2, 3},
			`created >= START_OF_DAY() AND created < +2w`:        {2, 3, 4},
			`created <= YESTERDAY()`:                             {1},
			`created = "2026-11-01"`:                             {6, 7},
			`created > "2026-10-31" AND created <= "2026-11-01"`: {6, 7},
			`created IN ("2026-10-31", TODAY())`:                 {2, 3, 5},
		} {
			if got := filterIDs(t, tx, filter, opts); !slices.Equal(got, want) {
				t.Errorf("%s: got %v, want %v", filter, got, want)
			}
		}
	})
}

func TestWallClockDatesPG(t *testing.T) {
	db := setupPostgresTestDB(t)
	for _, session := range []string{"UTC", "Asia/Tokyo", "America/Los_Angeles"} {
		t.Run(session, func(t *testing.T) {
			inSession(t, db, session, func(tx *gorm.DB) { runWallClockDates(t, tx) })
		})
	}
}
