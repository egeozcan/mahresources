package mrql

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// A date in MRQL is either an instant (a literal with a time, NOW(), -7d) or a
// period of whole days: "2026-07-14", "2026-07", "2026", TODAY(), LAST_MONTH().
// A period P = [start, next) reads the same everywhere a value can stand:
//
//	= P    inside            != P   outside (a row with no date stays out)
//	>= P   from its start    < P    before its start
//	<= P   through its end   > P    after its end
//
// meta.<key> holds dates as text, so the relative dates and START_OF_*() are
// the calendar day they fall on there, and NOW() is a metaMoment. A typed
// string on meta.<key> stays plain text.
//
// resolveDateValue turns an AST value into one of these and dateClause turns
// it into SQL. WHERE, IN, traversal leaves, COUNT_IF and HAVING use both.

// datePeriod is a span of whole days. start and next are calendar dates, held
// as midnight UTC so that no clock change can move them to another day.
type datePeriod struct {
	start, next time.Time
	// zone is set for a period that was computed from the server's clock, and
	// for every period on a WallClock field, where it is UTC.
	zone *time.Location
	// meta is set when the period is compared with a meta key's text.
	meta bool
}

// metaMoment is NOW() compared with a meta key. A stored value with a time is
// compared as a moment; a stored date without one is that whole day, so a task
// due today is not overdue yet.
type metaMoment struct{ now time.Time }

// typedTime is a typed date with a time on SQLite, written as the text of a
// timestamp column begins. The stored text goes on with a fraction or a zone.
type typedTime string

const isoDate = "2006-01-02"

// clock is the time that relative dates and functions count from on a field.
// On a WallClock field it is the server's clock time, held as that field
// stores it.
func (tc *translateContext) clock(fd FieldDef) time.Time {
	now := tc.opts.Now
	if fd.WallClock {
		now = time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), now.Minute(), now.Second(), now.Nanosecond(), time.UTC)
	}
	return now
}

func civilDate(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// dayStart is the first instant of a calendar date in loc. Where clocks go
// forward at midnight, time.Date can return 23:00 of the day before.
func dayStart(date time.Time, loc *time.Location) time.Time {
	t := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, loc)
	if later := t.Add(time.Hour); t.Day() != date.Day() && later.Day() == date.Day() {
		return later
	}
	return t
}

func dayPeriod(date time.Time) datePeriod {
	return datePeriod{start: date, next: date.AddDate(0, 0, 1)}
}

// periodFunctions are the functions that name a period: a unit and how many of
// them the period lies from the current one.
var periodFunctions = map[string]struct {
	unit   byte
	offset int
}{
	"TODAY": {'d', 0}, "YESTERDAY": {'d', -1}, "TOMORROW": {'d', 1},
	"THIS_WEEK": {'w', 0}, "LAST_WEEK": {'w', -1}, "NEXT_WEEK": {'w', 1},
	"THIS_MONTH": {'m', 0}, "LAST_MONTH": {'m', -1}, "NEXT_MONTH": {'m', 1},
	"THIS_YEAR": {'y', 0}, "LAST_YEAR": {'y', -1}, "NEXT_YEAR": {'y', 1},
}

// startFunctions are the functions that name the first instant of a period.
var startFunctions = map[string]string{
	"START_OF_DAY": "TODAY", "START_OF_WEEK": "THIS_WEEK",
	"START_OF_MONTH": "THIS_MONTH", "START_OF_YEAR": "THIS_YEAR",
}

// funcName is the uppercase name of a function call without its parentheses.
func funcName(fc *FuncCall) string {
	return strings.ToUpper(strings.TrimSuffix(fc.Name, "()"))
}

func isFunctionName(upper string) bool {
	_, period := periodFunctions[upper]
	_, start := startFunctions[upper]
	return period || start || upper == "NOW"
}

// functionList is every date function, for error messages.
func functionList() string {
	var names []string
	for name := range periodFunctions {
		names = append(names, name+"()")
	}
	for name := range startFunctions {
		names = append(names, name+"()")
	}
	sort.Strings(names)
	return "NOW(), " + strings.Join(names, ", ")
}

// namedPeriod resolves TODAY(), LAST_WEEK() and the like. Weeks start on
// Monday.
func namedPeriod(name string, now time.Time) (datePeriod, bool) {
	f, ok := periodFunctions[name]
	if !ok {
		return datePeriod{}, false
	}
	today := civilDate(now)
	var p datePeriod
	switch f.unit {
	case 'd':
		p = dayPeriod(today.AddDate(0, 0, f.offset))
	case 'w':
		sinceMonday := (int(today.Weekday()) + 6) % 7
		monday := today.AddDate(0, 0, 7*f.offset-sinceMonday)
		p = datePeriod{start: monday, next: monday.AddDate(0, 0, 7)}
	case 'm':
		first := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, f.offset, 0)
		p = datePeriod{start: first, next: first.AddDate(0, 1, 0)}
	case 'y':
		first := time.Date(today.Year()+f.offset, 1, 1, 0, 0, 0, 0, time.UTC)
		p = datePeriod{start: first, next: first.AddDate(1, 0, 0)}
	}
	p.zone = now.Location()
	return p, true
}

// maxRelativeAmount keeps date arithmetic far from integer overflow. Every
// amount above it is outside the four-digit years in every unit.
const maxRelativeAmount = 4_000_000

// resolveRelativeDate is the instant a relative date names. It is held within
// the years 1 to 9999: SQLite compares dates as text, where any other year
// sorts wrongly.
func resolveRelativeDate(rd *RelDateLiteral, now time.Time) time.Time {
	n := min(rd.Amount, maxRelativeAmount)
	if !rd.Future {
		n = -n
	}
	t := now
	switch rd.Unit {
	case "d":
		t = now.AddDate(0, 0, n)
	case "w":
		t = now.AddDate(0, 0, 7*n)
	case "m":
		t = now.AddDate(0, n, 0)
	case "y":
		t = now.AddDate(n, 0, 0)
	}
	if t.Year() < 1 {
		return time.Date(1, 1, 1, 0, 0, 0, 0, now.Location())
	}
	if t.Year() > 9999 {
		return time.Date(9999, 12, 31, 23, 59, 59, 0, now.Location())
	}
	return t
}

// dateLike matches text that can only be meant as a date: a four-digit year,
// alone or followed by dash-separated numbers.
var dateLike = regexp.MustCompile(`^[0-9]{4}(-[0-9]*)*$`)

// parseTypedPeriod reads "2026-07-14", "2026-07" or "2026". ok is false for
// any other text; bad is true when that text is an impossible date.
func parseTypedPeriod(s string) (p datePeriod, ok, bad bool) {
	if !dateLike.MatchString(s) {
		// A date with a time is an instant and is handed to the database, but
		// its date has to exist.
		if len(s) > len(isoDate) && (s[10] == 'T' || s[10] == ' ') && dateLike.MatchString(s[:10]) {
			_, ok, _ := parseTypedPeriod(s[:10])
			return datePeriod{}, false, !ok
		}
		return datePeriod{}, false, false
	}
	for _, f := range []struct {
		layout              string
		years, months, days int
	}{{isoDate, 0, 0, 1}, {"2006-01", 0, 1, 0}, {"2006", 1, 0, 0}} {
		if start, err := time.Parse(f.layout, s); err == nil && start.Year() >= 1 {
			return datePeriod{start: start, next: start.AddDate(f.years, f.months, f.days)}, true, false
		}
	}
	return datePeriod{}, false, true
}

// withYearText undoes the reading of a string parameter "2026" as a number,
// for a field on which it is a year.
func withYearText(value Node) Node {
	if n, ok := value.(*NumberLiteral); ok && dateLike.MatchString(n.Text) {
		return &StringLiteral{Token: n.Token, Value: n.Text}
	}
	return value
}

// withParamText undoes the reading of a string parameter as a relative date or
// a date function, for a field that holds text or names and for a pattern on a
// meta key.
func withParamText(value Node, op Token, fd FieldDef) Node {
	switch fd.Type {
	case FieldString, FieldRelation:
	case FieldNumber:
		if lookupNameTables[fd.Column] == "" {
			return value
		}
	case FieldMeta:
		if !isPatternOperator(op) {
			return value
		}
	default:
		return value
	}
	text := ""
	switch v := value.(type) {
	case *RelDateLiteral:
		text = v.Text
	case *FuncCall:
		text = v.Text
	}
	if text == "" {
		return value
	}
	tok := valueToken(value)
	tok.Type = TokenParam
	return &StringLiteral{Token: tok, Value: text}
}

// isPatternOperator reports whether op matches text (~, !~, ~*, !~*) rather
// than comparing values.
func isPatternOperator(op Token) bool {
	return op.Type == TokenLike || op.Type == TokenNotLike || isRegexOperator(op)
}

// dateValueProblem checks a value of a comparison against what the field can
// hold, as far as dates are concerned. The validator and the translator both
// ask it. "" means there is no problem.
func dateValueProblem(name string, fd FieldDef, op Token, value Node) string {
	if fd.Type == FieldDateTime {
		value = withYearText(value)
	}
	holdsDates := fd.Type == FieldDateTime || fd.Type == FieldMeta
	switch v := value.(type) {
	case *NumberLiteral, *BooleanLiteral:
		if fd.Type == FieldDateTime && !isPatternOperator(op) {
			return notADateProblem(name)
		}
	case *FuncCall:
		if _, period := periodFunctions[funcName(v)]; period && !holdsDates {
			return fmt.Sprintf("%s() is a date, but %q is %s", funcName(v), name, fieldTypeName(fd.Type))
		}
		if holdsDates && isPatternOperator(op) {
			return patternDateProblem(op)
		}
	case *RelDateLiteral:
		if holdsDates && isPatternOperator(op) {
			return patternDateProblem(op)
		}
	case *StringLiteral:
		if fd.Type != FieldDateTime || isPatternOperator(op) {
			return ""
		}
		if upper := strings.ToUpper(v.Value); v.Token.Type == TokenIdentifier && isFunctionName(upper) {
			return fmt.Sprintf("%s needs parentheses: %s()", upper, upper)
		}
		// PostgreSQL refuses text that is no date and SQLite sorts it as text.
		// A typed literal is left to them; a bound value is not the author's to
		// see, so both databases get the same error here. An empty one is what a
		// note app's parameter holds until its caller sets it.
		_, period, bad := parseTypedPeriod(v.Value)
		if !bad && !period && v.Token.Type == TokenParam && v.Value != "" {
			_, _, _, ok := parseTypedTime(v.Value)
			bad = !ok
		}
		if bad {
			return notADateText(v.Value)
		}
	}
	return ""
}

func notADateText(s string) string {
	return fmt.Sprintf(`%q is not a date; write "2026-07-14", "2026-07" or "2026"`, s)
}

func patternDateProblem(op Token) string {
	return fmt.Sprintf("%s compares text and cannot take a date; use =, !=, <, <=, >, >=, BETWEEN or IN", op.Value)
}

// validateDateValue reports a dateValueProblem at the value, or a bound value
// that is not the number the field needs.
func validateDateValue(f *FieldExpr, op Token, value Node, entityType EntityType) error {
	fd, ok := comparedField(f, entityType)
	if !ok {
		return nil // reported by the field checks
	}
	value = withParamText(value, op, fd)
	if problem := dateValueProblem(f.Name(), fd, op, value); problem != "" {
		return &ValidationError{Message: problem, Pos: value.Pos(), Length: valueToken(value).Length}
	}
	if !isPatternOperator(op) && isBoundNonNumber(value, fd) {
		return nonNumericValueError(f.Name(), value)
	}
	return nil
}

func notADateProblem(name string) string {
	return fmt.Sprintf("field %q is a datetime; use a date string, relative date (-7d, +7d), or function (NOW(), TODAY())", name)
}

// comparedField is the definition of the field a comparison reads: the leaf of
// a traversal (every traversal ends on a group), a field of a linked item, a
// meta key, or the entity's own field.
func comparedField(f *FieldExpr, entityType EntityType) (FieldDef, bool) {
	root := f.Parts[0].Value
	if isLinkedField(f) {
		link, ok := lookupLinkedRoot(entityType, root)
		if !ok {
			return FieldDef{}, false
		}
		return comparedField(linkedLeaf(f), link.entity)
	}
	if _, fk := traversalRoots[root]; len(f.Parts) >= 2 && (fk || recursiveRoots[root]) {
		for i, p := range f.Parts[1:] {
			if p.Value == "meta" {
				rest := FieldExpr{Parts: f.Parts[i+1:]}
				return FieldDef{Name: rest.Name(), Type: FieldMeta, Column: rest.Name()}, true
			}
		}
		return LookupField(EntityGroup, f.Parts[len(f.Parts)-1].Value)
	}
	return LookupField(entityType, f.Name())
}

func valueToken(value Node) Token {
	switch v := value.(type) {
	case *StringLiteral:
		return v.Token
	case *RelDateLiteral:
		return v.Token
	case *FuncCall:
		return v.Token
	case *NumberLiteral:
		return v.Token
	case *BooleanLiteral:
		return v.Token
	}
	return Token{}
}

// resolveDateValue is resolveValue for a comparison that may be about dates.
// It returns a datePeriod or a metaMoment, which dateClause renders, where the
// value means one, and what resolveValue returns otherwise.
func (tc *translateContext) resolveDateValue(node Node, op Token, fd FieldDef) (interface{}, error) {
	if fd.Type == FieldDateTime {
		node = withYearText(node)
	}
	node = withParamText(node, op, fd)
	if problem := dateValueProblem(fd.Name, fd, op, node); problem != "" {
		return nil, &TranslateError{Message: problem, Pos: node.Pos()}
	}
	if isPatternOperator(op) {
		return tc.resolveValue(node, fd)
	}
	now := tc.clock(fd)
	meta := fd.Type == FieldMeta
	day := func(t time.Time) datePeriod {
		p := dayPeriod(civilDate(t))
		p.meta = true
		return p
	}
	switch v := node.(type) {
	case *StringLiteral:
		if fd.Type == FieldDateTime {
			if p, ok, _ := parseTypedPeriod(v.Value); ok {
				if fd.WallClock {
					p.zone = time.UTC
				}
				return p, nil
			}
			return tc.typedTimeValue(v.Value, fd), nil
		}
	case *RelDateLiteral:
		if meta {
			return day(resolveRelativeDate(v, now)), nil
		}
	case *FuncCall:
		if p, ok := namedPeriod(funcName(v), now); ok {
			p.meta = meta
			return p, nil
		}
		if meta {
			if funcName(v) == "NOW" {
				return metaMoment{now}, nil
			}
			if p, ok := namedPeriod(startFunctions[funcName(v)], now); ok {
				return day(p.start), nil
			}
		}
	}
	return tc.resolveValue(node, fd)
}

// timeSuffix matches the time of a typed date: hours and minutes, seconds, a
// fraction, and a zone.
var timeSuffix = regexp.MustCompile(`^[T ]([0-9]{2}:[0-9]{2})(:[0-9]{2})?(\.[0-9]+)?(Z|[+-][0-9]{2}(?::?[0-9]{2})?)?$`)

// parseTypedTime reads a date with a time. clock is what it says without its
// zone, as SQLite writes a timestamp: seconds always, a fraction only when it
// is not zero. t is that time in the zone, or in UTC when none is written.
func parseTypedTime(s string) (t time.Time, clock string, zoned, ok bool) {
	if len(s) <= len(isoDate) || !dateLike.MatchString(s[:len(isoDate)]) {
		return time.Time{}, "", false, false
	}
	m := timeSuffix.FindStringSubmatch(s[len(isoDate):])
	if m == nil {
		return time.Time{}, "", false, false
	}
	seconds, fraction, zone := m[2], strings.TrimRight(m[3], ".0"), m[4]
	if seconds == "" {
		seconds = ":00"
	}
	clock = s[:len(isoDate)] + " " + m[1] + seconds + fraction
	for _, layout := range []string{"Z07:00", "Z0700", "Z07"} {
		if zone == "" {
			layout = ""
		}
		if t, err := time.Parse("2006-01-02 15:04:05"+layout, clock+zone); err == nil {
			return t, clock, zone != "", true
		}
	}
	return time.Time{}, "", false, false
}

// typedTimeValue is the operand for a typed string that is no period. With a
// zone it is an instant, except on a WallClock field, where a zone means
// nothing: only the clock time was stored. Without one PostgreSQL reads it in
// the session's zone, and SQLite compares it with the clock time it stored. Any
// other text is left alone.
func (tc *translateContext) typedTimeValue(s string, fd FieldDef) interface{} {
	t, clock, zoned, ok := parseTypedTime(s)
	if !ok {
		if !tc.isPostgres() && len(s) > len(isoDate) && s[len(isoDate)] == 'T' && dateLike.MatchString(s[:len(isoDate)]) {
			return s[:len(isoDate)] + " " + s[len(isoDate)+1:]
		}
		return s
	}
	if fd.WallClock {
		if tc.isPostgres() {
			t, _ = time.Parse("2006-01-02 15:04:05", clock)
			return t
		}
		return typedTime(clock)
	}
	if tc.isPostgres() {
		if zoned {
			return t
		}
		return s
	}
	if zoned {
		// SQLite's stored text is in the zone of the server that wrote it.
		return typedTime(t.In(tc.opts.Now.Location()).Format("2006-01-02 15:04:05.999999999"))
	}
	return typedTime(clock)
}

// isDateOperand reports whether dateClause renders val.
func isDateOperand(val interface{}) bool {
	switch val.(type) {
	case datePeriod, metaMoment, typedTime:
		return true
	}
	return false
}

// dateClause renders `expr op val` for a date operand. expr is a
// datetime expression, or the text of a meta key. The result is a single
// operand for AND, OR and NOT, and it is NULL for a row without a date, so
// that neither != nor NOT brings such a row in.
func (tc *translateContext) dateClause(expr string, op Token, val interface{}) (string, []interface{}) {
	if m, ok := val.(metaMoment); ok {
		return tc.metaMomentClause(expr, op, m)
	}
	x := expr
	var lo, hi interface{}
	switch v := val.(type) {
	case typedTime:
		// A zone (+ or -) sorts before a dot and a fraction after it, so this
		// is the stored text of exactly that time.
		lo, hi = string(v), string(v)+"."
	case datePeriod:
		if v.meta {
			x = tc.metaDateExpr(expr, false)
		}
		lo, hi = tc.periodBounds(v)
	}
	if hi == nil {
		// The period runs to the end of the calendar: nothing lies after it.
		switch op.Type {
		case TokenEq:
			return x + " >= ?", []interface{}{lo}
		case TokenNeq:
			return x + " < ?", []interface{}{lo}
		case TokenLte:
			return x + " = " + x, nil // true for every date, NULL without one
		case TokenGt:
			return x + " <> " + x, nil // false for every date, NULL without one
		}
	}
	switch op.Type {
	case TokenNeq:
		return "(" + x + " < ? OR " + x + " >= ?)", []interface{}{lo, hi}
	case TokenGte:
		return x + " >= ?", []interface{}{lo}
	case TokenLt:
		return x + " < ?", []interface{}{lo}
	case TokenLte:
		return x + " < ?", []interface{}{hi}
	case TokenGt:
		return x + " >= ?", []interface{}{hi}
	default:
		return "(" + x + " >= ? AND " + x + " < ?)", []interface{}{lo, hi}
	}
}

// periodBounds are the bind values of a period; hi is nil when the period ends
// with the year 9999.
//
// A bound is a date string. SQLite stores a timestamp as text in the zone it
// was written in, so the string is that day's start on any zone's clock.
// PostgreSQL reads it in the database session's zone, as it always did for a
// typed date. A period from the server's clock binds the instants the server
// means instead, because the session may be in another zone.
func (tc *translateContext) periodBounds(p datePeriod) (lo, hi interface{}) {
	bound := func(date time.Time) interface{} {
		if p.zone != nil && !p.meta && tc.isPostgres() {
			return dayStart(date, p.zone)
		}
		return date.Format(isoDate)
	}
	lo = bound(p.start)
	switch {
	case p.next.Year() <= 9999:
		hi = bound(p.next)
	case p.meta:
		hi = "9999-12-32" // after the last date, before any other text
	}
	return lo, hi
}

// metaDateExpr is the text of a meta key when it is an ISO date or starts with
// one and a time, and NULL otherwise: a number or free text never matches a
// date comparison. With moment set, a space before the time becomes a T.
func (tc *translateContext) metaDateExpr(expr string, moment bool) string {
	const day = "[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]"
	isDate := fmt.Sprintf("(%[1]s) GLOB '%[2]s' OR (%[1]s) GLOB '%[2]s[T ]*'", expr, day)
	if tc.isPostgres() {
		isDate = fmt.Sprintf("(%s) ~ '^%s([T ]|$)'", expr, day)
	}
	x := fmt.Sprintf("CASE WHEN %s THEN (%s) END", isDate, expr)
	if moment {
		x = "replace(" + x + ", ' ', 'T')"
	}
	if tc.isPostgres() {
		return "((" + x + `) COLLATE "C")`
	}
	return "(" + x + ")"
}

// metaMomentClause compares a meta key with NOW(). Stored text is compared by
// the clock time written in it, whatever zone suffix follows.
func (tc *translateContext) metaMomentClause(expr string, op Token, m metaMoment) (string, []interface{}) {
	x := tc.metaDateExpr(expr, true)
	now, today := m.now.Format("2006-01-02T15:04:05"), m.now.Format(isoDate)
	switch op.Type {
	case TokenNeq:
		return "(" + x + " <> ? AND " + x + " <> ?)", []interface{}{today, now}
	case TokenLt:
		return "(" + x + " < ? AND " + x + " <> ?)", []interface{}{now, today}
	case TokenLte:
		return x + " <= ?", []interface{}{now}
	case TokenGt:
		return x + " > ?", []interface{}{now}
	case TokenGte:
		return "(" + x + " >= ? OR " + x + " = ?)", []interface{}{now, today}
	default:
		return "(" + x + " = ? OR " + x + " = ?)", []interface{}{today, now}
	}
}

// dateInClause renders `expr IN (values)` when at least one value is a date
// operand; ok is false when none is and the ordinary IN applies. The other
// values of a meta list are text, compared case-insensitively as they are in a
// list without dates.
func (tc *translateContext) dateInClause(expr string, negated bool, values []interface{}, fd FieldDef) (clause string, binds []interface{}, ok bool) {
	var parts []string
	var plain []interface{}
	for _, v := range values {
		if !isDateOperand(v) {
			if fd.Type == FieldMeta {
				v = tc.lowerText(v)
			}
			plain = append(plain, v)
			continue
		}
		sql, vals := tc.dateClause(expr, Token{Type: TokenEq}, v)
		parts = append(parts, sql)
		binds = append(binds, vals...)
	}
	if len(parts) == 0 {
		return "", nil, false
	}
	if len(plain) > 0 {
		x := expr
		if fd.Type == FieldMeta {
			x = "LOWER(" + expr + ")"
		}
		parts = append(parts, x+" IN (?)")
		binds = append(binds, plain)
	}
	clause = "(" + strings.Join(parts, " OR ") + ")"
	if negated {
		clause = "(NOT " + clause + ")"
	}
	return clause, binds, true
}
