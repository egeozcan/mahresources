package mrql

import (
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
)

// seedWallClock stores start dates the way the note form does: the typed
// clock time, as UTC. Note 7 has none. Each resource links the note of its ID.
func seedWallClock(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, table := range []string{"resource_notes", "resources", "notes"} {
		if err := db.Exec("DELETE FROM " + table).Error; err != nil {
			t.Fatal(err)
		}
	}
	at := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	for i, typed := range []string{
		"2026-12-21T20:00", "2026-12-21T23:59", "2026-12-22T00:00", "2026-12-22T09:30", "2026-12-22T23:59", "2026-12-23T00:00", "",
	} {
		n := testNote{ID: uint(i + 1), CreatedAt: at, UpdatedAt: at, Meta: `{}`}
		if typed != "" {
			start, err := time.Parse("2006-01-02T15:04", typed)
			if err != nil {
				t.Fatal(err)
			}
			n.StartDate, n.EndDate = &start, &start
		}
		if err := db.Create(&n).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&testResource{ID: n.ID, CreatedAt: at, UpdatedAt: at, Meta: `{}`}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Exec("INSERT INTO resource_notes (resource_id, note_id) VALUES (?, ?)", n.ID, n.ID).Error; err != nil {
			t.Fatal(err)
		}
	}
}

// startDate and endDate read as the clock time that was typed, whatever zone
// the server and the database session are in.
func runWallClockDates(t *testing.T, db *gorm.DB) {
	seedWallClock(t, db)
	for _, zone := range []string{"UTC", "Europe/Berlin", "America/New_York"} {
		loc, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}
		opts := TranslateOptions{Now: time.Date(2026, 12, 22, 9, 30, 0, 0, loc)}
		for _, c := range []struct {
			condition string
			want      []uint
		}{
			{`startDate = TODAY()`, []uint{3, 4, 5}},
			{`startDate != TODAY()`, []uint{1, 2, 6}},
			{`endDate <= YESTERDAY()`, []uint{1, 2}},
			{`startDate > TODAY()`, []uint{6}},
			{`startDate = "2026-12-22"`, []uint{3, 4, 5}},
			{`startDate > "2026-12-21"`, []uint{3, 4, 5, 6}},
			{`startDate = "2026-12"`, []uint{1, 2, 3, 4, 5, 6}},
			{`startDate >= START_OF_DAY()`, []uint{3, 4, 5, 6}},
			{`startDate = START_OF_DAY()`, []uint{3}},
			{`startDate < NOW()`, []uint{1, 2, 3}},
			{`startDate <= NOW()`, []uint{1, 2, 3, 4}},
			{`startDate = NOW()`, []uint{4}},
			{`startDate > -1d AND startDate < +0d`, []uint{1, 2, 3}},
			{`endDate > -9d AND endDate <= +1d`, []uint{1, 2, 3, 4, 5, 6}},
			{`startDate = "2026-12-22T09:30"`, []uint{4}},
			{`startDate != "2026-12-22T09:30"`, []uint{1, 2, 3, 5, 6}},
			{`startDate <= "2026-12-22 09:30:00"`, []uint{1, 2, 3, 4}},
			{`startDate < "2026-12-22T09:30:00"`, []uint{1, 2, 3}},
			{`startDate > "2026-12-22T09:30:00"`, []uint{5, 6}},
			{`startDate >= "2026-12-22T09:30:00.000"`, []uint{4, 5, 6}},
			{`startDate = "2026-12-22T09:30:00+05:00"`, []uint{4}},
			{`startDate IN (YESTERDAY(), "2026-12-23", "2026-12-22T09:30")`, []uint{1, 2, 4, 6}},
			{`startDate BETWEEN YESTERDAY() AND "2026-12-22T09:30"`, []uint{1, 2, 3, 4}},
		} {
			// != also matches the resource whose note has no date.
			linked := `type = resource AND notes.endDate IS NOT NULL AND ` + strings.NewReplacer("startDate", "notes.startDate", "endDate", "notes.endDate").Replace(c.condition)
			for _, query := range []string{`type = note AND ` + c.condition, linked} {
				if got := dateIDs(t, db, mustParse(t, query), opts); !slices.Equal(got, c.want) {
					t.Errorf("%s: %s: got %v, want %v", zone, query, got, c.want)
				}
			}
		}

		for query, want := range map[string]float64{
			`type = note COUNT_IF(startDate = TODAY()) AS n`:                  3,
			`type = note COUNT_IF(startDate <= NOW()) AS n`:                   4,
			`type = resource COUNT_IF(notes.startDate = "2026-12-22") AS n`:   3,
			`type = resource COUNT_IF(notes.startDate < START_OF_DAY()) AS n`: 2,
		} {
			rows := dateRows(t, db, query, opts)
			if len(rows) != 1 || asFloat(t, rows[0]["n"]) != want {
				t.Errorf("%s: %s: got %v, want %v", zone, query, rows, want)
			}
		}
		// id is the group key, so each bucket holds one row.
		for having, want := range map[string]int{
			`MAX(startDate) = TODAY()`:                3,
			`MIN(endDate) <= NOW()`:                   4,
			`MIN(startDate) >= "2026-12-22T09:30"`:    3,
			`MAX(startDate) < "2026-12-22"`:           2,
			`COUNT_IF(startDate > YESTERDAY()) > 0`:   4,
			`MAX(startDate) >= START_OF_DAY()`:        4,
			`MAX(startDate) = "2026-12-22T09:30:00"`:  1,
			`MAX(startDate) > -1d`:                    6,
			`NOT MAX(startDate) < "2026-12-22T00:00"`: 4,
			`MIN(startDate) = "2026-12-22T09:30:00Z"`: 1,
		} {
			query := `type = note GROUP BY id COUNT() HAVING ` + having
			if rows := dateRows(t, db, query, opts); len(rows) != want {
				t.Errorf("%s: %s: got %d buckets, want %d", zone, query, len(rows), want)
			}
		}
		// A bucket's label names the same day as the filter for it.
		rows := dateRows(t, db, `type = note AND startDate = TODAY() GROUP BY startDate.day COUNT()`, opts)
		if len(rows) != 1 || rows[0]["startDate.day"] != "2026-12-22" {
			t.Errorf("%s: buckets of today: %v", zone, rows)
		}
	}
}

func TestWallClockDates(t *testing.T) { runWallClockDates(t, setupTestDB(t)) }

// A typed time is that second, as on PostgreSQL: the row stored at it is
// equal, and not later, in whatever zone SQLite holds the text.
func TestTypedTimeOnStoredText(t *testing.T) {
	db := setupTestDB(t)
	if err := db.Exec("DELETE FROM resources").Error; err != nil {
		t.Fatal(err)
	}
	for id, at := range map[uint]time.Time{
		1: time.Date(2026, 12, 22, 9, 29, 59, 0, time.UTC),
		2: time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC),
		3: time.Date(2026, 12, 22, 9, 30, 0, 0, time.FixedZone("", 3600)),
		4: time.Date(2026, 12, 22, 9, 30, 0, 0, time.FixedZone("", -5*3600)),
		5: time.Date(2026, 12, 22, 9, 30, 0, 500_000_000, time.UTC),
		6: time.Date(2026, 12, 22, 9, 30, 1, 0, time.UTC),
	} {
		if err := db.Create(&testResource{ID: id, CreatedAt: at, UpdatedAt: at, Meta: `{}`}).Error; err != nil {
			t.Fatal(err)
		}
	}
	for filter, want := range map[string][]uint{
		`created = "2026-12-22T09:30:00"`:                                {2, 3, 4},
		`created = "2026-12-22 09:30"`:                                   {2, 3, 4},
		`created != "2026-12-22T09:30:00"`:                               {1, 5, 6},
		`created <= "2026-12-22T09:30:00"`:                               {1, 2, 3, 4},
		`created < "2026-12-22T09:30:00"`:                                {1},
		`created > "2026-12-22T09:30:00"`:                                {5, 6},
		`created >= "2026-12-22T09:30:00"`:                               {2, 3, 4, 5, 6},
		`created = "2026-12-22T09:30:00.5"`:                              {5},
		`created IN ("2026-12-22T09:30:01", "2026-12-22T09:29:59")`:      {1, 6},
		`created BETWEEN "2026-12-22T09:30" AND "2026-12-22T09:30:00.5"`: {2, 3, 4, 5},
	} {
		if got := filterIDs(t, db, filter, TranslateOptions{}); !slices.Equal(got, want) {
			t.Errorf("%s: got %v, want %v", filter, got, want)
		}
	}
}
