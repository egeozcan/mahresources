package database_scopes

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func openCalendarDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "calendar.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	for _, statement := range []string{
		"CREATE TABLE notes (id INTEGER PRIMARY KEY, created_at DATETIME, updated_at DATETIME, start_date DATETIME, end_date DATETIME, meta JSON)",
		"CREATE INDEX idx_notes_created_at ON notes(created_at)",
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	return db
}

func setLocalZone(t *testing.T, name string) {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatalf("zone %s: %v", name, err)
	}
	old := time.Local
	time.Local = loc
	t.Cleanup(func() { time.Local = old })
}

func calendarDay(t *testing.T, raw string) time.Time {
	t.Helper()
	day, ok := ParseCalendarDay(raw)
	if !ok {
		t.Fatalf("%q is not a calendar day", raw)
	}
	return day
}

func mustCalendarDate(t *testing.T, raw string) CalendarDate {
	t.Helper()
	date, ok := ParseCalendarDate("notes", raw)
	if !ok {
		t.Fatalf("%q is not a calendar date", raw)
	}
	return date
}

// daysOf reads the day of every row in [first, last] by id, and checks that the
// filter of a single day holds exactly the rows the range put on it.
func daysOf(t *testing.T, db *gorm.DB, source, first, last string) map[int]string {
	t.Helper()
	date := mustCalendarDate(t, source)
	from, to := calendarDay(t, first), calendarDay(t, last)
	var rows []struct {
		ID  int
		Day string
	}
	if err := db.Table("notes").Scopes(date.Between(from, to)).
		Select("notes.id AS id, ? AS day", date.Day(db, from, to)).Find(&rows).Error; err != nil {
		t.Fatalf("%s %s..%s: %v", source, first, last, err)
	}
	got := map[int]string{}
	perDay := map[string][]int{}
	for _, row := range rows {
		got[row.ID] = row.Day
		perDay[row.Day] = append(perDay[row.Day], row.ID)
	}
	for day := from; !day.After(to); day = day.AddDate(0, 0, 1) {
		var ids []int
		if err := ApplyCalendarDay(db.Table("notes"), "notes", source, day.Format(dateOnlyFormat)).Order("id").Pluck("id", &ids).Error; err != nil {
			t.Fatalf("day filter %s: %v", day.Format(dateOnlyFormat), err)
		}
		want := perDay[day.Format(dateOnlyFormat)]
		slices.Sort(want)
		if !slices.Equal(ids, want) {
			t.Errorf("%s: the list of %s holds %v, the month puts %v there", source, day.Format(dateOnlyFormat), ids, want)
		}
	}
	return got
}

func TestCalendarPlacesInstantsOnTheServersLocalDay(t *testing.T) {
	setLocalZone(t, "Europe/Berlin") // +1, and +2 from 29 March 2026, 01:00 UTC
	db := openCalendarDB(t)
	rows := []struct{ created, day string }{
		{"2026-02-28 23:30:00+00:00", "2026-03-01"},           // 00:30 here
		{"2026-02-28 22:30:00+00:00", ""},                     // still February here
		{"2026-03-02 00:30:00+14:00", "2026-03-01"},           // 10:30 UTC the day before
		{"2026-03-01 11:30:00-12:00", "2026-03-02"},           // 23:30 UTC
		{"2026-03-28 22:59:59+00:00", "2026-03-28"},           // before the clocks change: +1
		{"2026-03-28 23:00:00+00:00", "2026-03-29"},           //
		{"2026-03-29 21:59:59+00:00", "2026-03-29"},           // after: +2
		{"2026-03-29 22:00:00+00:00", "2026-03-30"},           //
		{"2026-03-31T21:59:59Z", "2026-03-31"},                // separator and zone as written by others
		{"2026-03-31 22:00:00+00:00", ""},                     // April here
		{"2026-03-10 12:00:00.123456789+01:00", "2026-03-10"}, //
	}
	want := map[int]string{}
	for i, row := range rows {
		if err := db.Exec("INSERT INTO notes (id, created_at, updated_at) VALUES (?, ?, ?)", i+1, row.created, row.created).Error; err != nil {
			t.Fatal(err)
		}
		if row.day != "" {
			want[i+1] = row.day
		}
	}
	assertDays(t, daysOf(t, db, "created", "2026-03-01", "2026-03-31"), want)
}

// Updated counts a row only once it was edited, as the timeline does.
func TestCalendarUpdatedLeavesOutRowsNeverEdited(t *testing.T) {
	setLocalZone(t, "UTC")
	db := openCalendarDB(t)
	if err := db.Exec(`INSERT INTO notes (id, created_at, updated_at) VALUES
		(1, '2026-03-04 10:00:00+00:00', '2026-03-04 10:00:00+00:00'),
		(2, '2026-03-04 10:00:00+00:00', '2026-03-05 09:00:00+00:00')`).Error; err != nil {
		t.Fatal(err)
	}
	assertDays(t, daysOf(t, db, "updated", "2026-03-01", "2026-03-31"), map[int]string{2: "2026-03-05"})
}

// A start or end date is the clock time a person typed, in no zone.
func TestCalendarPlacesTypedDatesAsTyped(t *testing.T) {
	setLocalZone(t, "Pacific/Auckland")
	db := openCalendarDB(t)
	if err := db.Exec(`INSERT INTO notes (id, start_date, end_date) VALUES
		(1, '2026-03-01 00:00:00+00:00', '2026-03-31 23:59:00+00:00'),
		(2, '2026-04-01 00:00:00+00:00', NULL)`).Error; err != nil {
		t.Fatal(err)
	}
	assertDays(t, daysOf(t, db, "startDate", "2026-03-01", "2026-03-31"), map[int]string{1: "2026-03-01"})
	assertDays(t, daysOf(t, db, "endDate", "2026-03-01", "2026-03-31"), map[int]string{1: "2026-03-31"})
}

func TestCalendarPlacesMetadataByTheDateAsWritten(t *testing.T) {
	setLocalZone(t, "Europe/Berlin")
	db := openCalendarDB(t)
	rows := []struct{ meta, day string }{
		{`{"due":"2026-02-01"}`, "2026-02-01"},
		{`{"due":"2026-02-28T23:59:59-11:00"}`, "2026-02-28"},
		{`{"due":"2026-02-10 08:00"}`, "2026-02-10"},
		{`{"due":"2026-02-30"}`, ""}, // no such day
		{`{"due":"2026-02-00"}`, ""},
		{`{"due":"2026-02-10abc"}`, ""},
		{`{"due":"2026-02"}`, ""},
		{`{"due":"10.02.2026"}`, ""},
		{`{"due":20260210}`, ""},
		{`{"due":true}`, ""},
		{`{"due":["2026-02-10"]}`, ""},
		{`{"due":{"at":"2026-02-11"}}`, ""},
		{`{"due":null}`, ""},
		{`{}`, ""},
		{`{"other":"2026-02-10"}`, ""},
		{`{"due":"2026-03-01"}`, ""},
	}
	want := map[int]string{}
	for i, row := range rows {
		if err := db.Exec("INSERT INTO notes (id, meta) VALUES (?, ?)", i+1, row.meta).Error; err != nil {
			t.Fatal(err)
		}
		if row.day != "" {
			want[i+1] = row.day
		}
	}
	if err := db.Exec("INSERT INTO notes (id) VALUES (99)").Error; err != nil { // no meta at all
		t.Fatal(err)
	}
	assertDays(t, daysOf(t, db, "meta.due", "2026-02-01", "2026-02-28"), want)
	assertDays(t, daysOf(t, db, "meta.due.at", "2026-02-01", "2026-02-28"), map[int]string{12: "2026-02-11"})
}

func TestCalendarReadsOddlyNamedKeys(t *testing.T) {
	db := openCalendarDB(t)
	for i, key := range []string{"due date", "due-date", "fällig", "it's", "a?b", "100%", "due:at", "[0]", "$"} {
		if err := db.Exec("DELETE FROM notes").Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Exec("INSERT INTO notes (id, meta) VALUES (?, json_object(?, '2026-02-03'))", i+1, key).Error; err != nil {
			t.Fatal(err)
		}
		assertDays(t, daysOf(t, db, "meta."+key, "2026-02-01", "2026-02-28"), map[int]string{i + 1: "2026-02-03"})
	}
}

func TestCalendarReachesTheEndsOfItsYears(t *testing.T) {
	setLocalZone(t, "UTC")
	db := openCalendarDB(t)
	if err := db.Exec(`INSERT INTO notes (id, start_date, meta) VALUES
		(1, '9999-12-31 23:00:00+00:00', '{"due":"9999-12-31T10:00"}'),
		(2, '1000-01-01 00:00:00+00:00', '{"due":"1000-01-01"}')`).Error; err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{"startDate", "meta.due"} {
		assertDays(t, daysOf(t, db, source, "9999-12-01", "9999-12-31"), map[int]string{1: "9999-12-31"})
		assertDays(t, daysOf(t, db, source, "1000-01-01", "1000-01-31"), map[int]string{2: "1000-01-01"})
	}
}

func TestParseCalendarDate(t *testing.T) {
	for _, tc := range []struct {
		table, raw string
		ok         bool
	}{
		{"notes", "created", true},
		{"resources", "updated", true},
		{"notes", "startDate", true},
		{"groups", "startDate", false},
		{"groups", "meta.due", true},
		{"groups", "meta.event.date", true},
		{"groups", "", false},
		{"groups", "Created", false},
		{"groups", "meta", false},
		{"groups", "meta.", false},
		{"groups", "meta.a..b", false},
		{"groups", `meta.a"b`, false},
		{"groups", `meta.a\b`, false},
		{"groups", "meta.a\x00b", false},
		{"groups", "meta.\xff", false},
		{"groups", "name", false},
	} {
		if _, ok := ParseCalendarDate(tc.table, tc.raw); ok != tc.ok {
			t.Errorf("ParseCalendarDate(%q, %q) = %t, want %t", tc.table, tc.raw, ok, tc.ok)
		}
	}
}

func TestApplyCalendarDayRefusesWhatItCannotRead(t *testing.T) {
	db := openCalendarDB(t)
	for _, tc := range []struct{ date, day string }{
		{"", "2026-03-04"},
		{"meta", "2026-03-04"},
		{"created", "2026-02-30"},
		{"created", "2026-3-4"},
		{"created", "0999-12-31"},
		{"created", "10000-01-01"},
		{"created", "today"},
	} {
		var ids []int
		err := ApplyCalendarDay(db.Table("notes"), "notes", tc.date, tc.day).Pluck("id", &ids).Error
		if err == nil || !strings.Contains(err.Error(), ErrInvalidDateFilter.Error()) {
			t.Errorf("date=%q day=%q: got %v, want %v", tc.date, tc.day, err, ErrInvalidDateFilter)
		}
	}
	// The view's own state on a list page narrows nothing.
	var ids []int
	if err := ApplyCalendarDay(db.Table("notes"), "notes", "nonsense", "").Pluck("id", &ids).Error; err != nil {
		t.Errorf("a date without a day: %v", err)
	}
}

func TestCalendarRangeUsesTheColumnIndex(t *testing.T) {
	db := openCalendarDB(t)
	date := mustCalendarDate(t, "created")
	stmt := db.Session(&gorm.Session{DryRun: true}).Table("notes").
		Scopes(date.Between(calendarDay(t, "2026-03-01"), calendarDay(t, "2026-03-31"))).
		Select("count(*)").Find(&[]map[string]any{}).Statement
	var plan []struct{ Detail string }
	if err := db.Raw("EXPLAIN QUERY PLAN "+stmt.SQL.String(), stmt.Vars...).Scan(&plan).Error; err != nil {
		t.Fatal(err)
	}
	if len(plan) == 0 || !strings.Contains(plan[0].Detail, "idx_notes_created_at") {
		t.Errorf("plan %v does not use the created_at index", plan)
	}
}

func assertDays(t *testing.T, got, want map[int]string) {
	t.Helper()
	for id, day := range want {
		if got[id] != day {
			t.Errorf("row %d is on %q, want %q", id, got[id], day)
		}
	}
	for id, day := range got {
		if want[id] == "" {
			t.Errorf("row %d is on %q, want nowhere", id, day)
		}
	}
}

func TestCalendarNearestDay(t *testing.T) {
	setLocalZone(t, "Europe/Berlin")
	db := openCalendarDB(t)
	// The zone at each of these is not the one around the day asked about.
	if err := db.Exec(`INSERT INTO notes (id, created_at, updated_at, meta) VALUES
		(1, '2019-07-31 22:30:00+00:00', '2019-07-31 22:30:00+00:00', '{"due":"2019-02-30"}'),
		(2, '2018-01-15 12:00:00+00:00', '2018-01-16 12:00:00+00:00', '{"due":"2018-05-01T09:00"}'),
		(3, '2031-12-31 23:30:00+00:00', '2031-12-31 23:30:00+00:00', '{"due":"2030-01-02"}'),
		(4, '2035-01-01 12:00:00+00:00', '2035-01-01 12:00:00+00:00', '{"due":"0001-01-01"}')`).Error; err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ source, before, after string }{
		{"created", "2019-08-01", "2032-01-01"},
		{"updated", "2018-01-16", ""},
		{"meta.due", "2018-05-01", "2030-01-02"}, // there is no 30 February 2019
		{"meta.none", "", ""},
		{"startDate", "", ""},
	} {
		for _, side := range []struct {
			after bool
			day   string
			want  string
		}{{false, "2026-03-01", tc.before}, {true, "2026-03-31", tc.after}} {
			got, ok, err := mustCalendarDate(t, tc.source).Nearest(db.Table("notes"), calendarDay(t, side.day), side.after)
			if err != nil {
				t.Fatalf("%s: %v", tc.source, err)
			}
			if ok != (side.want != "") || ok && got.Format(dateOnlyFormat) != side.want {
				t.Errorf("%s after=%t: got %v %t, want %q", tc.source, side.after, got, ok, side.want)
			}
		}
	}
	// Nothing lies outside the calendar's years.
	for _, after := range []bool{false, true} {
		day := CalendarFirstDay
		if after {
			day = CalendarLastDay
		}
		if got, ok, err := mustCalendarDate(t, "meta.due").Nearest(db.Table("notes"), day, after); ok || err != nil {
			t.Errorf("after=%t from the end of the calendar: %v %t %v", after, got, ok, err)
		}
	}
}
