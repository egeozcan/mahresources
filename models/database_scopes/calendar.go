package database_scopes

import (
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// CalendarDate is the date by which the calendar view places an entity on a
// day. Everything about a day goes through its Day expression: the grid groups
// by it and the list a day links to filters by it, so the two cannot disagree.
type CalendarDate struct {
	// Name is the source as the URL spells it: created, updated, startDate,
	// endDate or meta.<path>.
	Name string

	table string
	// column holds an instant, or, for startDate and endDate, the clock time a
	// person typed, stored as if it were UTC. It is empty for a metadata date.
	column string
	typed  bool
	path   []string
}

// Calendar years, as in the [calendar] shortcode.
var (
	CalendarFirstDay = time.Date(1000, 1, 1, 0, 0, 0, 0, time.UTC)
	CalendarLastDay  = time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)
)

// ParseCalendarDate reads a date source for a table (resources, notes or
// groups). Dots in a metadata name reach nested keys, as they do in MetaQuery.
func ParseCalendarDate(table, raw string) (CalendarDate, bool) {
	d := CalendarDate{Name: raw, table: table}
	switch raw {
	case "created":
		d.column = table + ".created_at"
	case "updated":
		d.column = table + ".updated_at"
	case "startDate", "endDate":
		if table != "notes" {
			return CalendarDate{}, false
		}
		d.column, d.typed = "notes.start_date", true
		if raw == "endDate" {
			d.column = "notes.end_date"
		}
	default:
		keys, ok := strings.CutPrefix(raw, "meta.")
		if !ok || LikeTermIsUnmatchable(keys) {
			return CalendarDate{}, false
		}
		d.path = strings.Split(keys, ".")
		for _, key := range d.path {
			// A quoted SQLite JSON path has no escape for these two.
			if strings.TrimSpace(key) == "" || strings.ContainsAny(key, `"\`) {
				return CalendarDate{}, false
			}
		}
	}
	return d, true
}

// IsMeta reports whether the date is a metadata value.
func (d CalendarDate) IsMeta() bool { return d.path != nil }

// ID is the id column of the table the date belongs to.
func (d CalendarDate) ID() string { return d.table + ".id" }

// location is the zone in which the column's date is read: the server's for an
// instant, UTC for a typed clock time.
func (d CalendarDate) location() *time.Location {
	if d.typed {
		return time.UTC
	}
	return time.Local
}

// ParseCalendarDay reads YYYY-MM-DD within the calendar's years.
func ParseCalendarDay(raw string) (time.Time, bool) {
	day, err := time.Parse(dateOnlyFormat, raw)
	if err != nil || day.Before(CalendarFirstDay) {
		return time.Time{}, false
	}
	return day, true
}

// postgresDate matches text that starts with a date that exists. Casting would
// fail the whole statement on one that does not.
const postgresDate = "^([0-9]{4}-(0[13578]|1[02])-(0[1-9]|[12][0-9]|3[01])" +
	"|[0-9]{4}-(0[469]|11)-(0[1-9]|[12][0-9]|30)" +
	"|[0-9]{4}-02-(0[1-9]|1[0-9]|2[0-8])" +
	"|([0-9]{2}(0[48]|[2468][048]|[13579][26])|([02468][048]|[13579][26])00)-02-29)([T ]|$)"

// Day is the SQL expression of the entity's day, YYYY-MM-DD, and NULL when it
// has none. first and last say which days must be exact: further than a day
// outside them an instant's day may be off by a clock change, which cannot
// carry it across either end.
func (d CalendarDate) Day(db *gorm.DB, first, last time.Time) clause.Expr {
	postgres := db.Config.Dialector.Name() == "postgres"
	if d.IsMeta() {
		// Text that starts with a date, alone or followed by a time. Anything else
		// in the key, a number, free text or the 30th of February, names no day.
		text := d.metaText(postgres)
		if postgres {
			return gorm.Expr("CASE WHEN ? ~ ? THEN substr(?, 1, 10) END", text, postgresDate, text)
		}
		// date() turns a day that does not exist into one that does.
		return gorm.Expr("CASE WHEN date(substr(?, 1, 10)) = substr(?, 1, 10) AND substr(?, 11, 1) IN ('', 'T', ' ') THEN substr(?, 1, 10) END",
			text, text, text, text)
	}

	from, to := calendarWindow(first, last)
	offset := d.offsetSeconds(from, to, postgres)
	if postgres {
		return gorm.Expr(fmt.Sprintf("to_char(%s AT TIME ZONE 'UTC' + make_interval(secs => %s), 'YYYY-MM-DD')", d.column, offset))
	}
	return gorm.Expr(fmt.Sprintf("strftime('%%Y-%%m-%%d', %s, %s || ' seconds')", d.column, offset))
}

// metaText is the text of the metadata value.
func (d CalendarDate) metaText(postgres bool) clause.Expr {
	if postgres {
		vars := make([]any, len(d.path))
		for i, key := range d.path {
			vars[i] = key
		}
		marks := strings.TrimSuffix(strings.Repeat("?, ", len(d.path)), ", ")
		return gorm.Expr(`jsonb_extract_path_text(`+d.table+`.meta, `+marks+`) COLLATE "C"`, vars...)
	}
	return gorm.Expr("json_extract("+d.table+".meta, ?)", `$."`+strings.Join(d.path, `"."`)+`"`)
}

// Order sorts the entities of one day by the time the date carries.
func (d CalendarDate) Order(db *gorm.DB) clause.Expr {
	postgres := db.Config.Dialector.Name() == "postgres"
	switch {
	case d.IsMeta():
		return d.metaText(postgres)
	case postgres:
		return gorm.Expr(d.column)
	}
	return gorm.Expr("julianday(" + d.column + ")")
}

// Between is a scope keeping the entities whose day is in [first, last].
func (d CalendarDate) Between(first, last time.Time) func(db *gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		from, to := calendarWindow(first, last)
		db = d.columnBefore(d.columnFrom(d.edited(db), from), to)
		return db.Where("? BETWEEN ? AND ?", d.Day(db, first, last), first.Format(dateOnlyFormat), last.Format(dateOnlyFormat))
	}
}

// Nearest reads the day closest to day, before it or after it, on which the
// query db has an entity. ok is false when there is none.
func (d CalendarDate) Nearest(db *gorm.DB, day time.Time, after bool) (found time.Time, ok bool, err error) {
	db = d.edited(db).Limit(1)
	from, to := calendarWindow(day, day)
	expr, direction := d.Day(db, day, day), " DESC"
	if after {
		direction = " ASC"
		db = d.columnFrom(db, from).Where("? > ?", expr, day.Format(dateOnlyFormat))
	} else {
		db = d.columnBefore(d.columnFrom(db, CalendarFirstDay), to).Where("? < ?", expr, day.Format(dateOnlyFormat))
	}
	if d.IsMeta() {
		var rows []struct{ Day string }
		err = db.Select("? AS day", expr).Order("day" + direction).Find(&rows).Error
		if err != nil || len(rows) == 0 {
			return time.Time{}, false, err
		}
		found, err = time.Parse(dateOnlyFormat, rows[0].Day)
		return found, err == nil, err
	}
	// The expression is exact only around day, so read the instant itself.
	var at []time.Time
	if err = db.Order(d.column+direction).Pluck(d.column, &at).Error; err != nil || len(at) == 0 {
		return time.Time{}, false, err
	}
	local := at[0].In(d.location())
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC), true, nil
}

// edited leaves out the rows that an updated date does not count: those not
// edited since they were created, as on the timeline.
func (d CalendarDate) edited(db *gorm.DB) *gorm.DB {
	if d.Name != "updated" {
		return db
	}
	return InstantAfter(d.column, d.table+".created_at")(db)
}

// columnFrom and columnBefore bound the bare timestamp column, so that an index
// finds the few rows whose day has to be worked out, and the bare metadata text,
// which is one comparison where working out the day is six. The day decides;
// these only have to be wide enough (see calendarWindow).
func (d CalendarDate) columnFrom(db *gorm.DB, from time.Time) *gorm.DB {
	return db.Where("? >= ?", d.stored(db), d.columnBound(db, from))
}

func (d CalendarDate) columnBefore(db *gorm.DB, to time.Time) *gorm.DB {
	return db.Where("? < ?", d.stored(db), d.columnBound(db, to))
}

// stored is the value as it is stored: the column, or the metadata text.
func (d CalendarDate) stored(db *gorm.DB) clause.Expr {
	if d.IsMeta() {
		return d.metaText(db.Config.Dialector.Name() == "postgres")
	}
	return gorm.Expr(d.column)
}

func (d CalendarDate) columnBound(db *gorm.DB, day time.Time) any {
	switch {
	case db.Config.Dialector.Name() == "postgres" && !d.IsMeta():
		return day
	case day.Year() > 9999:
		return "9999-12-32" // a year of five digits would sort below every date
	}
	return day.Format(dateOnlyFormat)
}

// calendarWindow is a span of instants that holds every stored form of the days
// [first, last]. The day of an instant is at most fourteen hours from its UTC
// date, and SQLite's stored text is a clock time in yet another offset, so two
// days on each side are enough.
func calendarWindow(first, last time.Time) (from, to time.Time) {
	return first.AddDate(0, 0, -2), last.AddDate(0, 0, 3)
}

// offsetSeconds is the SQL for how far the column's zone is ahead of UTC, for
// instants between from and to: a number, or a CASE over the clock changes in
// between.
func (d CalendarDate) offsetSeconds(from, to time.Time, postgres bool) string {
	epoch := "CAST(strftime('%s', " + d.column + ") AS INTEGER)"
	if postgres {
		epoch = "extract(epoch FROM " + d.column + ")"
	}
	var cases strings.Builder
	for at := from.In(d.location()); ; {
		_, offset := at.Zone()
		_, until := at.ZoneBounds()
		if until.IsZero() || !until.Before(to) {
			if cases.Len() == 0 {
				return fmt.Sprintf("(%d)", offset)
			}
			return fmt.Sprintf("(CASE%s ELSE %d END)", cases.String(), offset)
		}
		fmt.Fprintf(&cases, " WHEN %s < %d THEN %d", epoch, until.Unix(), offset)
		at = until
	}
}

// ApplyCalendarDay applies the CalendarDate and CalendarDay filters, the day a
// calendar cell links to. CalendarDate alone is the calendar view's own state
// and narrows nothing. A day that cannot be read, or without a date to read it
// by, is refused rather than ignored: ignoring it would list every row under
// the day's heading.
func ApplyCalendarDay(db *gorm.DB, table, date, day string) *gorm.DB {
	if day == "" {
		return db
	}
	source, ok := ParseCalendarDate(table, date)
	if !ok {
		_ = db.AddError(fmt.Errorf("%w: CalendarDate=%q is not a date of these %s (expected created, updated%s or meta.<key>)",
			ErrInvalidDateFilter, date, table, map[bool]string{true: ", startDate, endDate"}[table == "notes"]))
		return db
	}
	at, ok := ParseCalendarDay(day)
	if !ok {
		_ = db.AddError(fmt.Errorf("%w: CalendarDay=%q is not a valid date (expected YYYY-MM-DD)", ErrInvalidDateFilter, day))
		return db
	}
	return source.Between(at, at)(db)
}
