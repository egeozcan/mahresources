package shortcodes

import (
	"context"
	"fmt"
	"math"
	"math/big"
	"net/url"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // tz= must work in the Alpine image, which ships no zoneinfo
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Value formats are the format= vocabulary of the shortcodes that emit one bare
// value: [property], [meta inline], [item], [mrql value=] and, for the formats
// that take a number, [calc]. valueFormats is the single table the renderer,
// lint and BuiltinDocs read, so the three cannot disagree about which formats
// and attributes exist. See docs/plans/2026-12-06-shortcode-value-formats.md.

// formatSpec is the format= request of one shortcode occurrence.
type formatSpec struct {
	Format string
	Layout string
	Attrs  map[string]string
	// Decimals, when set, is the precision [calc] already validated from its
	// decimals= attribute; it wins over reading Attrs["decimals"] again.
	Decimals *int
	// Now is the render's clock (relative, age); zero reads time.Now.
	Now time.Time
	// Untrusted makes every value shortcode ignore its free-text attributes
	// (a Description or note text block under -auth).
	Untrusted bool
	// Aggregate accepts the time spelling SQLite returns for an aggregated
	// column (MIN(created)); only [mrql value=] sets it.
	Aggregate bool
	// Protected reports text a text format must leave as it is (an issued
	// Privacy Placeholder or URL alias).
	Protected func(string) bool
	// zones is the render's tz= lookup allowance.
	zones *zoneLookups
}

func (s formatSpec) aggregate() formatSpec {
	s.Aggregate = true
	return s
}

// aggregateTimeLayout is SQLite's spelling of MIN/MAX over a time column.
const aggregateTimeLayout = "2006-01-02 15:04:05.999999999-07:00"

// parseTime is parseTimeString plus, for an MRQL scalar, the aggregate
// spelling. The new time formats always accept it.
func (s formatSpec) parseTime(str string) (time.Time, bool) {
	// The new formats and the new options bound their input; the legacy
	// formats with no new option parse as they always have.
	if len(str) > 64 && (isNewValueFormat(s.Format) || s.attr("tz") != "" || s.attr("unit") != "") {
		return time.Time{}, false
	}
	if t, ok := parseTimeString(str); ok {
		return t, true
	}
	if (s.Aggregate || isNewValueFormat(s.Format)) && len(str) <= 64 {
		if t, err := time.Parse(aggregateTimeLayout, str); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// protected reports text that must not be reshaped.
func (s formatSpec) protected(text string) bool {
	if strings.Contains(text, "⟦") {
		return true
	}
	return s.Protected != nil && s.Protected(text)
}

type protectedTextKey struct{}

// WithProtectedText installs a predicate for text the new text formats must
// leave unchanged. The template-run preview passes its Privacy mode's issued
// Placeholders and URL aliases, so a reshaped one cannot reach a Draft as text
// Draft validation no longer recognizes.
func WithProtectedText(ctx context.Context, protected func(string) bool) context.Context {
	return context.WithValue(ctx, protectedTextKey{}, protected)
}

func protectedTextFrom(ctx context.Context) func(string) bool {
	if ctx == nil {
		return nil
	}
	f, _ := ctx.Value(protectedTextKey{}).(func(string) bool)
	return f
}

func formatSpecFrom(attrs map[string]string) formatSpec {
	return formatSpec{Format: attrs["format"], Layout: attrs["layout"], Attrs: attrs}
}

// valueSpec is formatSpecFrom for a render: it carries the render's clock and
// whether its source is trusted.
func (ctx MetaShortcodeContext) valueSpec(attrs map[string]string) formatSpec {
	s := formatSpecFrom(attrs)
	s.Now = ctx.meter.renderNow()
	s.Untrusted = ctx.UntrustedSource
	s.Protected = ctx.protectedText
	if ctx.meter != nil {
		s.zones = ctx.meter.zoneLookups()
	}
	return s
}

// maxAttrBytes bounds an option value before it is trimmed or scanned; every
// option the formats read is far shorter, so a longer one is unset.
const maxAttrBytes = 256

// attrByteCap is the byte bound for one option: maxAttrBytes, or room for its
// rune limit in 4-byte runes when that is larger (zero= allows 128 runes).
func attrByteCap(name string) int {
	if n := 4 * valueFormatAttrs[name].MaxRunes; n > maxAttrBytes {
		return n
	}
	return maxAttrBytes
}

func (s formatSpec) attr(name string) string {
	if s.Attrs == nil || len(s.Attrs[name]) > maxAttrBytes {
		return ""
	}
	return strings.TrimSpace(s.Attrs[name])
}

// decimals is the fraction-digit option, 0 to 10, or def when unset.
func (s formatSpec) decimals(def int) int {
	if s.Decimals != nil {
		return *s.Decimals
	}
	return attrInt(s, "decimals", def, 0, 10)
}

func (s formatSpec) now() time.Time {
	if s.Now.IsZero() {
		return time.Now()
	}
	return s.Now
}

// valueFormatAttr documents one attribute a format reads.
type valueFormatAttr struct {
	Name        string
	Type        string // "string", "number", "enum"
	Default     string
	Enum        []string
	Description string
	// Min/Max bound a whole-number attribute.
	Min, Max int
	// MaxRunes bounds a string attribute; a longer value is ignored.
	MaxRunes int
	// FreeText marks author text the formats ignore on an untrusted render.
	FreeText bool
}

// valueFormat documents one format.
type valueFormat struct {
	Name        string
	Group       string // "time", "number", "text"
	Description string
	Example     string
	Attrs       []string
	// Numeric marks a format whose input is a number, which [calc] accepts.
	Numeric bool
	// LayoutNote is appended to the help where layout= exists (not [calc]).
	LayoutNote string
}

var valueFormatAttrs = map[string]valueFormatAttr{
	"unit": {Name: "unit", Type: "enum", Enum: []string{"ms", "s", "min", "h", "d"},
		Description: "Unit of a number. As a timestamp (unix, relative, age; date/datetime/time only when set) s (default) or ms. As a length (duration) ms, s (default), min, h or d. An invalid unit leaves a number unchanged ([calc] renders its default instead); a time or date value does not read unit."},
	"tz": {Name: "tz", Type: "string", MaxRunes: 64,
		Description: "IANA time zone, e.g. Europe/Berlin, to show an instant in. Defaults to the value's own zone, or UTC for a timestamp number or a string without an offset; age takes an instant's date in UTC unless tz is set, and never moves a date-only value. An unknown zone is ignored."},
	"decimals": {Name: "decimals", Type: "number", Min: 0, Max: 10,
		Description: "Fraction digits, 0 to 10, rounded half away from zero."},
	"thousands": {Name: "thousands", Type: "string", Default: ",", MaxRunes: 4, FreeText: true,
		Description: "Separator between groups of three integer digits; none for no separator."},
	"point": {Name: "point", Type: "string", Default: ".", MaxRunes: 4, FreeText: true,
		Description: "Decimal mark."},
	"precision": {Name: "precision", Type: "number", Min: 1, Max: 4,
		Description: "How many consecutive units to show from the largest reached: relative 1 or 2 (default 1), duration 1 to 4 (default 2). The last unit shown is rounded; a zero unit inside the window is left out."},
	"style": {Name: "style", Type: "enum", Default: "short", Enum: []string{"short", "long", "clock"},
		Description: "short is 1h 30m, long is 1 hour, 30 minutes, clock is 1:30:00."},
	"code": {Name: "code", Type: "string", Default: "USD", MaxRunes: 3,
		Description: "ISO 4217 currency code, e.g. EUR. Decides the symbol and the default decimals."},
	"symbol": {Name: "symbol", Type: "string", MaxRunes: 8, FreeText: true,
		Description: "Currency symbol to use instead of the code's own."},
	"position": {Name: "position", Type: "enum", Default: "before", Enum: []string{"before", "after"},
		Description: "Symbol before the amount ($5.00) or after it (5.00 €)."},
	"one": {Name: "one", Type: "string", MaxRunes: 64, FreeText: true,
		Description: "Word for a count of 1 or -1, e.g. photo. Required for plural."},
	"other": {Name: "other", Type: "string", MaxRunes: 64, FreeText: true,
		Description: "Word for any other count. Defaults to one with an s appended."},
	"zero": {Name: "zero", Type: "string", MaxRunes: 128, FreeText: true,
		Description: "Whole text for a count of 0, e.g. No photos. Unset, 0 renders as 0 photos."},
	"width": {Name: "width", Type: "number", Default: "2", Min: 1, Max: 64,
		Description: "Minimum number of digits, 1 to 64 (outside that, the default 2); shorter numbers get leading zeros."},
	"yes": {Name: "yes", Type: "string", Default: "Yes", MaxRunes: 64,
		Description: "Text for true."},
	"no": {Name: "no", Type: "string", Default: "No", MaxRunes: 64,
		Description: "Text for false."},
	"length": {Name: "length", Type: "number", Default: "50", Min: 1, Max: 1000,
		Description: "Maximum length in characters, 1 to 1000 (outside that, the default 50), not counting the ellipsis."},
	"ellipsis": {Name: "ellipsis", Type: "string", Default: "…", MaxRunes: 8,
		Description: "Text appended to a cut value. May be empty."},
	"max": {Name: "max", Type: "number", Min: 1, Max: 100,
		Description: "initials: letters, 1 to 4 (default 2). list: items shown, 1 to 100 (default 100); the rest are counted."},
	"www": {Name: "www", Type: "enum", Default: "strip", Enum: []string{"strip", "keep"},
		Description: "Whether a leading www. is removed from the host."},
	"sep": {Name: "sep", Type: "string", Default: ", ", MaxRunes: 8,
		Description: "Separator between list items."},
	"last": {Name: "last", Type: "string", MaxRunes: 16,
		Description: "Separator before the last item, e.g. \" and \"; the last item is the N more summary when there is one. Defaults to sep."},
	"more": {Name: "more", Type: "string", Default: "more", MaxRunes: 32,
		Description: "Word after the count of items left out by max, as in 3 more."},
}

// valueFormats is every format, the four that predate the table included.
var valueFormats = []valueFormat{
	{Name: "date", Group: "time", Description: "A time as 2006-01-02.", Example: `[property path="CreatedAt" format="date"]`, Attrs: []string{"tz", "unit"}},
	{Name: "datetime", Group: "time", Description: "A time as 2006-01-02 15:04.", Example: `[property path="CreatedAt" format="datetime" tz="Europe/Berlin"]`, Attrs: []string{"tz", "unit"}},
	{Name: "time", Group: "time", Description: "A time as 15:04.", Example: `[property path="CreatedAt" format="time"]`, Attrs: []string{"tz", "unit"}},
	{Name: "unix", Group: "time", Numeric: true, Description: "A Unix timestamp as 2006-01-02 15:04.", LayoutNote: "layout= reshapes it.", Example: `[meta path="ts" inline="true" format="unix"]`, Attrs: []string{"unit", "tz"}},
	{Name: "relative", Group: "time", Numeric: true, Description: "Time from now: 3 days ago, in 2 hours, just now.", Example: `[property path="UpdatedAt" format="relative"]`, Attrs: []string{"unit", "precision"}},
	{Name: "age", Group: "time", Numeric: true, Description: "Whole years since a date, as for a birthday.", Example: `[meta path="born" inline="true" format="age"]`, Attrs: []string{"unit", "tz"}},
	{Name: "duration", Group: "time", Numeric: true, Description: "A length of time: 5400 is 1h 30m.", Example: `[meta path="runtime" inline="true" format="duration" style="clock"]`, Attrs: []string{"unit", "style", "precision"}},
	{Name: "filesize", Group: "number", Numeric: true, Description: "A byte count, humanized: 1.5 KB.", Example: `[property path="FileSize" format="filesize"]`},
	{Name: "number", Group: "number", Numeric: true, Description: "A plain decimal: 1234567.89.", Example: `[meta path="score" inline="true" format="number" decimals="1"]`, Attrs: []string{"decimals"}},
	{Name: "grouped", Group: "number", Numeric: true, Description: "Grouped thousands: 1,234,567.89.", Example: `[meta path="population" inline="true" format="grouped"]`, Attrs: []string{"decimals", "thousands", "point"}},
	{Name: "percent", Group: "number", Numeric: true, Description: "A fraction as a percentage: 0.256 is 25.6%.", Example: `[meta path="ratio" inline="true" format="percent"]`, Attrs: []string{"decimals"}},
	{Name: "currency", Group: "number", Numeric: true, Description: "Money: 1234.5 is $1,234.50.", Example: `[meta path="price" inline="true" format="currency" code="EUR"]`, Attrs: []string{"code", "symbol", "position", "decimals", "thousands", "point"}},
	{Name: "compact", Group: "number", Numeric: true, Description: "Abbreviated: 1234 is 1.2K, then M, B and T.", Example: `[mrql query='type = resource' value="count" format="compact"]`, Attrs: []string{"decimals"}},
	{Name: "ordinal", Group: "number", Numeric: true, Description: "An English ordinal: 1st, 2nd, 11th.", Example: `[item index="true" format="ordinal"]`},
	{Name: "plural", Group: "number", Numeric: true, Description: "A count with its word: 1 photo, 3 photos.", Example: `[meta path="photos" inline="true" format="plural" one="photo"]`, Attrs: []string{"one", "other", "zero", "thousands", "point"}},
	{Name: "pad", Group: "number", Numeric: true, Description: "A whole number with leading zeros: 7 is 007 with width 3.", Example: `[meta path="episode" inline="true" format="pad" width="3"]`, Attrs: []string{"width"}},
	{Name: "yesno", Group: "text", Description: "A boolean as Yes or No.", Example: `[meta path="done" inline="true" format="yesno"]`, Attrs: []string{"yes", "no"}},
	{Name: "upper", Group: "text", Description: "Upper case.", Example: `[property path="Name" format="upper"]`},
	{Name: "lower", Group: "text", Description: "Lower case.", Example: `[property path="Name" format="lower"]`},
	{Name: "title", Group: "text", Description: "The first letter of every word in upper case.", Example: `[meta path="author" inline="true" format="title"]`},
	{Name: "truncate", Group: "text", Description: "Text cut to a length with an ellipsis, at a word boundary when one keeps at least half of it.", Example: `[property path="Name" format="truncate" length="20"]`, Attrs: []string{"length", "ellipsis"}},
	{Name: "initials", Group: "text", Description: "Initials of a name: Ada King Lovelace is AL.", Example: `[property path="Name" format="initials"]`, Attrs: []string{"max"}},
	{Name: "host", Group: "text", Description: "The host of an http(s) URL: example.com. Not a validator: other text renders unchanged.", Example: `[meta path="source" inline="true" format="host"]`, Attrs: []string{"www"}},
	{Name: "list", Group: "text", Description: "An array joined into text: a, b and 3 more.", Example: `[property path="Tags" format="list" last=" and "]`, Attrs: []string{"sep", "last", "max", "more"}},
}

var valueFormatByName = func() map[string]valueFormat {
	m := make(map[string]valueFormat, len(valueFormats))
	for _, f := range valueFormats {
		m[f.Name] = f
	}
	return m
}()

// isNewValueFormat reports a table format other than the four that predate the
// table (date, datetime, time, filesize), whose input handling is their own.
func isNewValueFormat(name string) bool {
	switch name {
	case "date", "datetime", "time", "filesize":
		return false
	}
	_, ok := valueFormatByName[name]
	return ok
}

// --- time zones ---

// zoneNamePattern is the spelling a tz= must have before it is looked up:
// Area/Location[/Sub], or a single word such as UTC. No empty segment, and no
// "." at all, so no "..".
var zoneNamePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_+-]*(/[A-Za-z0-9_+-]+){0,2}$`)

const (
	zoneCacheMax = 1024
	// zoneLookupsPerPass is how many distinct uncached names one render or
	// lint pass may hand to the loader.
	zoneLookupsPerPass = 16
)

var (
	zoneMu    sync.Mutex
	zoneCache = map[string]*time.Location{} // successes only
)

// zoneLookups memoizes one pass's lookups, hits and misses, and counts the
// loader calls it has made.
type zoneLookups struct {
	mu    sync.Mutex
	seen  map[string]*time.Location
	calls int
}

// loadZone resolves an IANA zone name. The name's length and shape are checked
// before anything else, Local is refused (output must not depend on the
// server's zone), successes are cached process-wide (at most zoneCacheMax), and
// a pass with an allowance may call the loader for at most zoneLookupsPerPass
// distinct uncached names. pass may be nil: the call then gets an allowance of
// its own. checked is false when the allowance was spent before name could be
// looked up.
func loadZone(name string, pass *zoneLookups) (loc *time.Location, ok, checked bool) {
	if len(name) == 0 || len(name) > 64 || !zoneNamePattern.MatchString(name) || name == "Local" {
		return nil, false, true
	}
	zoneMu.Lock()
	loc = zoneCache[name]
	zoneMu.Unlock()
	if loc != nil {
		return loc, true, true
	}
	if pass == nil {
		pass = &zoneLookups{}
	}
	pass.mu.Lock()
	defer pass.mu.Unlock()
	if l, seen := pass.seen[name]; seen {
		return l, l != nil, true
	}
	if pass.calls >= zoneLookupsPerPass {
		return nil, false, false
	}
	pass.calls++
	l, err := zoneLoader(name)
	if err != nil {
		l = nil
	}
	if pass.seen == nil {
		pass.seen = map[string]*time.Location{}
	}
	pass.seen[name] = l
	if l != nil {
		zoneMu.Lock()
		if len(zoneCache) < zoneCacheMax {
			zoneCache[name] = l
		}
		zoneMu.Unlock()
	}
	return l, l != nil, true
}

// zoneLoader is time.LoadLocation; tests count its calls.
var zoneLoader = time.LoadLocation

// isDateOnly reports a YYYY-MM-DD string, a civil date with no time or zone.
func isDateOnly(s string) bool {
	s = strings.TrimSpace(s)
	if len(s) != 10 {
		return false
	}
	_, err := time.Parse("2006-01-02", s)
	return err == nil
}

// epochLayout is layout= for a number read as a timestamp, a path the new
// formats added: like their other options, one over maxAttrBytes is unset.
// A typed time keeps the legacy, unbounded layout.
func (s formatSpec) epochLayout() string {
	if len(s.Layout) > maxAttrBytes {
		return ""
	}
	return s.Layout
}

func (s formatSpec) inZone(t time.Time) time.Time {
	if loc, ok, _ := loadZone(s.attr("tz"), s.zones); ok {
		return t.In(loc)
	}
	return t
}

// --- numbers ---

// decimalNumber is a number as an exact plain decimal ("-1234.5", no
// exponent) plus its float64 for decisions by magnitude.
type decimalNumber struct {
	text string
	f    float64
}

func (n decimalNumber) negative() bool { return strings.HasPrefix(n.text, "-") }
func (n decimalNumber) abs() string    { return strings.TrimPrefix(n.text, "-") }
func (n decimalNumber) whole() bool {
	_, frac, has := strings.Cut(n.text, ".")
	return !has || strings.Trim(frac, "0") == ""
}

// rat is the number's exact value.
func (n decimalNumber) rat() *big.Rat {
	r, ok := new(big.Rat).SetString(n.text)
	if !ok {
		return new(big.Rat)
	}
	return r
}

// roundHalfUp is floor(r + 1/2) for r >= 0.
func roundHalfUp(r *big.Rat) *big.Int {
	x := new(big.Rat).Add(r, big.NewRat(1, 2))
	return new(big.Int).Quo(x.Num(), x.Denom())
}

// intText is the integer part, for a whole number.
func (n decimalNumber) intText() string {
	ip, _, _ := strings.Cut(n.text, ".")
	return ip
}

// formatNumber reads v as a number: an integer or float kind, or a string that
// is wholly a decimal number (calc's pattern, 64 bytes at most). Values of
// magnitude 1e21 or more, and NaN or infinities, are not numbers here.
func formatNumber(v reflect.Value) (decimalNumber, bool) {
	var n decimalNumber
	switch v.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n = decimalNumber{text: strconv.FormatInt(v.Int(), 10), f: float64(v.Int())}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		n = decimalNumber{text: strconv.FormatUint(v.Uint(), 10), f: float64(v.Uint())}
	case reflect.Float32, reflect.Float64:
		bits := 64
		if v.Kind() == reflect.Float32 {
			bits = 32
		}
		f := v.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return n, false
		}
		n = decimalNumber{text: strconv.FormatFloat(f, 'f', -1, bits), f: f}
	case reflect.String:
		s := v.String()
		if len(s) > calcMaxNumericString {
			return n, false
		}
		s = strings.TrimSpace(s)
		if !calcNumericString.MatchString(s) {
			return n, false
		}
		text, ok := exactDecimal(s)
		if !ok {
			return n, false
		}
		f, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return n, false
		}
		n = decimalNumber{text: text, f: f}
	default:
		return n, false
	}
	n.text = normalizeDecimal(n.text)
	// Under 1e21 means at most 21 integer digits, judged on the exact digits.
	if ip, _, _ := strings.Cut(strings.TrimPrefix(n.text, "-"), "."); len(ip) > 21 {
		return decimalNumber{}, false
	}
	return n, true
}

// exactDecimal turns a string calcNumericString accepted into a plain decimal
// without going through a float. The exponent must be within -30..30, so the
// expansion stays under 130 digits.
func exactDecimal(s string) (string, bool) {
	mant, exp, hasExp := strings.Cut(strings.ToLower(s), "e")
	if !hasExp {
		return normalizeDecimal(mant), true
	}
	k, err := strconv.Atoi(exp)
	if err != nil || k < -30 || k > 30 {
		return "", false
	}
	if strings.HasPrefix(mant, ".") || strings.HasPrefix(mant, "-.") || strings.HasPrefix(mant, "+.") {
		mant = strings.Replace(mant, ".", "0.", 1)
	}
	return shiftDecimal(normalizeDecimal(mant), k), true
}

// normalizeDecimal drops a leading +, leading integer zeros, a trailing bare
// point, and the sign of zero: "+007.50" → "7.50", "-0" → "0", ".5" → "0.5".
func normalizeDecimal(s string) string {
	sign := ""
	switch {
	case strings.HasPrefix(s, "-"):
		sign, s = "-", s[1:]
	case strings.HasPrefix(s, "+"):
		s = s[1:]
	}
	intPart, frac, hasFrac := strings.Cut(s, ".")
	intPart = strings.TrimLeft(intPart, "0")
	if intPart == "" {
		intPart = "0"
	}
	out := intPart
	if hasFrac && frac != "" {
		out += "." + frac
	}
	if strings.Trim(out, "0.") == "" {
		return out // zero carries no sign
	}
	return sign + out
}

// roundDecimal rounds a plain decimal half away from zero to d fraction
// digits (exactly d, trailing zeros kept). d < 0 keeps up to 10 digits and
// drops trailing zeros, [calc]'s automatic rule.
func roundDecimal(s string, d int) string {
	auto := d < 0
	if auto {
		d = calcAutoDecimals
	}
	sign := ""
	if strings.HasPrefix(s, "-") {
		sign, s = "-", s[1:]
	}
	intPart, frac, _ := strings.Cut(s, ".")
	digits := []byte(intPart + frac)
	n := len(intPart) + d
	if len(frac) > d {
		roundUp := frac[d] >= '5'
		digits = digits[:n]
		if roundUp {
			i := n - 1
			for ; i >= 0; i-- {
				if digits[i] == '9' {
					digits[i] = '0'
					continue
				}
				digits[i]++
				break
			}
			if i < 0 {
				digits = append([]byte{'1'}, digits...)
				n++
			}
		}
	} else {
		for len(digits) < n {
			digits = append(digits, '0')
		}
	}
	out := string(digits[:n-d])
	if out == "" {
		out = "0"
	}
	if d > 0 {
		out += "." + string(digits[n-d:])
	}
	if auto && strings.Contains(out, ".") {
		out = strings.TrimRight(strings.TrimRight(out, "0"), ".")
	}
	if strings.Trim(out, "0.") == "" {
		return out
	}
	return sign + out
}

// attrInt reads a whole-number attribute within [lo, hi]; anything else gives
// def.
func attrInt(s formatSpec, name string, def, lo, hi int) int {
	raw := s.attr(name)
	if raw == "" || !isNumericSegment(raw) { // s.attr caps the length
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < lo || n > hi {
		return def
	}
	return n
}

// attrText reads a string attribute: def when omitted, when longer than the
// table allows, or when it is free text on an untrusted render. Not trimmed:
// separators are often spaces. An explicitly empty value is kept.
func attrText(s formatSpec, name, def string) string {
	raw, set := s.Attrs[name]
	if !set {
		return def
	}
	a := valueFormatAttrs[name]
	if len(raw) > attrByteCap(name) || a.MaxRunes > 0 && utf8.RuneCountInString(raw) > a.MaxRunes {
		return def
	}
	if a.FreeText && s.Untrusted {
		return def
	}
	return raw
}

// attrWord is attrText where empty or whitespace also means unset.
func attrWord(s formatSpec, name, def string) string {
	if v := attrText(s, name, def); strings.TrimSpace(v) != "" {
		return v
	}
	return def
}

// groupDecimal puts the thousands separator into a plain decimal and swaps its
// decimal mark.
func groupDecimal(plain string, s formatSpec) string {
	thousands := attrText(s, "thousands", ",")
	if thousands == "none" {
		thousands = ""
	}
	point := attrText(s, "point", ".")
	sign := ""
	if strings.HasPrefix(plain, "-") {
		sign, plain = "-", plain[1:]
	}
	intPart, frac, hasFrac := strings.Cut(plain, ".")
	var b strings.Builder
	b.WriteString(sign)
	for i := range len(intPart) {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteString(thousands)
		}
		b.WriteByte(intPart[i])
	}
	if hasFrac {
		b.WriteString(point)
		b.WriteString(frac)
	}
	return b.String()
}

// --- epochs ---

// epochTime reads a number as a Unix timestamp in unit (s or ms), in UTC. A
// time outside years 1 to 9999 is not one.
func epochTime(n decimalNumber, unit string) (time.Time, bool) {
	var t time.Time
	secs := n.rat()
	switch unit {
	case "", "s":
	case "ms":
		// A millisecond timestamp rounds to whole milliseconds, half away
		// from zero, as it always has.
		neg := secs.Sign() < 0
		ms := roundHalfUp(new(big.Rat).Abs(secs))
		if neg {
			ms.Neg(ms)
		}
		secs = new(big.Rat).SetFrac(ms, big.NewInt(1000))
	default:
		return t, false
	}
	// Exact nanoseconds, rounded half away from zero; a year past 9999 is
	// refused below, and this bound keeps the int64 arithmetic in range.
	if secs.Cmp(big.NewRat(-62135596801, 1)) < 0 || secs.Cmp(big.NewRat(253402300800, 1)) > 0 {
		return t, false
	}
	nanos := new(big.Rat).Mul(secs, big.NewRat(1e9, 1))
	neg := nanos.Sign() < 0
	total := roundHalfUp(new(big.Rat).Abs(nanos))
	if neg {
		total.Neg(total)
	}
	sec, ns := new(big.Int).DivMod(total, big.NewInt(1e9), new(big.Int))
	t = time.Unix(sec.Int64(), ns.Int64()).UTC()
	if y := t.Year(); y < 1 || y > 9999 {
		return time.Time{}, false
	}
	return t, true
}

// timeInput reads v as a time: a time.Time, a timestamp string, or (when epoch
// allows) a number. dateOnly reports a YYYY-MM-DD string, a civil date with no
// instant.
func timeInput(v reflect.Value, s formatSpec, epoch bool) (t time.Time, dateOnly, ok bool) {
	if v.CanInterface() {
		if tt, isTime := v.Interface().(time.Time); isTime {
			return tt, false, true
		}
	}
	if v.Kind() == reflect.String {
		if len(v.String()) > 64 {
			return t, false, false
		}
		str := strings.TrimSpace(v.String())
		if d, err := time.Parse("2006-01-02", str); err == nil {
			return d, true, true
		}
		if tt, ok := s.parseTime(str); ok {
			return tt, false, true
		}
		if !epoch {
			return t, false, false
		}
	}
	if !epoch {
		return t, false, false
	}
	if n, isNum := formatNumber(v); isNum {
		tt, ok := epochTime(n, s.attr("unit"))
		return tt, false, ok
	}
	return t, false, false
}

// --- dispatch ---

// applyValueFormat renders concrete (pointers already removed) with one of the
// table's formats other than date/datetime/time/filesize. ok is false when the
// value is not the format's input; the caller then renders it unchanged.
func applyValueFormat(v reflect.Value, s formatSpec) (string, bool) {
	if !v.IsValid() {
		return "", false
	}
	switch s.Format {
	case "unix":
		n, ok := formatNumber(v)
		if !ok {
			return "", false
		}
		t, ok := epochTime(n, s.attr("unit"))
		if !ok {
			return "", false
		}
		return formatTimeValue(s.inZone(t), "datetime", s.epochLayout()), true
	case "relative":
		t, _, ok := timeInput(v, s, true)
		if !ok {
			return "", false
		}
		return formatRelative(t, s.now(), attrInt(s, "precision", 1, 1, 2)), true
	case "age":
		t, dateOnly, ok := timeInput(v, s, true)
		if !ok {
			return "", false
		}
		return formatAge(t, dateOnly, s)
	case "duration":
		n, ok := formatNumber(v)
		if !ok {
			return "", false
		}
		return formatDuration(n, s)
	case "filesize", "number", "grouped", "percent", "currency", "compact", "ordinal", "plural", "pad":
		n, ok := formatNumber(v)
		if !ok {
			return "", false
		}
		return formatNumeric(n, s)
	case "yesno":
		return formatYesNo(v, s)
	case "upper", "lower", "title", "truncate", "initials", "host":
		text, ok := formatScalarText(v)
		if !ok || len(text) > maxTextFormatBytes || s.protected(text) {
			return "", false
		}
		return formatText(text, s)
	case "list":
		return formatList(v, s)
	}
	return "", false
}

// maxTextFormatBytes bounds the input a text format transforms; longer values
// render unchanged.
const maxTextFormatBytes = 64 << 10

func formatNumeric(n decimalNumber, s formatSpec) (string, bool) {
	switch s.Format {
	case "number":
		return roundDecimal(n.text, s.decimals(-1)), true
	case "grouped":
		return groupDecimal(roundDecimal(n.text, s.decimals(-1)), s), true
	case "percent":
		shifted := normalizeDecimal(shiftDecimal(n.text, 2))
		if ip, _, _ := strings.Cut(strings.TrimPrefix(shifted, "-"), "."); len(ip) > 21 {
			return "", false
		}
		return roundDecimal(shifted, s.decimals(-1)) + "%", true
	case "currency":
		return formatCurrency(n, s), true
	case "compact":
		return formatCompact(n, s.decimals(-1)), true
	case "ordinal":
		if !n.whole() {
			return "", false
		}
		return formatOrdinal(n.intText()), true
	case "plural":
		return formatPlural(n, s), true
	case "pad":
		if !n.whole() {
			return "", false
		}
		width := attrInt(s, "width", 2, 1, 64)
		digits := strings.TrimPrefix(n.intText(), "-")
		if len(digits) < width {
			digits = strings.Repeat("0", width-len(digits)) + digits
		}
		if n.negative() {
			return "-" + digits, true
		}
		return digits, true
	case "filesize":
		if !n.whole() {
			return "", false
		}
		i, err := strconv.ParseInt(n.intText(), 10, 64) // the exact signed range
		if err != nil {
			// A float's shortest spelling can overflow (-2^63 prints as
			// -9223372036854776000); its value is still an int64.
			if n.f < -9223372036854775808 || n.f >= 9223372036854775808 {
				return "", false
			}
			i = int64(n.f)
		}
		return humanFileSize(i), true
	}
	return "", false
}

// shiftDecimal multiplies a plain decimal by 10^k exactly (k may be negative).
func shiftDecimal(s string, k int) string {
	sign := ""
	if strings.HasPrefix(s, "-") {
		sign, s = "-", s[1:]
	}
	intPart, frac, _ := strings.Cut(s, ".")
	digits := intPart + frac
	point := len(intPart) + k
	for point > len(digits) {
		digits += "0"
	}
	for point < 0 {
		digits = "0" + digits
		point++
	}
	return normalizeDecimal(sign + digits[:point] + "." + digits[point:])
}

type currencyInfo struct {
	symbol string
	minor  int
}

// currencies is the symbol and minor units of the codes the docs list. Any
// other three-letter code is written before the amount with two decimals.
var currencies = map[string]currencyInfo{
	"USD": {"$", 2}, "EUR": {"€", 2}, "GBP": {"£", 2}, "JPY": {"¥", 0}, "CNY": {"CN¥", 2},
	"CHF": {"CHF ", 2}, "CAD": {"CA$", 2}, "AUD": {"A$", 2}, "NZD": {"NZ$", 2}, "HKD": {"HK$", 2},
	"SGD": {"S$", 2}, "SEK": {"SEK ", 2}, "NOK": {"NOK ", 2}, "DKK": {"DKK ", 2}, "PLN": {"zł ", 2},
	"CZK": {"Kč ", 2}, "HUF": {"Ft ", 2}, "TRY": {"₺", 2}, "RUB": {"₽", 2}, "UAH": {"₴", 2},
	"INR": {"₹", 2}, "KRW": {"₩", 0}, "BRL": {"R$", 2}, "MXN": {"MX$", 2}, "ZAR": {"R ", 2},
	"ILS": {"₪", 2}, "THB": {"฿", 2}, "VND": {"₫", 0}, "ISK": {"ISK ", 0}, "KWD": {"KWD ", 3},
}

func formatCurrency(n decimalNumber, s formatSpec) string {
	code := "USD"
	if raw := s.attr("code"); isCurrencyCode(raw) {
		code = strings.ToUpper(raw) // ASCII only, so ToUpper cannot widen it
	}
	info, known := currencies[code]
	if !known {
		info = currencyInfo{symbol: code + " ", minor: 2}
	}
	symbol := attrText(s, "symbol", info.symbol)
	rounded := roundDecimal(n.abs(), s.decimals(info.minor))
	sign := ""
	if n.negative() && strings.Trim(rounded, "0.") != "" {
		sign = "-"
	}
	amount := groupDecimal(rounded, s)
	if strings.TrimSpace(symbol) == "" {
		return sign + amount
	}
	if s.attr("position") == "after" {
		return sign + amount + " " + strings.TrimSpace(symbol)
	}
	return sign + symbol + amount
}

// formatCompact abbreviates by thousands. Rounding that reaches 1000 carries
// into the next suffix (999950 → 1M). Past T the number grows (2000T).
func formatCompact(n decimalNumber, decimals int) string {
	trim := decimals < 0 // implicit precision drops trailing zeros
	if trim {
		decimals = 1
	}
	units := []string{"", "K", "M", "B", "T"}
	abs := n.abs()
	intPart, _, _ := strings.Cut(abs, ".")
	i := 0
	for i < len(units)-1 && len(intPart) > 3+3*i {
		i++
	}
	text := roundDecimal(shiftDecimal(abs, -3*i), decimals)
	if trim && strings.Contains(text, ".") {
		text = strings.TrimRight(strings.TrimRight(text, "0"), ".")
	}
	if i < len(units)-1 {
		if ip, _, _ := strings.Cut(text, "."); len(ip) > 3 {
			i++
			text = roundDecimal(shiftDecimal(abs, -3*i), decimals)
			if trim && strings.Contains(text, ".") {
				text = strings.TrimRight(strings.TrimRight(text, "0"), ".")
			}
		}
	}
	if n.negative() && strings.Trim(text, "0.") != "" {
		text = "-" + text
	}
	return text + units[i]
}

func formatOrdinal(text string) string {
	digits := strings.TrimPrefix(text, "-")
	last2 := 0
	if len(digits) >= 2 {
		last2, _ = strconv.Atoi(digits[len(digits)-2:])
	} else {
		last2, _ = strconv.Atoi(digits)
	}
	suffix := "th"
	if last2 < 11 || last2 > 13 {
		switch last2 % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return text + suffix
}

// formatPlural chooses the word by the count's value (1.00 is one, 0.0 is
// zero) and prints the count as written, grouped. Without one= the count is
// bare.
func formatPlural(n decimalNumber, s formatSpec) string {
	r := n.rat()
	count := groupDecimal(n.text, s)
	one := attrWord(s, "one", "")
	if one == "" {
		return count
	}
	if r.Sign() == 0 {
		if zero := attrWord(s, "zero", ""); zero != "" {
			return zero
		}
	}
	word := one
	if new(big.Rat).Abs(r).Cmp(big.NewRat(1, 1)) != 0 {
		word = attrWord(s, "other", one+"s")
	}
	return count + " " + word
}

// --- time ---

// formatRelative works on the exact elapsed time (seconds and nanoseconds
// with a borrow, so it does not saturate the way Time.Sub does past ~292
// years). Units are elapsed: a year is 365 days, a month 30. The unit shown
// first is the largest the delta reaches; the last unit shown is rounded once,
// half up, and a carry moves the window up (59.6 minutes is 1 hour).
func formatRelative(t, now time.Time, precision int) string {
	secs := now.Unix() - t.Unix()
	nanos := int64(now.Nanosecond()) - int64(t.Nanosecond())
	if nanos < 0 {
		secs--
		nanos += 1e9
	}
	delta := new(big.Rat).Add(new(big.Rat).SetInt64(secs), big.NewRat(nanos, 1e9))
	future := delta.Sign() < 0
	delta.Abs(delta)
	if delta.Cmp(big.NewRat(45, 1)) < 0 {
		return "just now"
	}
	sizes := []int64{365 * 86400, 30 * 86400, 7 * 86400, 86400, 3600, 60}
	names := []string{"year", "month", "week", "day", "hour", "minute"}
	text := strings.Join(splitUnits(delta, sizes, precision, func(i int, q int64) string { return plural(q, names[i]) }), " ")
	if future {
		return "in " + text
	}
	return text + " ago"
}

// splitUnits renders total (in the units' measure, exact) with precision
// units from the largest one total reaches. The units before the last are
// whole (floored); the last is rounded once, half up. When the rounding fills
// any shown unit up to the next larger one (59.6 minutes, or 29.75 days at two
// units), the rounded total is decomposed again from its own largest unit, so
// 7199.6 s is 2h, never 1h 60m, and 29.75 days is 1 month, never 4 weeks.
func splitUnits(total *big.Rat, sizes []int64, precision int, render func(int, int64) string) []string {
	size := func(i int) *big.Rat { return new(big.Rat).SetInt64(sizes[i]) }
	var first int
	var qs []int64
	// Each pass either returns or moves to a strictly larger rounded total;
	// with six units at most a few passes are ever needed.
	for pass := 0; pass < 8; pass++ {
		first = len(sizes) - 1
		for i := range sizes {
			if total.Cmp(size(i)) >= 0 {
				first = i
				break
			}
		}
		last := first + precision - 1
		if last > len(sizes)-1 {
			last = len(sizes) - 1
		}
		rem := new(big.Rat).Set(total)
		qs = make([]int64, last-first+1)
		for i := first; i < last; i++ {
			x := new(big.Rat).Quo(rem, size(i))
			q := new(big.Int).Quo(x.Num(), x.Denom())
			qs[i-first] = q.Int64()
			rem.Sub(rem, new(big.Rat).Mul(new(big.Rat).SetInt(q), size(i)))
		}
		ql := roundHalfUp(new(big.Rat).Quo(rem, size(last)))
		qs[last-first] = ql.Int64()
		rounded := new(big.Rat).Sub(total, rem)
		rounded.Add(rounded, new(big.Rat).Mul(new(big.Rat).SetInt(ql), size(last)))

		// Valid when no tail of the shown units reaches the unit above it.
		carried := first > 0 && rounded.Cmp(size(first-1)) >= 0
		tail := new(big.Rat)
		for i := last; i > first && !carried; i-- {
			tail.Add(tail, new(big.Rat).Mul(new(big.Rat).SetInt64(qs[i-first]), size(i)))
			carried = tail.Cmp(size(i-1)) >= 0
		}
		if !carried {
			break
		}
		total = rounded
	}
	var parts []string
	for i, q := range qs {
		if q != 0 {
			parts = append(parts, render(first+i, q))
		}
	}
	return parts
}

// formatAge is whole years from born to the render's now. A date-only value is
// a civil date and is not converted; an instant is converted to tz= (UTC by
// default) and its civil date taken.
func formatAge(born time.Time, dateOnly bool, s formatSpec) (string, bool) {
	loc := time.UTC
	if l, ok, _ := loadZone(s.attr("tz"), s.zones); ok {
		loc = l
	}
	if !dateOnly {
		born = born.In(loc)
	}
	now := s.now().In(loc)
	by, bm, bd := born.Date()
	ny, nm, nd := now.Date()
	if ny < by || ny == by && (nm < bm || nm == bm && nd < bd) {
		return "", false
	}
	if bm == time.February && bd == 29 && !isLeap(ny) {
		bm, bd = time.March, 1
	}
	years := ny - by
	if nm < bm || nm == bm && nd < bd {
		years--
	}
	return strconv.Itoa(years), true
}

func isLeap(y int) bool { return y%4 == 0 && (y%100 != 0 || y%400 == 0) }

var durationUnits = map[string]int64{"ms": 1, "s": 1000, "min": 60000, "h": 3600000, "d": 86400000}

func formatDuration(n decimalNumber, s formatSpec) (string, bool) {
	unit := s.attr("unit")
	if unit == "" {
		unit = "s"
	}
	scale, ok := durationUnits[unit]
	if !ok {
		return "", false
	}
	ms := new(big.Rat).Mul(n.rat(), new(big.Rat).SetInt64(scale))
	sign := ""
	if ms.Sign() < 0 {
		sign = "-"
		ms.Abs(ms)
	}
	if ms.Cmp(big.NewRat(9e15, 1)) > 0 {
		return "", false
	}
	// Every branch rounds the exact millisecond value once, to the unit it
	// shows last.
	style := s.attr("style")
	if style == "clock" {
		total := roundHalfUp(new(big.Rat).Quo(ms, big.NewRat(1000, 1))).Int64()
		if total == 0 {
			sign = ""
		}
		h, m, sec := total/3600, total%3600/60, total%60
		if h > 0 {
			return sign + strconv.FormatInt(h, 10) + ":" + pad2(m) + ":" + pad2(sec), true
		}
		return sign + strconv.FormatInt(m, 10) + ":" + pad2(sec), true
	}
	long := style == "long"
	if whole := roundHalfUp(ms).Int64(); whole < 1000 {
		if whole == 0 {
			sign = ""
		}
		if long {
			return sign + plural(whole, "millisecond"), true
		}
		return sign + strconv.FormatInt(whole, 10) + "ms", true
	}
	sizes := []int64{86400000, 3600000, 60000, 1000}
	shortNames := []string{"d", "h", "m", "s"}
	longNames := []string{"day", "hour", "minute", "second"}
	parts := splitUnits(ms, sizes, attrInt(s, "precision", 2, 1, 4), func(i int, q int64) string {
		if long {
			return plural(q, longNames[i])
		}
		return strconv.FormatInt(q, 10) + shortNames[i]
	})
	if long {
		return sign + strings.Join(parts, ", "), true
	}
	return sign + strings.Join(parts, " "), true
}

func pad2(n int64) string {
	if n < 10 {
		return "0" + strconv.FormatInt(n, 10)
	}
	return strconv.FormatInt(n, 10)
}

func plural(n int64, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.FormatInt(n, 10) + " " + word + "s"
}

// --- booleans and text ---

func formatYesNo(v reflect.Value, s formatSpec) (string, bool) {
	var b bool
	switch v.Kind() {
	case reflect.Bool:
		b = v.Bool()
	case reflect.String:
		if len(v.String()) > 64 || s.protected(v.String()) {
			return "", false
		}
		switch strings.ToLower(strings.TrimSpace(v.String())) {
		case "true":
			b = true
		case "false":
		default:
			return "", false
		}
	default:
		return "", false
	}
	if b {
		return attrText(s, "yes", "Yes"), true
	}
	return attrText(s, "no", "No"), true
}

// formatScalarText is the text of a string, number or boolean, or of a struct
// that renders as one (a URL). Containers are not text.
func formatScalarText(v reflect.Value) (string, bool) {
	if v.Kind() == reflect.Struct && v.CanInterface() {
		if t, isTime := v.Interface().(time.Time); isTime {
			// The text it renders as with no format (RFC3339), not
			// Time.String's "2006-01-02 15:04:05 +0000 UTC".
			return formatTimeValue(t, "", ""), true
		}
		if st, ok := v.Interface().(fmt.Stringer); ok {
			return st.String(), true
		}
		if v.CanAddr() {
			if st, ok := v.Addr().Interface().(fmt.Stringer); ok {
				return st.String(), true
			}
		}
		return "", false
	}
	switch v.Kind() {
	case reflect.String, reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64:
		return formatFieldValue(v), true
	}
	return "", false
}

func formatText(text string, s formatSpec) (string, bool) {
	switch s.Format {
	case "upper":
		return strings.ToUpper(text), true
	case "lower":
		return strings.ToLower(text), true
	case "title":
		return titleWords(text), true
	case "truncate":
		return truncateText(text, attrInt(s, "length", 50, 1, 1000), attrText(s, "ellipsis", "…")), true
	case "initials":
		return initials(text, attrInt(s, "max", 2, 1, 4)), true
	case "host":
		return urlHost(text, s.attr("www") != "keep")
	}
	return "", false
}

func titleWords(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	start := true
	for _, r := range text {
		switch {
		case unicode.IsSpace(r):
			start = true
		case start && unicode.IsLetter(r):
			// The word's first letter, after any leading punctuation.
			r = unicode.ToTitle(r)
			start = false
		case unicode.IsNumber(r):
			start = false // 3rd stays 3rd
		}
		b.WriteRune(r)
	}
	return b.String()
}

// clusterExtender reports a rune that belongs to the character before it: a
// combining mark, a variation selector, a zero-width joiner, or an emoji
// modifier.
func clusterExtender(r rune) bool {
	return unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Mc, r) ||
		r == 0x200D || r == 0x200C || r == 0xFF9E || r == 0xFF9F || (r >= 0xFE00 && r <= 0xFE0F) || (r >= 0x1F3FB && r <= 0x1F3FF) || (r >= 0xE0020 && r <= 0xE007F)
}

// truncateText cuts text to at most length runes, ellipsis not counted. It
// breaks at the last whitespace when that keeps at least half the length, never
// inside a character's combining marks or a joined emoji, and reads only the
// prefix it needs.
func truncateText(text string, length int, ellipsis string) string {
	// Find the byte offset after length runes, and the rune that follows.
	cut, count := 0, 0
	for cut < len(text) && count < length {
		_, size := utf8.DecodeRuneInString(text[cut:])
		cut += size
		count++
	}
	if cut >= len(text) {
		return text
	}
	prefix := text[:cut]
	next, _ := utf8.DecodeRuneInString(text[cut:])
	if !unicode.IsSpace(next) {
		// Prefer a word boundary that keeps at least half.
		// The half counts what survives the final trim: runes up to the
		// last one that is not space or ,;:.
		runeIdx, kept := 0, 0
		best := -1
		for i, r := range prefix {
			if unicode.IsSpace(r) && 2*kept >= length {
				best = i
			}
			runeIdx++
			if !unicode.IsSpace(r) && r != ',' && r != ';' && r != ':' {
				kept = runeIdx
			}
		}
		if best >= 0 {
			prefix = prefix[:best]
		} else {
			// Mid-word: back off over anything that extends the previous
			// character, and over a ZWJ-joined sequence.
			for {
				r, size := utf8.DecodeRuneInString(text[len(prefix):])
				if size == 0 || !clusterExtender(r) {
					break
				}
				// The rune after the cut extends the last kept one: drop the
				// last kept character and its extenders.
				prefix = dropLastCluster(prefix)
				if prefix == "" {
					break
				}
			}
		}
	}
	// Trim trailing space and ,;: and never end on a joiner, which would
	// leave it dangling; each can expose the other.
	out := prefix
	for {
		trimmed := strings.TrimRightFunc(out, func(r rune) bool {
			return unicode.IsSpace(r) || r == ',' || r == ';' || r == ':'
		})
		// trimmed is a prefix of text, so the rune after it is known.
		if r, size := utf8.DecodeLastRuneInString(trimmed); size > 0 {
			next, _ := utf8.DecodeRuneInString(text[len(trimmed):])
			before := trimmed[:len(trimmed)-size]
			switch {
			case endsInLinker(trimmed) && isConjunctConsonant(nextBase(text[len(trimmed):])):
				trimmed = dropLastCluster(trimmed) // half a conjunct
			case r == 0x200D && zwjJoins(before, next):
				trimmed = dropLastCluster(trimmed) // a dangling joiner
			case isRegionalIndicator(r) && isRegionalIndicator(next) && trailingRegionalIndicators(trimmed)%2 == 1:
				trimmed = before // half a flag
			}
		}
		if trimmed == out {
			break
		}
		out = trimmed
	}
	return out + ellipsis
}

// isVirama reports a virama (canonical combining class 9).
func isVirama(r rune) bool {
	return norm.NFC.PropertiesString(string(r)).CCC() == 9
}

// endsInLinker reports s ending in the left half of a GB9c conjunct: an
// InCB consonant, then marks and linkers including at least one linker. A
// ZWNJ stops the conjunct (it is not InCB=Extend).
func endsInLinker(s string) bool {
	linked := false
	for s != "" {
		r, size := utf8.DecodeLastRuneInString(s)
		switch {
		case r == 0x200C:
			return false
		case isLinker(r):
			linked = true
		case isInCBExtend(r):
		case clusterExtender(r):
			return false // a spacing vowel sign (Mc) or other non-InCB extender
		default:
			return linked && isConjunctConsonant(r)
		}
		s = s[:len(s)-size]
	}
	return false
}

// isInCBExtend approximates Indic_Conjunct_Break=Extend: nonspacing and
// enclosing marks and ZWJ, not spacing marks (ा) or ZWNJ.
func isInCBExtend(r rune) bool {
	return r == 0x200D || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r)
}

// nextBase is the first rune of s that is not a mark or a joiner.
func nextBase(s string) rune {
	for _, r := range s {
		if !clusterExtender(r) {
			return r
		}
	}
	return 0
}

// zwjJoins reports whether a ZWJ that follows before joins next into one
// character. After a virama it joins only a conjunct consonant (क्‍ष);
// before anything else it completes the character (Malayalam's legacy
// chillu ന്‍, even before Latin text). Any other ZWJ joins what follows (an
// emoji sequence).
func zwjJoins(before string, next rune) bool {
	if r, size := utf8.DecodeLastRuneInString(before); size > 0 && isVirama(r) {
		// GB9c: a consonant on both sides of the linker.
		return endsInLinker(before) && isConjunctConsonant(next)
	}
	return true
}

// inCBConsonant is Indic_Conjunct_Break=Consonant from Unicode 15.1
// DerivedCoreProperties.txt (UAX #29 GB9c): the consonants of Devanagari,
// Bengali, Gujarati, Oriya, Telugu and Malayalam. Not independent vowels
// (അ) or chillus.
var inCBConsonant = &unicode.RangeTable{R16: []unicode.Range16{
	{0x0915, 0x0939, 1}, {0x0958, 0x095F, 1}, {0x0978, 0x097F, 1},
	{0x0995, 0x09A8, 1}, {0x09AA, 0x09B0, 1}, {0x09B2, 0x09B2, 1}, {0x09B6, 0x09B9, 1},
	{0x09DC, 0x09DD, 1}, {0x09DF, 0x09DF, 1}, {0x09F0, 0x09F1, 1},
	{0x0A95, 0x0AA8, 1}, {0x0AAA, 0x0AB0, 1}, {0x0AB2, 0x0AB3, 1}, {0x0AB5, 0x0AB9, 1}, {0x0AF9, 0x0AF9, 1},
	{0x0B15, 0x0B28, 1}, {0x0B2A, 0x0B30, 1}, {0x0B32, 0x0B33, 1}, {0x0B35, 0x0B39, 1},
	{0x0B5C, 0x0B5D, 1}, {0x0B5F, 0x0B5F, 1}, {0x0B71, 0x0B71, 1},
	{0x0C15, 0x0C28, 1}, {0x0C2A, 0x0C39, 1}, {0x0C58, 0x0C5A, 1},
	{0x0D15, 0x0D3A, 1},
}}

// isConjunctConsonant reports Indic_Conjunct_Break=Consonant. A linker joins
// only these, never a Latin letter or an independent vowel.
func isConjunctConsonant(r rune) bool { return unicode.Is(inCBConsonant, r) }

// isLinker reports Indic_Conjunct_Break=Linker: the viramas of the six GB9c
// scripts.
func isLinker(r rune) bool {
	switch r {
	case 0x094D, 0x09CD, 0x0ACD, 0x0B4D, 0x0C4D, 0x0D4D:
		return true
	}
	return false
}

func isRegionalIndicator(r rune) bool { return r >= 0x1F1E6 && r <= 0x1F1FF }

// trailingRegionalIndicators counts the regional indicators s ends with.
// They pair from the start of the run, so an odd count ends half a flag.
func trailingRegionalIndicators(s string) int {
	n := 0
	for s != "" {
		r, size := utf8.DecodeLastRuneInString(s)
		if !isRegionalIndicator(r) {
			break
		}
		n++
		s = s[:len(s)-size]
	}
	return n
}

// dropLastCluster removes the last character of s with its extenders, and a
// joined sequence ending in a ZWJ.
func dropLastCluster(s string) string {
	for s != "" {
		r, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
		if !clusterExtender(r) {
			// r is a base; if a ZWJ precedes it, the sequence continues.
			if pr, psize := utf8.DecodeLastRuneInString(s); psize > 0 && pr == 0x200D && zwjJoins(s[:len(s)-psize], r) {
				s = s[:len(s)-psize]
				continue
			}
			return s
		}
	}
	return s
}

// initials takes the first letter of the first max-1 words and of the last
// word (max 1: the first word only). Words that do not start with a letter are
// skipped. The input is capped by maxTextFormatBytes.
func initials(text string, max int) string {
	// One pass, no per-word allocation: keep the first max-1 initials and
	// the last one seen (max is at most 4).
	var head [4]rune
	n := 0
	var last rune
	extra := false // an initial past the head was seen
	start := true
	for _, r := range text {
		if unicode.IsSpace(r) {
			start = true
			continue
		}
		if !start {
			continue
		}
		start = false
		if !unicode.IsLetter(r) {
			continue
		}
		r = unicode.ToUpper(r)
		if n < max {
			head[n] = r
			n++
			continue
		}
		last, extra = r, true
	}
	if extra && max > 1 {
		head[max-1] = last
	}
	return string(head[:n])
}

// urlHost is the host of an absolute http(s) URL, lower-cased, without port,
// brackets or a trailing dot.
func urlHost(text string, stripWWW bool) (string, bool) {
	// Parse the authority alone: the path, query and fragment can be long
	// and escaped, and the host never depends on them.
	text = strings.TrimSpace(text)
	scheme, rest, found := strings.Cut(text, "://")
	if !found || !strings.EqualFold(scheme, "http") && !strings.EqualFold(scheme, "https") {
		return "", false
	}
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		rest = rest[:i]
	}
	if i := strings.LastIndexByte(rest, '@'); i >= 0 {
		rest = rest[i+1:] // userinfo, which may be long and escaped
	}
	u, err := url.Parse("http://" + rest)
	if err != nil || u.Hostname() == "" {
		return "", false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if stripWWW {
		host = strings.TrimPrefix(host, "www.")
	}
	if host == "" {
		return "", false
	}
	return host, true
}

const (
	listMaxShown       = 100
	listMaxVisited     = 1000
	listMaxElementText = 1 << 10
	listMaxOutput      = 16 << 10
)

// formatList joins an array's elements. Shown elements must be scalars or
// structs with a string Name field (a Tag, a Group); nil elements are skipped
// and not counted. Anything else and the value is not a list here.
func formatList(v reflect.Value, s formatSpec) (string, bool) {
	if v.Kind() != reflect.Slice && v.Kind() != reflect.Array {
		return "", false
	}
	if v.Kind() == reflect.Slice && v.Type().Elem().Kind() == reflect.Uint8 {
		return "", false // []byte, json.RawMessage: bytes, not a list
	}
	sep := attrText(s, "sep", ", ")
	last := attrText(s, "last", sep)
	max := attrInt(s, "max", listMaxShown, 1, listMaxShown)
	var parts []string
	extra := 0
	visited := v.Len()
	if visited > listMaxVisited {
		visited = listMaxVisited
	}
	for i := 0; i < visited; i++ {
		e := v.Index(i)
		for e.Kind() == reflect.Ptr || e.Kind() == reflect.Interface {
			if e.IsNil() {
				break
			}
			e = e.Elem()
		}
		if (e.Kind() == reflect.Ptr || e.Kind() == reflect.Interface) && e.IsNil() {
			continue
		}
		if len(parts) == max {
			extra++
			continue
		}
		text, ok := listElementText(e)
		if !ok || len(text) > listMaxElementText {
			// A container it cannot show renders empty (then the caller's
			// fallback), never the recursive no-format rendering.
			return "", true
		}
		parts = append(parts, text)
	}
	more := attrWord(s, "more", "more")
	switch {
	case v.Len() > visited:
		// The tail was not read, so its size is not known.
		parts = append(parts, more)
	case extra > 0:
		parts = append(parts, strconv.Itoa(extra)+" "+more)
	}
	// The exact size of the join: at most 101 parts of 1 KiB each, so it is
	// cheap to measure before building.
	size := 0
	for i, p := range parts {
		size += len(p)
		switch {
		case i == 0:
		case i == len(parts)-1:
			size += len(last)
		default:
			size += len(sep)
		}
	}
	if size > listMaxOutput {
		return "", true
	}
	var b strings.Builder
	b.Grow(size)
	for i, p := range parts {
		if i > 0 {
			if i == len(parts)-1 {
				b.WriteString(last)
			} else {
				b.WriteString(sep)
			}
		}
		b.WriteString(p)
	}
	return b.String(), true
}

func listElementText(e reflect.Value) (string, bool) {
	if !e.IsValid() {
		return "", false
	}
	if e.Kind() == reflect.Struct {
		// A struct's Name comes first, as documented, even when the struct
		// also has a String method. By index, with the error: an embedded
		// nil pointer on the way to Name would panic in FieldByName.
		if sf, found := e.Type().FieldByName("Name"); found {
			if f, err := e.FieldByIndexErr(sf.Index); err == nil && f.Kind() == reflect.String && f.CanInterface() {
				return f.String(), true
			}
		}
	}
	if text, ok := formatScalarText(e); ok {
		return text, true
	}
	if e.Kind() == reflect.Struct {
		if t, ok := e.Interface().(time.Time); ok {
			return t.Format(time.RFC3339), true
		}
	}
	return "", false
}
