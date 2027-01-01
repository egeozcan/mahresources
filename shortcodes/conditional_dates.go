package shortcodes

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// conditionalDateOperators are the [conditional] operators that read the value
// and the operand as dates.
//
// An operand names either a day (today, a date, a signed offset) or a moment
// (now, a date with a time). A day operand compares calendar days, for dates
// and timestamps alike. A moment compares instants, and a date-only value is
// then the whole day: before a moment once the day is over, after it while the
// day has not begun, and neither during it.
var conditionalDateOperators = []string{"before", "after", "on"}

// conditionDateLayouts are the times a value or an operand may carry: every
// spelling parseTimeString reads, plus the ones without seconds or without a
// zone, which is what a datetime-local input writes. Go accepts a fraction
// after the seconds on its own.
var conditionDateLayouts = []string{
	"2006-01-02T15:04:05Z07:00", "2006-01-02T15:04:05", "2006-01-02T15:04Z07:00", "2006-01-02T15:04",
	"2006-01-02 15:04:05Z07:00", "2006-01-02 15:04:05", "2006-01-02 15:04Z07:00", "2006-01-02 15:04",
}

var conditionDateOffset = regexp.MustCompile(`^([+-]?)(\d{1,6})([dwmy])$`)

// conditionDate is a parsed value or operand. day is the calendar day as
// midnight UTC, so that day arithmetic never meets a daylight-saving change; at
// is the instant, set only when timed.
type conditionDate struct {
	day   time.Time
	at    time.Time
	timed bool
}

func civilDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func momentDate(t time.Time, zone *time.Location) conditionDate {
	return conditionDate{day: civilDay(t.In(zone)), at: t, timed: true}
}

// parseConditionDate reads a date or a date with a time. A time without a zone
// is on the server's clock, zone; one with a zone is moved there before its
// day is taken.
func parseConditionDate(s string, zone *time.Location) (conditionDate, bool) {
	if len(s) < len(time.DateOnly) || len(s) > maxAttrBytes {
		return conditionDate{}, false
	}
	if t, err := time.Parse(time.DateOnly, s); err == nil {
		return conditionDate{day: t}, true
	}
	for _, layout := range conditionDateLayouts {
		if t, err := time.ParseInLocation(layout, s, zone); err == nil {
			return momentDate(t, zone), true
		}
	}
	return conditionDate{}, false
}

// parseDateOperand reads the operand of a date operator against now, whose
// location is the server's zone. problem says what the author has to change; it
// does not depend on now.
func parseDateOperand(op, operand string, now time.Time) (d conditionDate, problem string) {
	text := strings.ToLower(strings.TrimSpace(operand))
	today := civilDay(now)
	switch text {
	case "today":
		return conditionDate{day: today}, ""
	case "yesterday":
		return conditionDate{day: today.AddDate(0, 0, -1)}, ""
	case "tomorrow":
		return conditionDate{day: today.AddDate(0, 0, 1)}, ""
	case "now":
		d = momentDate(now, now.Location())
	default:
		if m := conditionDateOffset.FindStringSubmatch(text); m != nil {
			if m[1] == "" {
				return d, fmt.Sprintf("%s=%q needs a sign: write -%s or +%s", op, operand, text, text)
			}
			n, _ := strconv.Atoi(m[1] + m[2])
			// AddDate normalizes a day the month does not have, as MRQL's
			// relative dates do: one month before 31 March is 3 March.
			switch m[3] {
			case "d":
				d.day = today.AddDate(0, 0, n)
			case "w":
				d.day = today.AddDate(0, 0, 7*n)
			case "m":
				d.day = today.AddDate(0, n, 0)
			case "y":
				d.day = today.AddDate(n, 0, 0)
			}
			return d, ""
		}
		var ok bool
		if d, ok = parseConditionDate(strings.TrimSpace(operand), now.Location()); !ok {
			return d, fmt.Sprintf("%s=%q is not a date: use today, yesterday, tomorrow, an offset such as -7d, +2w, -6m or +1y, a date such as 2026-05-01, or, with before and after, now or a time such as 2026-05-01T14:00", op, operand)
		}
	}
	if d.timed && op == "on" {
		return d, fmt.Sprintf(`on=%q is a moment, and on compares days: use a day such as on="today", or before and after`, operand)
	}
	return d, ""
}

// evaluateDateOperator answers before, after and on. now's location is the
// server's zone. A value that is not a date matches nothing.
func evaluateDateOperator(now time.Time, value any, op, operand string) bool {
	d, problem := parseDateOperand(op, operand, now)
	if problem != "" {
		return false
	}
	v, ok := conditionDateValue(value, now.Location())
	if !ok {
		return false
	}
	cmp := v.day.Compare(d.day)
	if d.timed && v.timed {
		cmp = v.at.Compare(d.at)
	}
	switch op {
	case "before":
		return cmp < 0
	case "after":
		return cmp > 0
	}
	return cmp == 0
}

// conditionDateValue reads a tested value. An MRQL aggregate over a time column
// is a time.Time on Postgres and text on SQLite; every other source is text.
func conditionDateValue(value any, zone *time.Location) (conditionDate, bool) {
	switch v := value.(type) {
	case string:
		return parseConditionDate(v, zone)
	case time.Time:
		return momentDate(v, zone), true
	}
	return conditionDate{}, false
}

type unreadableDateKey struct{}

// WithUnreadableDateObserver installs a hook told, in one sentence, about each
// value a date operator could not read as a date. Such a condition is simply
// false, so on a page nothing says why; the template preview installs the hook
// to tell the author. The sentence quotes the value: never install it on a
// surface whose reader may not see the entity's data.
func WithUnreadableDateObserver(ctx context.Context, observe func(message string)) context.Context {
	return context.WithValue(ctx, unreadableDateKey{}, observe)
}

// observeUnreadableDate reports the value of one condition to the hook when a
// date operator tests it and it is neither empty nor a date.
func observeUnreadableDate(ctx context.Context, attrs map[string]string, suffix string, value any) {
	if ctx == nil {
		return
	}
	observe, _ := ctx.Value(unreadableDateKey{}).(func(string))
	if observe == nil || value == nil || value == "" || !hasDateOperator(attrs, suffix) {
		return
	}
	if _, ok := conditionDateValue(value, time.UTC); ok {
		return
	}
	name := "the query result"
	if attrs["mrql"+suffix] == "" {
		for _, source := range []string{"stat", "field", "item", "path"} {
			if name = attrs[source+suffix]; name != "" {
				break
			}
		}
	}
	observe(fmt.Sprintf("[conditional] %s is %q, which is not a date that before, after and on read, so the condition is false; they read 2026-05-01 and 2026-05-01T14:00.",
		name, truncateRunes(formatJSONScalar(value, formatSpec{}), inspectSampleRunes)))
}

func hasDateOperator(attrs map[string]string, suffix string) bool {
	for _, op := range conditionalDateOperators {
		if _, ok := attrs[op+suffix]; ok {
			return true
		}
	}
	return false
}

// conditionSuffixes lists the suffixes of a condition set's conditions, in the
// order evaluateConditionSet runs them.
func conditionSuffixes(attrs map[string]string) []string {
	suffixes := []string{""}
	for i := 2; hasConditionSource(attrs, strconv.Itoa(i)); i++ {
		suffixes = append(suffixes, strconv.Itoa(i))
	}
	return suffixes
}

// conditionProblem is the first author mistake in one condition set, with the
// attribute that holds it. bound says a loop element is in reach. The renderer
// turns the problem into the error marker and lint into an error, so the page
// and the editor say the same thing.
func conditionProblem(attrs map[string]string, bound bool) (attr, problem string) {
	for i, suffix := range conditionSuffixes(attrs) {
		if _, ok := attrs["tag"+suffix]; ok {
			if attr, problem := tagConditionProblem(attrs, suffix, i+2); problem != "" {
				return attr, problem
			}
			continue
		}
		if path, ok := attrs["item"+suffix]; ok {
			switch {
			case !bound:
				return "item" + suffix, "item= only works inside [each] or [relations], and not in a [partial] there"
			case strings.TrimSpace(path) == "":
				return "item" + suffix, `item is empty; use item="." for the element itself`
			}
		}
		if rawStat, ok := attrs["stat"+suffix]; ok {
			metric := strings.TrimSpace(rawStat)
			if metric == "" {
				return "stat" + suffix, "stat" + suffix + "= needs a group statistic metric name"
			}
			if !isValidGroupStatMetric(metric) {
				return "stat" + suffix, fmt.Sprintf("unknown stat %q in stat%s=", metric, suffix)
			}
		}
		for _, op := range conditionalDateOperators {
			operand, ok := attrs[op+suffix]
			if !ok {
				continue
			}
			if _, problem := parseDateOperand(op, operand, time.Time{}); problem != "" {
				return op + suffix, problem
			}
		}
	}
	return "", ""
}
