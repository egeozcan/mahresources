package mrql

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
)

// dateNow is a Tuesday.
var dateNow = time.Date(2026, 7, 14, 10, 0, 0, 0, time.UTC)

// seedDates replaces the seeded rows. Resource 9 has no created date, and only
// resources 1 to 5 and 10 hold a date in meta.due.
func seedDates(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, table := range []string{"resources", "notes", "groups"} {
		if err := db.Exec("DELETE FROM " + table).Error; err != nil {
			t.Fatal(err)
		}
	}
	at := func(s string) time.Time {
		v, err := time.Parse("2006-01-02 15:04:05.999", s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	top, child := uint(100), uint(101)
	for _, g := range []testGroup{
		{ID: top, Name: "top", CreatedAt: at("2026-07-14 12:00:00"), Meta: `{"due":"2026-07-14"}`},
		{ID: child, Name: "child", OwnerID: &top, CreatedAt: at("2026-07-20 12:00:00"), Meta: `{"due":"2026-07-20"}`},
		{ID: 102, Name: "undated", OwnerID: &top, CreatedAt: at("2026-05-01 12:00:00"), Meta: `{"due":"soon"}`},
	} {
		if err := db.Create(&g).Error; err != nil {
			t.Fatal(err)
		}
	}
	undated := uint(102)
	for _, r := range []testResource{
		{ID: 1, OwnerID: &top, CreatedAt: at("2026-07-14 00:00:00"), Meta: `{"due":"2026-07-14"}`},
		{ID: 2, OwnerID: &undated, CreatedAt: at("2026-07-14 23:59:59.5"), Meta: `{"due":"2026-07-14T09:00"}`},
		{ID: 3, CreatedAt: at("2026-07-13 23:59:59.9"), Meta: `{"due":"2026-07-14 15:00"}`},
		{ID: 4, OwnerID: &child, CreatedAt: at("2026-07-15 00:00:00"), Meta: `{"due":"2026-07-13"}`},
		{ID: 5, CreatedAt: at("2026-06-30 23:59:00"), Meta: `{"due":"2026-07-21"}`},
		{ID: 6, CreatedAt: at("2026-08-01 00:00:00"), Meta: `{"due":20260714}`},
		{ID: 7, CreatedAt: at("2025-12-31 23:59:59"), Meta: `{"due":"soon"}`},
		{ID: 8, CreatedAt: at("2026-01-01 00:00:00"), Meta: `{}`},
		{ID: 9, CreatedAt: at("2026-07-14 12:00:00"), Meta: `{"due":null}`},
		{ID: 10, CreatedAt: at("2024-02-29 12:00:00"), Meta: `{"due":"2026-07-14T10:00:00Z"}`},
	} {
		r.UpdatedAt = r.CreatedAt
		if err := db.Create(&r).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Exec("UPDATE resources SET created_at = NULL WHERE id = 9").Error; err != nil {
		t.Fatal(err)
	}
}

func dateIDs(t *testing.T, db *gorm.DB, q *Query, opts TranslateOptions) []uint {
	t.Helper()
	if err := Validate(q); err != nil {
		t.Fatalf("%s: validate: %v", q.Source, err)
	}
	tx, err := TranslateWithOptions(q, db.Session(&gorm.Session{NewDB: true}), opts)
	if err != nil {
		t.Fatalf("%s: translate: %v", q.Source, err)
	}
	var ids []uint
	if err := tx.Pluck("id", &ids).Error; err != nil {
		t.Fatalf("%s: %v", q.Source, err)
	}
	slices.Sort(ids)
	return ids
}

func filterIDs(t *testing.T, db *gorm.DB, filter string, opts TranslateOptions) []uint {
	t.Helper()
	q, err := ParseFilter(EntityResource, filter)
	if err != nil {
		t.Fatalf("%s: parse: %v", filter, err)
	}
	return dateIDs(t, db, q, opts)
}

func runDateOperands(t *testing.T, db *gorm.DB) {
	seedDates(t, db)
	opts := TranslateOptions{Now: dateNow}
	for _, c := range []struct {
		filter string
		want   []uint
	}{
		// A typed day, month and year on a datetime field.
		{`created = "2026-07-14"`, []uint{1, 2}},
		{`created != "2026-07-14"`, []uint{3, 4, 5, 6, 7, 8, 10}},
		{`NOT created = "2026-07-14"`, []uint{3, 4, 5, 6, 7, 8, 10}},
		{`created >= "2026-07-14"`, []uint{1, 2, 4, 6}},
		{`created > "2026-07-14"`, []uint{4, 6}},
		{`created <= "2026-07-14"`, []uint{1, 2, 3, 5, 7, 8, 10}},
		{`created < "2026-07-14"`, []uint{3, 5, 7, 8, 10}},
		{`created = "2026-07"`, []uint{1, 2, 3, 4}},
		{`created > "2026-07"`, []uint{6}},
		{`created <= "2026-06"`, []uint{5, 7, 8, 10}},
		{`created = "2024-02"`, []uint{10}},
		{`created = "2024-02-29"`, []uint{10}},
		{`created > "2024-02-28"`, []uint{1, 2, 3, 4, 5, 6, 7, 8, 10}},
		{`created = "2026"`, []uint{1, 2, 3, 4, 5, 6, 8}},
		{`created != "2026"`, []uint{7, 10}},
		{`created <= "2025"`, []uint{7, 10}},
		{`created BETWEEN "2026-06" AND "2026-07-13"`, []uint{3, 5}},
		{`created NOT BETWEEN "2026-06" AND "2026-07-13"`, []uint{1, 2, 4, 6, 7, 8, 10}},
		{`created IN ("2026-07-14", "2025", "2024-02-29")`, []uint{1, 2, 7, 10}},
		{`created NOT IN ("2026-07-14", "2025", "2024-02-29")`, []uint{3, 4, 5, 6, 8}},
		{`created IN ("2026-07-14") OR name = "x" AND created < "2024"`, []uint{1, 2}},
		{`created = "2026-07-14" AND id = 2`, []uint{2}},
		{`created = "9999"`, nil},
		{`created <= "9999"`, []uint{1, 2, 3, 4, 5, 6, 7, 8, 10}},
		{`created != "9999-12-31"`, []uint{1, 2, 3, 4, 5, 6, 7, 8, 10}},
		{`created > "9999-12"`, nil},
		{`NOT created > "9999-12"`, []uint{1, 2, 3, 4, 5, 6, 7, 8, 10}},
		// A literal with a time is an instant, with a T or a space.
		{`created >= "2026-07-14T10:00:00" AND created < "2026-07-15"`, []uint{2}},
		{`created >= "2026-07-14 10:00:00" AND created < "2026-07-15"`, []uint{2}},

		// Named periods on a datetime field.
		{`created = TODAY()`, []uint{1, 2}},
		{`created != TODAY()`, []uint{3, 4, 5, 6, 7, 8, 10}},
		{`created = yesterday()`, []uint{3}},
		{`created = TOMORROW()`, []uint{4}},
		{`created = THIS_WEEK()`, []uint{1, 2, 3, 4}},
		{`created <= LAST_WEEK()`, []uint{5, 7, 8, 10}},
		{`created >= NEXT_WEEK()`, []uint{6}},
		{`created = THIS_MONTH()`, []uint{1, 2, 3, 4}},
		{`created = LAST_MONTH()`, []uint{5}},
		{`created = NEXT_MONTH()`, []uint{6}},
		{`created = THIS_YEAR()`, []uint{1, 2, 3, 4, 5, 6, 8}},
		{`created = LAST_YEAR()`, []uint{7}},
		{`created > THIS_YEAR()`, nil},
		{`created < NEXT_YEAR()`, []uint{1, 2, 3, 4, 5, 6, 7, 8, 10}},
		{`created BETWEEN LAST_MONTH() AND YESTERDAY()`, []uint{3, 5}},
		{`created IN (YESTERDAY(), LAST_YEAR())`, []uint{3, 7}},
		{`created >= START_OF_DAY()`, []uint{1, 2, 4, 6}},

		// Relative dates are instants on a datetime field.
		{`created > -14d AND created < +0d`, []uint{1, 3, 5}},
		{`created >= +1d`, []uint{6}},
		{`created < +2w AND created > NOW()`, []uint{2, 4}},
		{`created < +99999999999y`, []uint{1, 2, 3, 4, 5, 6, 7, 8, 10}},
		{`created > -99999999y`, []uint{1, 2, 3, 4, 5, 6, 7, 8, 10}},

		// Named periods on a meta key: text dates only.
		{`meta.due = TODAY()`, []uint{1, 2, 3, 10}},
		{`meta.due != TODAY()`, []uint{4, 5}},
		{`NOT meta.due = TODAY()`, []uint{4, 5}},
		{`meta.due < TODAY()`, []uint{4}},
		{`meta.due <= TODAY()`, []uint{1, 2, 3, 4, 10}},
		{`meta.due > TODAY()`, []uint{5}},
		{`meta.due >= TODAY()`, []uint{1, 2, 3, 5, 10}},
		{`meta.due = NEXT_WEEK()`, []uint{5}},
		{`meta.due BETWEEN YESTERDAY() AND TODAY()`, []uint{1, 2, 3, 4, 10}},
		{`meta.due NOT BETWEEN YESTERDAY() AND TODAY()`, []uint{5}},
		{`meta.due IN (TODAY(), "SOON")`, []uint{1, 2, 3, 7, 10}},
		{`meta.due NOT IN (TODAY(), "soon")`, []uint{4, 5}},
		{`meta.due NOT IN (TODAY(), "2026-07-13")`, []uint{5}},
		{`meta.due IN (TODAY(), 20260714)`, []uint{1, 2, 3, 6, 10}},
		{`meta.due <= THIS_YEAR()`, []uint{1, 2, 3, 4, 5, 10}},
		// Relative dates and START_OF_*() name a day on a meta key.
		{`meta.due = +7d`, []uint{5}},
		{`meta.due = +1w`, []uint{5}},
		{`meta.due <= +7d`, []uint{1, 2, 3, 4, 5, 10}},
		{`meta.due < +7d`, []uint{1, 2, 3, 4, 10}},
		{`meta.due > +7d`, nil},
		{`meta.due = -1d`, []uint{4}},
		{`meta.due IN (-1d, +7d)`, []uint{4, 5}},
		{`meta.due = START_OF_DAY()`, []uint{1, 2, 3, 10}},
		{`meta.due = START_OF_WEEK()`, []uint{4}},
		{`meta.due > START_OF_WEEK()`, []uint{1, 2, 3, 5, 10}},
		{`meta.due < +9999y`, []uint{1, 2, 3, 4, 5, 10}},
		{`meta.due >= -9999y`, []uint{1, 2, 3, 4, 5, 10}},
		// NOW() is a moment for a value with a time, and the day for one without.
		{`meta.due < NOW()`, []uint{2, 4}},
		{`meta.due <= NOW()`, []uint{1, 2, 4}},
		{`meta.due > NOW()`, []uint{3, 5, 10}},
		{`meta.due >= NOW()`, []uint{1, 3, 5, 10}},
		{`meta.due = NOW()`, []uint{1}},
		{`meta.due != NOW()`, []uint{2, 3, 4, 5, 10}},
		{`meta.due IN (NOW())`, []uint{1}},
		{`meta.due NOT IN (NOW())`, []uint{2, 3, 4, 5, 10}},
		// A typed string on a meta key is plain text, as before.
		{`meta.due <= "2026-07-14" AND id != 6`, []uint{1, 4}},
		{`meta.due = "2026-07"`, nil},

		// Traversal and recursive leaves.
		{`owner.created = "2026-07-14"`, []uint{1}},
		{`owner.created <= "2026-07-14"`, []uint{1, 2}},
		{`owner.created > "2026-07"`, nil},
		{`owner.created = NEXT_WEEK()`, []uint{4}},
		{`owner.parent.created = TODAY()`, []uint{2, 4}},
		{`owner.children.created = "2026-07-20"`, []uint{1}},
		{`owner.meta.due = TODAY()`, []uint{1}},
		{`owner.meta.due > NOW()`, []uint{4}},
		{`owner.parent.meta.due <= +0d`, []uint{2, 4}},
		{`ancestors.created = "2026-07-14"`, []uint{2, 4}},
		{`ancestors.created > TODAY()`, nil},
		{`ancestors.meta.due = TODAY()`, []uint{2, 4}},
	} {
		if got := filterIDs(t, db, c.filter, opts); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.filter, got, c.want)
		}
	}

	// A negated relation keeps its usual meaning: a row without the relation
	// matches != too.
	if got := filterIDs(t, db, `owner.created != TODAY()`, opts); !slices.Equal(got, []uint{2, 3, 4, 5, 6, 7, 8, 9, 10}) {
		t.Errorf("owner.created != TODAY(): got %v", got)
	}
	// "undated" holds no date: it is not one that differs from today.
	if got := filterIDs(t, db, `owner.meta.due != TODAY()`, opts); slices.Contains(got, 1) || slices.Contains(got, 2) || !slices.Contains(got, 4) {
		t.Errorf("owner.meta.due != TODAY(): got %v", got)
	}

	// The last day there is still ends after its own times.
	if err := db.Exec("UPDATE resources SET meta = '{\"due\":\"9999-12-31T10:00\"}' WHERE id = 8").Error; err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{`meta.due = +9999y`, `meta.due >= +9999y`, `meta.due <= +9999y AND id = 8`} {
		if got := filterIDs(t, db, f, opts); !slices.Equal(got, []uint{8}) {
			t.Errorf("%s: got %v, want [8]", f, got)
		}
	}
	if err := db.Exec("UPDATE resources SET meta = '{}' WHERE id = 8").Error; err != nil {
		t.Fatal(err)
	}

	runDatePartition(t, db, opts)
	runDateParams(t, db, opts)
	runDateAggregates(t, db, opts)

	// A confined user's traversal does not see a group outside the subtree.
	confined := TranslateOptions{Now: dateNow, VisibleRootID: 101, ScopeGroupID: 101}
	if got := filterIDs(t, db, `owner.created = "2026-07-20"`, confined); !slices.Equal(got, []uint{4}) {
		t.Errorf("confined, own group: got %v", got)
	}
	for _, f := range []string{`owner.parent.created = TODAY()`, `ancestors.created = "2026-07-14"`, `ancestors.meta.due = TODAY()`} {
		if got := filterIDs(t, db, f, confined); len(got) != 0 {
			t.Errorf("confined, %s: got %v, want none", f, got)
		}
	}
}

// runDatePartition: for every date value, <, = and > split the rows that have
// a date into three parts, and !=, <= and >= are their unions. NOW() on a meta
// key is left out: there a day without a time is neither before nor after it.
func runDatePartition(t *testing.T, db *gorm.DB, opts TranslateOptions) {
	ids := func(field, op, value string) map[uint]bool {
		out := map[uint]bool{}
		for _, id := range filterIDs(t, db, field+" "+op+" "+value, opts) {
			out[id] = true
		}
		return out
	}
	count := map[string]int{"created": 9, "meta.due": 6}
	values := map[string][]string{
		"created":  {`"2026-07-14"`, `"2026-07"`, `"2026"`, `"9999"`, `"0001"`},
		"meta.due": {"+7d", "-1d", "-3m", "START_OF_WEEK()", "START_OF_YEAR()", "+9999y"},
	}
	for name := range periodFunctions {
		values["created"] = append(values["created"], name+"()")
		values["meta.due"] = append(values["meta.due"], name+"()")
	}
	for field, list := range values {
		for _, v := range list {
			lt, eq, gt := ids(field, "<", v), ids(field, "=", v), ids(field, ">", v)
			if len(lt)+len(eq)+len(gt) != count[field] {
				t.Errorf("%s %s: < = > give %v %v %v", field, v, lt, eq, gt)
			}
			for op, parts := range map[string][2]map[uint]bool{"!=": {lt, gt}, "<=": {lt, eq}, ">=": {gt, eq}} {
				got := ids(field, op, v)
				if len(got) != len(parts[0])+len(parts[1]) {
					t.Errorf("%s %s %s: got %v, want %v and %v", field, op, v, got, parts[0], parts[1])
				}
				for id := range got {
					if !parts[0][id] && !parts[1][id] {
						t.Errorf("%s %s %s: unexpected %d", field, op, v, id)
					}
				}
			}
		}
	}
}

// runDateParams: a bound value means what the same text means in the query.
func runDateParams(t *testing.T, db *gorm.DB, opts TranslateOptions) {
	for _, c := range []struct {
		filter string
		value  any
		want   []uint
	}{
		{`created <= $d`, "2026-07-14", []uint{1, 2, 3, 5, 7, 8, 10}},
		{`created = $d`, "2026-07", []uint{1, 2, 3, 4}},
		{`created = $d`, "TODAY()", []uint{1, 2}},
		{`created IN ($d)`, "2025", []uint{7}},
		{`created = $d`, "2025", []uint{7}},
		{`owner.created < $d`, "2027", []uint{1, 2, 4}},
		{`created >= $d`, "+1d", []uint{6}},
		{`meta.due = $d`, "+7d", []uint{5}},
		{`meta.due <= $d`, "TODAY()", []uint{1, 2, 3, 4, 10}},
		{`meta.due <= $d AND id != 6`, "2026-07-14", []uint{1, 4}},
		{`owner.created = $d`, "2026-07-14", []uint{1}},
	} {
		q := mustParse(t, c.filter)
		q.EntityType = EntityResource
		if err := BindParams(q, map[string]any{"d": c.value}); err != nil {
			t.Fatalf("%s with %v: %v", c.filter, c.value, err)
		}
		if got := dateIDs(t, db, q, opts); !slices.Equal(got, c.want) {
			t.Errorf("%s with %v: got %v, want %v", c.filter, c.value, got, c.want)
		}
	}
}

func dateRows(t *testing.T, db *gorm.DB, query string, opts TranslateOptions) []map[string]any {
	t.Helper()
	q := mustParse(t, query)
	if err := Validate(q); err != nil {
		t.Fatalf("%s: validate: %v", query, err)
	}
	q.EntityType = ExtractEntityType(q)
	result, err := TranslateGroupBy(q, db.Session(&gorm.Session{NewDB: true}), opts)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	derefRows(result.Rows)
	return result.Rows
}

func runDateAggregates(t *testing.T, db *gorm.DB, opts TranslateOptions) {
	for query, want := range map[string]float64{
		`type = resource COUNT_IF(created = "2026-07-14") AS n`:               2,
		`type = resource COUNT_IF(created <= "2026-07-14") AS n`:              7,
		`type = resource COUNT_IF(created = LAST_MONTH()) AS n`:               1,
		`type = resource COUNT_IF(meta.due < NOW()) AS n`:                     2,
		`type = resource COUNT_IF(meta.due = +7d OR meta.due = TODAY()) AS n`: 5,
		`type = resource COUNT_IF(owner.created = "2026-07-14") AS n`:         1,
	} {
		rows := dateRows(t, db, query, opts)
		if len(rows) != 1 || asFloat(t, rows[0]["n"]) != want {
			t.Errorf("%s: got %v, want %v", query, rows, want)
		}
	}
	// id is the group key, so each bucket holds one row.
	for having, want := range map[string]int{
		`MAX(created) <= "2026-07-14"`:         7,
		`MAX(created) = "2026-07"`:             4,
		`MIN(created) > "2026-07-14"`:          2,
		`MIN(created) = TODAY()`:               2,
		`NOT MIN(created) = TODAY()`:           7,
		`MIN(created) >= +1d`:                  1,
		`MAX(meta.due) = +7d`:                  1,
		`MAX(meta.due) <= TODAY()`:             5,
		`MAX(meta.due) < NOW()`:                2,
		`MAX(meta.due) != TODAY()`:             2,
		`COUNT_IF(created = "2026-07-14") > 0`: 2,
	} {
		query := `type = resource GROUP BY id COUNT() HAVING ` + having
		if rows := dateRows(t, db, query, opts); len(rows) != want {
			t.Errorf("%s: got %d buckets, want %d", query, len(rows), want)
		}
	}
}

func TestDateOperands(t *testing.T) { runDateOperands(t, setupTestDB(t)) }

// Every date value of one query reads the same clock.
func TestDatesShareOneClock(t *testing.T) {
	db := setupTestDB(t)
	q := mustParse(t, `type = resource AND created >= -1d AND created <= NOW() AND meta.due < NOW()`)
	if err := Validate(q); err != nil {
		t.Fatal(err)
	}
	tx, err := Translate(q, db)
	if err != nil {
		t.Fatal(err)
	}
	vars := tx.Session(&gorm.Session{DryRun: true}).Find(&[]testResource{}).Statement.Vars
	from, to := vars[0].(time.Time), vars[1].(time.Time)
	if !from.AddDate(0, 0, 1).Equal(to) || vars[2] != to.Format("2006-01-02T15:04:05") {
		t.Errorf("clock read more than once: %v", vars)
	}
}

func TestNamedPeriods(t *testing.T) {
	for _, c := range []struct{ now, name, start, next string }{
		{"2026-07-14", "TODAY", "2026-07-14", "2026-07-15"},
		{"2026-02-28", "TOMORROW", "2026-03-01", "2026-03-02"},
		{"2024-02-28", "TOMORROW", "2024-02-29", "2024-03-01"},
		{"2026-01-01", "YESTERDAY", "2025-12-31", "2026-01-01"},
		{"2026-07-12", "THIS_WEEK", "2026-07-06", "2026-07-13"}, // a Sunday
		{"2026-07-13", "THIS_WEEK", "2026-07-13", "2026-07-20"}, // a Monday
		{"2026-07-13", "LAST_WEEK", "2026-07-06", "2026-07-13"},
		{"2026-12-30", "NEXT_WEEK", "2027-01-04", "2027-01-11"},
		{"2026-03-31", "LAST_MONTH", "2026-02-01", "2026-03-01"},
		{"2026-01-31", "NEXT_MONTH", "2026-02-01", "2026-03-01"},
		{"2026-12-31", "NEXT_MONTH", "2027-01-01", "2027-02-01"},
		{"2026-01-31", "THIS_MONTH", "2026-01-01", "2026-02-01"},
		{"2024-02-29", "LAST_YEAR", "2023-01-01", "2024-01-01"},
		{"2024-02-29", "THIS_YEAR", "2024-01-01", "2025-01-01"},
		{"2024-02-29", "NEXT_YEAR", "2025-01-01", "2026-01-01"},
	} {
		now, _ := time.Parse(isoDate, c.now)
		for _, hour := range []int{0, 23} {
			p, ok := namedPeriod(c.name, now.Add(time.Duration(hour)*time.Hour))
			if !ok || p.start.Format(isoDate) != c.start || p.next.Format(isoDate) != c.next {
				t.Errorf("%s on %s: got %v to %v", c.name, c.now, p.start, p.next)
			}
		}
	}
}

// Days are calendar days: one with a clock change is 23 or 25 hours long, and
// one whose midnight does not exist starts at the first instant that does.
func TestPeriodsAcrossClockChanges(t *testing.T) {
	for _, c := range []struct {
		zone, now string
		hours     float64
		start     string
	}{
		{"Europe/Berlin", "2026-03-29 12:00", 23, "2026-03-29T00:00:00+01:00"},
		{"Europe/Berlin", "2026-10-25 02:30", 25, "2026-10-25T00:00:00+02:00"},
		{"America/New_York", "2026-03-08 12:00", 23, "2026-03-08T00:00:00-05:00"},
		{"America/Sao_Paulo", "2018-11-04 12:00", 23, "2018-11-04T01:00:00-02:00"},
		{"Asia/Beirut", "2021-03-28 12:00", 23, "2021-03-28T01:00:00+03:00"},
	} {
		loc, err := time.LoadLocation(c.zone)
		if err != nil {
			t.Fatal(err)
		}
		now, err := time.ParseInLocation("2006-01-02 15:04", c.now, loc)
		if err != nil {
			t.Fatal(err)
		}
		p, _ := namedPeriod("TODAY", now)
		start, next := dayStart(p.start, loc), dayStart(p.next, loc)
		if start.Format(time.RFC3339) != c.start || next.Sub(start).Hours() != c.hours {
			t.Errorf("%s %s: starts %s, %v hours", c.zone, c.now, start.Format(time.RFC3339), next.Sub(start).Hours())
		}
		got, err := resolveFunction(&FuncCall{Name: "START_OF_DAY()"}, now)
		if err != nil || !got.Equal(start) {
			t.Errorf("%s START_OF_DAY(): %v, %v", c.zone, got, err)
		}
	}
}

// SQLite stores a timestamp as text in the zone it was written in. Both ends of
// a day fall where that zone's clock shows midnight, in winter and in summer.
func TestDatesOnStoredLocalText(t *testing.T) {
	db := setupTestDB(t)
	if err := db.Exec("DELETE FROM resources").Error; err != nil {
		t.Fatal(err)
	}
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	for id, at := range map[uint]time.Time{
		1: time.Date(2026, 3, 28, 23, 59, 59, 999999999, berlin),
		2: time.Date(2026, 3, 29, 0, 0, 0, 0, berlin),
		3: time.Date(2026, 3, 29, 23, 59, 59, 0, berlin),
		4: time.Date(2026, 3, 30, 0, 0, 0, 0, berlin),
	} {
		if err := db.Create(&testResource{ID: id, CreatedAt: at, UpdatedAt: at, Meta: `{}`}).Error; err != nil {
			t.Fatal(err)
		}
	}
	opts := TranslateOptions{Now: time.Date(2026, 3, 29, 12, 0, 0, 0, berlin)}
	for filter, want := range map[string][]uint{
		`created = "2026-03-29"`:                        {2, 3},
		`created = TODAY()`:                             {2, 3},
		`created > "2026-03-29"`:                        {4},
		`created <= YESTERDAY()`:                        {1},
		`created >= START_OF_DAY() AND created < +1d`:   {2, 3, 4},
		`created BETWEEN "2026-03-28" AND "2026-03-29"`: {1, 2, 3},
	} {
		if got := filterIDs(t, db, filter, opts); !slices.Equal(got, want) {
			t.Errorf("%s: got %v, want %v", filter, got, want)
		}
	}
}

func TestResolveRelativeDateAmounts(t *testing.T) {
	at := func(s string) time.Time { v, _ := time.Parse(isoDate, s); return v }
	for _, c := range []struct{ now, literal, want string }{
		{"2026-12-22", "+7d", "2026-12-29"},
		{"2026-12-22", "+2w", "2027-01-05"},
		{"2026-12-22", "-7d", "2026-12-15"},
		{"2024-02-29", "+1y", "2025-03-01"},
		{"2026-01-31", "+1m", "2026-03-03"},
		{"2026-03-31", "-1m", "2026-03-03"},
		{"2026-12-22", "+99999999999999m", "9999-12-31"},
		{"2026-12-22", "-9999y", "0001-01-01"},
	} {
		q := mustParse(t, "created > "+c.literal)
		rd := q.Where.(*ComparisonExpr).Value.(*RelDateLiteral)
		if got := resolveRelativeDate(rd, at(c.now)).Format(isoDate); got != c.want {
			t.Errorf("%s on %s: got %s, want %s", c.literal, c.now, got, c.want)
		}
	}
}

func TestDateErrors(t *testing.T) {
	const bad = ` is not a date; write "2026-07-14", "2026-07" or "2026"`
	for _, c := range []struct{ query, want, at string }{
		{`created = "2026-13"`, `"2026-13"` + bad, `"2026-13"`},
		{`created > "2026-02-29"`, `"2026-02-29"` + bad, `"2026-02-29"`},
		{`created > "2026-2-3"`, `"2026-2-3"` + bad, `"2026-2-3"`},
		{`created > "0000"`, `"0000"` + bad, `"0000"`},
		{`created > "2026-02-30T10:00"`, `"2026-02-30T10:00"` + bad, `"2026-02-30T10:00"`},
		{`created IN ("2026", "2026-00")`, `"2026-00"` + bad, `"2026-00"`},
		{`created BETWEEN "2026" AND "2026-1"`, `"2026-1"` + bad, `"2026-1"`},
		{`owner.created = "2026-13"`, `"2026-13"` + bad, `"2026-13"`},
		{`ancestors.updated = "2026-13"`, `"2026-13"` + bad, `"2026-13"`},
		{`created = TODAY`, `TODAY needs parentheses: TODAY()`, `TODAY`},
		{`created IN (today)`, `TODAY needs parentheses: TODAY()`, `today`},
		{`created = TODAY(1)`, `TODAY takes nothing in its parentheses; write TODAY()`, `TODAY`},
		{`created = LAST_QUARTER()`, `unknown function LAST_QUARTER(); the date functions are NOW(), LAST_MONTH(), LAST_WEEK(), LAST_YEAR(), NEXT_MONTH(), NEXT_WEEK(), NEXT_YEAR(), START_OF_DAY(), START_OF_MONTH(), START_OF_WEEK(), START_OF_YEAR(), THIS_MONTH(), THIS_WEEK(), THIS_YEAR(), TODAY(), TOMORROW(), YESTERDAY()`, `LAST_QUARTER`},
		{`fileSize = TODAY()`, `field "fileSize" is numeric but got a non-numeric value`, `TODAY()`},
		{`created = 2026`, `field "created" is a datetime`, `2026`},
		{`category = TODAY()`, `category takes a name in quotes or a numeric ID`, `TODAY()`},
		{`category > "Photos"`, `category has no order by name`, `"Photos"`},
		{`name = TODAY()`, `TODAY() is a date, but "name" is a string field`, `TODAY()`},
		{`tags = TODAY()`, `TODAY() is a date, but "tags" is a relation field`, `TODAY()`},
		{`name IN (TODAY())`, `TODAY() is a date, but "name" is a string field`, `TODAY()`},
		{`created ~ TODAY()`, `~ compares text and cannot take a date`, `TODAY()`},
		{`meta.due !~ +7d`, `!~ compares text and cannot take a date`, `+7d`},
		{`created > +7`, `"+7" needs a unit: +7d, +7w, +7m (months) or +7y`, `+7`},
		{`created > -7`, `"-7" needs a unit: -7d, -7w, -7m (months) or -7y`, `-7`},
		{`created > -6h`, `hours are not supported; the smallest unit is a day (d)`, `-6h`},
		{`created > +6H`, `hours are not supported; the smallest unit is a day (d)`, `+6H`},
		{`created.month = "2026-07"`, `in a filter use created = "2026-07"`, `created.month`},
		{`updated.week = "2026-07"`, `in a filter use updated = THIS_WEEK()`, `updated.week`},
	} {
		q, err := Parse("type = resource AND " + c.query)
		if err == nil {
			err = Validate(q)
		}
		if err == nil {
			t.Errorf("%s: no error", c.query)
			continue
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %q, want %q", c.query, err, c.want)
		}
		pos, length := -1, 0
		switch e := err.(type) {
		case *ParseError:
			pos, length = e.Pos, e.Length
		case *ValidationError:
			pos, length = e.Pos, e.Length
		}
		source := "type = resource AND " + c.query
		if got := source[pos : pos+length]; got != c.at {
			t.Errorf("%s: error marks %q, want %q", c.query, got, c.at)
		}
	}
	having := `type = resource GROUP BY id COUNT() HAVING MAX(created) > "2026-13"`
	if err := Validate(mustParse(t, having)); err == nil || !strings.Contains(err.Error(), bad) {
		t.Errorf("HAVING: %v", err)
	}

	// Free text and an empty parameter stay as they were.
	for _, query := range []string{
		`created > ""`, `created > "yesterday"`, `created ~ "2026-"`, `created !~ "2026-13"`,
		`meta.due = "2026-13"`, `name = "2026-13"`, `name = TODAY`, `created = "2026-07-14T10:00"`,
	} {
		if err := Validate(mustParse(t, "type = resource AND "+query)); err != nil {
			t.Errorf("%s: %v", query, err)
		}
	}
}

func TestAfterPeriodHints(t *testing.T) {
	for _, c := range []struct{ query, want, at string }{
		{`created > "2026-01-01"`, `> "2026-01-01" starts on 2 January; use >= to include 1 January`, `> "2026-01-01"`},
		{`created > "2026-01"`, `> "2026-01" starts on 1 February; use >= to include January`, `> "2026-01"`},
		{`created >  "2026"`, `> "2026" starts on 1 January 2027; use >= to include 2026`, `>  "2026"`},
		{`created > "2026-12-31"`, `> "2026-12-31" starts on 1 January 2027; use >= to include 31 December`, `> "2026-12-31"`},
		{`NOT (name = "a" OR owner.created > "2026-01-01")`, `> "2026-01-01" starts on 2 January; use >= to include 1 January`, `> "2026-01-01"`},
		{`name = "a" COUNT_IF(updated > "2026-01-01") AS n`, `> "2026-01-01" starts on 2 January; use >= to include 1 January`, `> "2026-01-01"`},
		{`name = "a" GROUP BY owner COUNT() HAVING MAX(created) > "2026-01-01"`, `> "2026-01-01" starts on 2 January; use >= to include 1 January`, `> "2026-01-01"`},
		{`notes.created > "2026-01-01"`, `> "2026-01-01" starts on 2 January; use >= to include 1 January`, `> "2026-01-01"`},
		{`notes.startDate > "2026"`, `> "2026" starts on 1 January 2027; use >= to include 2026`, `> "2026"`},
		{`notes.meta.due > "2026-01-01"`, "", ""},
		{`notes.name > "2026-01-01"`, "", ""},
		{`created >= "2026-01-01"`, "", ""},
		{`created > "2026-01-01T00:00"`, "", ""},
		{`created > TODAY()`, "", ""},
		{`created > -7d`, "", ""},
		{`created NOT BETWEEN "2026-01-01" AND "2026-02"`, "", ""},
		{`meta.due > "2026-01-01"`, "", ""},
		{`owner.meta.due > "2026-01-01"`, "", ""},
	} {
		source := "type = resource AND " + c.query
		q := shapesQuery(t, source)
		hints := afterPeriodHints(q)
		if c.want == "" {
			if len(hints) != 0 {
				t.Errorf("%s: unexpected %v", c.query, hints)
			}
			continue
		}
		if len(hints) != 1 || hints[0].Message != c.want || source[hints[0].Pos:hints[0].Pos+hints[0].Length] != c.at {
			t.Errorf("%s: got %+v, want %q at %q", c.query, hints, c.want, c.at)
		}
		if !slices.ContainsFunc(StaticHints(q), func(h Hint) bool { return h.Message == c.want }) {
			t.Errorf("%s: StaticHints does not carry the hint", c.query)
		}
	}
}

func TestQuotedFunctionHints(t *testing.T) {
	for _, c := range []struct{ query, want, at string }{
		{`created = "TODAY()"`, `did you mean TODAY()? in quotes it is text`, `"TODAY()"`},
		{`created >= "last_month"`, `did you mean LAST_MONTH()? in quotes it is text`, `"last_month"`},
		{`created IN ("2026", "TODAY()")`, `did you mean TODAY()? in quotes it is text`, `"TODAY()"`},
		{`meta.due = NOW`, `did you mean NOW()? NOW without parentheses is text`, `NOW`},
		{`meta.due < "TODAY()"`, `did you mean TODAY()? in quotes it is text`, `"TODAY()"`},
		{`owner.meta.due < "TODAY()"`, `did you mean TODAY()? in quotes it is text`, `"TODAY()"`},
		{`notes.startDate = "TODAY()"`, `did you mean TODAY()? in quotes it is text`, `"TODAY()"`},
		{`meta.when = "today"`, "", ""},
		{`meta.when ~ "NOW()"`, "", ""},
		{`meta.when = nowadays`, "", ""},
		{`name = "TODAY()"`, "", ""},
		{`created = TODAY()`, "", ""},
	} {
		source := "type = resource AND " + c.query
		hints := StaticHints(shapesQuery(t, source))
		if c.want == "" {
			if len(hints) != 0 {
				t.Errorf("%s: unexpected %v", c.query, hints)
			}
			continue
		}
		if len(hints) != 1 || hints[0].Message != c.want || source[hints[0].Pos:hints[0].Pos+hints[0].Length] != c.at {
			t.Errorf("%s: got %+v, want %q at %q", c.query, hints, c.want, c.at)
		}
	}

	// A branch of an OR is read on the type it names.
	const guarded = `(type = note AND startDate > "2026-01-01") OR (type = resource AND notes.created = "TODAY()")`
	q := mustParse(t, guarded)
	if err := Validate(q); err != nil {
		t.Fatal(err)
	}
	if hints := StaticHints(q); len(hints) != 2 {
		t.Errorf("%s: got %+v, want two hints", guarded, hints)
	}
}

func TestDateCompletion(t *testing.T) {
	values := func(query string) (out []string) {
		for _, s := range Complete(query, len(query)) {
			out = append(out, s.Value)
		}
		return out
	}
	for _, field := range []string{"created", "updated", "startDate", "endDate", "owner.created"} {
		query := "type = note AND " + field
		for _, op := range []string{">=", "<"} {
			got := values(fmt.Sprintf("%s %s ", query, op))
			for _, want := range []string{"-7d", "+7d", "+30d", "TODAY()", "LAST_WEEK()", "NEXT_YEAR()", "NOW()"} {
				if !slices.Contains(got, want) {
					t.Errorf("%s %s: no %s in %v", field, op, want, got)
				}
			}
		}
		for _, op := range []string{"=", "!=", "IN", "NOT IN"} {
			got := values(fmt.Sprintf("%s %s ", query, op))
			if len(got) == 0 || got[0] != "TODAY()" {
				t.Errorf("%s %s: got %v", field, op, got)
			}
		}
		operators := Complete(query+" ", len(query)+1)
		if operators[0].Value != "=" {
			t.Errorf("%s: first operator is %v", field, operators[0])
		}
		if i := slices.IndexFunc(operators, func(s Suggestion) bool { return s.Value == ">=" }); i < 0 || operators[i].Label != "since" {
			t.Errorf("%s: >= is not labelled: %v", field, operators)
		}
	}
	for _, query := range []string{"meta.due <= ", "meta.due = ", "owner.meta.due > "} {
		got := values(query)
		if got[0] != `"value"` || !slices.Contains(got, "+7d") || !slices.Contains(got, "+30d") || !slices.Contains(got, "TODAY()") {
			t.Errorf("%s: got %v", query, got)
		}
	}
	for _, query := range []string{"meta.due ~ ", "name = ", "owner.name = "} {
		if got := values(query); len(got) != 1 || got[0] != `"value"` {
			t.Errorf("%s: got %v", query, got)
		}
	}
	for _, s := range Complete("name ", 5) {
		if s.Label == "since" {
			t.Error("a string field has a date label")
		}
	}
	// Every name the completer offers is a function the lexer knows, and the
	// other way round.
	for name := range periodFunctions {
		if !slices.ContainsFunc(periodSuggestions, func(s Suggestion) bool { return s.Value == name+"()" }) {
			t.Errorf("%s() is not suggested", name)
		}
	}
}

func TestFutureDateFingerprint(t *testing.T) {
	shape := func(value string) string {
		return QueryShapeFingerprint(shapesQuery(t, "type = resource AND created > "+value), ScopeShapeNone)
	}
	if shape("-7d") == shape("+7d") {
		t.Error("a past and a future date share a fingerprint")
	}
	if shape("+7d") != shape("+30d") {
		t.Error("the amount changes the fingerprint")
	}
}

// An error about a bound date is reported at its placeholder.
func TestBoundDateErrorPosition(t *testing.T) {
	const query = `type = resource AND name = "a" AND created ~ $d`
	for _, value := range []string{"TODAY()", "+7d"} {
		q := mustParse(t, query)
		if err := BindParams(q, map[string]any{"d": value}); err != nil {
			t.Fatal(err)
		}
		ve, ok := Validate(q).(*ValidationError)
		if !ok || query[ve.Pos:ve.Pos+ve.Length] != "$d" {
			t.Errorf("%s: got %+v", value, ve)
		}
	}
}
