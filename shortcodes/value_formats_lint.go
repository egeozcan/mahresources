package shortcodes

import (
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ownAttrs is each value shortcode's attributes before the value-format ones
// were added: an attribute the shortcode reads itself is never "no effect".
var ownAttrs = func() map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for _, d := range builtinDocsBase() {
		if !valueFormatShortcodes[d.Name] {
			continue
		}
		set := map[string]bool{}
		for _, a := range d.Attrs {
			set[a.Name] = true
		}
		out[d.Name] = set
	}
	return out
}()

// metaInlineOnlyAttrs lists, sorted, the attributes present on a [meta] that
// only its inline form reads: format, layout and the value-format attributes.
func metaInlineOnlyAttrs(attrs map[string]string) []string {
	out := []string{"format", "layout"}
	for name := range attrs {
		if _, ok := valueFormatAttrs[name]; ok {
			out = append(out, name)
		}
	}
	sort.Strings(out[2:])
	return out
}

// numericSeparators reports effective separators that keep a number numeric:
// a dropped or oversized one is the default, and "none" or "" writes none.
func numericSeparators(attrs map[string]string) bool {
	spec := formatSpec{Attrs: attrs}
	t := attrText(spec, "thousands", ",")
	p := attrText(spec, "point", ".")
	return (t == "," || t == "" || t == "none") && (p == "." || p == "")
}

// calcEmitsText reports a [calc] whose output can hold more than a number:
// letters, spaces or author text. Calc's own number, percent and plain
// grouped output without a thousands separator stays quiet, so numeric CSS
// keeps linting clean.
func calcEmitsText(attrs map[string]string) bool {
	format := strings.TrimSpace(attrs["format"])
	switch format {
	case "", "number", "percent":
		return false
	case "pad", "age":
		// Only digits, or default= as written (pad on a fraction, age on
		// a non-date), which can be text or carry spaces.
		def := attrs["default"]
		return def != "" && !calcNumericString.MatchString(def)
	case "filesize":
		return true // 2.0 KB: a space and letters
	case "grouped":
		// Grouping is the point, and 1,500 is not a CSS number: only no
		// thousands separator and a numeric fallback stay numeric.
		def := attrs["default"]
		t := attrText(formatSpec{Attrs: attrs}, "thousands", ",")
		return !numericSeparators(attrs) || !(t == "" || t == "none") || def != "" && !calcNumericString.MatchString(def)
	case "currency":
		// Numeric only with no symbol (symbol="" drops even an unknown
		// code's), numeric separators and a numeric fallback.
		spec := formatSpec{Attrs: attrs}
		_, symbolSet := attrs["symbol"]
		def := attrs["default"]
		// Currency groups by default, and 1,500.00 is not a CSS number.
		t := attrText(spec, "thousands", ",")
		return !symbolSet || strings.TrimSpace(attrText(spec, "symbol", "x")) != "" || !numericSeparators(attrs) ||
			!(t == "" || t == "none") ||
			def != "" && !calcNumericString.MatchString(def)
	}
	return isNewValueFormat(format)
}

// mrqlResultLayouts are the [mrql] format= values that name a result layout
// (renderFlat); every other value renders the default one.
var mrqlResultLayouts = map[string]bool{"table": true, "list": true, "compact": true, "custom": true}

// epochUnits are the units a number read as a timestamp takes.
var epochUnits = map[string]bool{"s": true, "ms": true}

// activeFormatAttrs is the set of value-format attributes (and layout) a
// render with this format and layout reads. Render and lint share it.
func activeFormatAttrs(format string, layoutSet bool) map[string]bool {
	active := map[string]bool{}
	f, known := valueFormatByName[format]
	switch {
	case known && isNewValueFormat(format):
		for _, a := range f.Attrs {
			active[a] = true
		}
		if format == "unix" {
			active["layout"] = true
		}
	case format == "date" || format == "datetime" || format == "time" || layoutSet:
		active["tz"], active["unit"], active["layout"] = true, true, true
	}
	return active
}

// lintValueFormat checks format= and the value-format attributes of [property],
// [meta], [item], [mrql] and [calc]. zones is the lint pass's tz= allowance.
func lintValueFormat(tk token, zones *zoneLookups, add func(start, end int, severity, msg string)) {
	label := "[" + tk.name + "]"
	// The renderer matches the name exactly, except [calc] and [stats], which trim it.
	format := tk.attrs["format"]
	numericOnly := tk.name == "calc" || tk.name == "stats"
	if numericOnly {
		format = strings.TrimSpace(format)
	}
	// The renderer's own mode predicates.
	switch tk.name {
	case "meta":
		if tk.attrs["inline"] != "true" {
			return // the inline-only warning covers it
		}
	case "mrql":
		if tk.attrs["value"] == "" {
			// format= is the result layout; the value-format options do
			// nothing there.
			names := make([]string, 0, len(tk.attrs))
			for name := range tk.attrs {
				if _, isFormatAttr := valueFormatAttrs[name]; isFormatAttr && !ownAttrs["mrql"][name] || name == "layout" && tk.attrs[name] != "" {
					names = append(names, name)
				}
			}
			sort.Strings(names)
			for _, name := range names {
				add(tk.start, tk.end, SeverityWarning, label+" "+name+"= has no effect without value=")
			}
			// A value format names no result layout: the default one renders.
			if _, isValueFormat := valueFormatByName[format]; isValueFormat && !mrqlResultLayouts[format] {
				add(tk.start, tk.end, SeverityWarning, label+` format="`+format+`" has no effect without value=; the result renders in the default layout`)
			}
			return
		}
	}
	if tk.name == "calc" && !calcFormatAllowed(format) {
		return // lintCalc reports the format; rendering reads no option
	}
	if tk.name == "stats" && !statsFormatAllowed(format) {
		return // case "stats" in Lint reports the format; rendering reads no option
	}
	_, known := valueFormatByName[format]
	if format != "" && !known && !numericOnly {
		add(tk.start, tk.end, SeverityWarning,
			label+` format="`+format+`" is not a known format, so it is ignored`)
	}
	// Options as the renderer reads them (formatSpec.attr): one over
	// maxAttrBytes is unset. [calc] and [stats] have no layout, so they never
	// activate the timestamp options.
	opt := formatSpecFrom(tk.attrs).attr
	_, layoutSet := tk.attrs["layout"]
	if numericOnly {
		layoutSet = false
	}
	active := activeFormatAttrs(format, layoutSet && tk.attrs["layout"] != "")
	indexMode := tk.name == "item" && tk.attrs["index"] == "true" && !isNewValueFormat(format)
	if layout := tk.attrs["layout"]; !numericOnly && !indexMode && active["layout"] && len(layout) > maxAttrBytes && (format == "unix" || opt("unit") != "") {
		add(tk.start, tk.end, SeverityWarning, label+" layout= is longer than "+itoa(maxAttrBytes)+" bytes, so a timestamp number ignores it")
	}
	if layout := tk.attrs["layout"]; len(layout) > maxAttrBytes && !isNewValueFormat(format) &&
		format != "date" && format != "datetime" && format != "time" {
		// The oversized layout does not select timestamp mode (epochLayout),
		// so unit= has nothing to do.
		delete(active, "unit")
	}
	if format == "duration" && opt("style") == "clock" {
		delete(active, "precision") // the clock always shows h:mm:ss
	}
	if indexMode {
		// The position takes only the new formats; everything else is inert.
		if format != "" && known {
			add(tk.start, tk.end, SeverityWarning, label+` format="`+format+`" has no effect with index="true"`)
		}
		active = map[string]bool{}
		known = true
	}
	shown := `format="` + format + `"`
	if format == "" {
		shown = "no format"
	}
	if _, set := tk.attrs["layout"]; set && tk.attrs["layout"] != "" && !numericOnly && known && !active["layout"] {
		add(tk.start, tk.end, SeverityWarning, label+" layout= has no effect with "+shown)
	}
	names := make([]string, 0, len(tk.attrs))
	for name := range tk.attrs {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		va, isFormatAttr := valueFormatAttrs[name]
		if !isFormatAttr || ownAttrs[tk.name][name] {
			continue
		}
		if !active[name] {
			// An unknown format still renders (the legacy path), so its
			// inactive options are reported too; [calc] and [stats] error instead.
			if known || format == "" || !numericOnly {
				add(tk.start, tk.end, SeverityWarning, label+" "+name+"= has no effect with "+shown)
			}
			continue
		}
		if msg := valueFormatAttrIssue(format, va, tk.attrs[name], zones); msg != "" {
			add(tk.start, tk.end, SeverityWarning, label+" "+msg)
		}
	}
	// The effective one=: an oversized or too-long value is dropped at render.
	if format == "plural" && attrWord(formatSpec{Attrs: tk.attrs}, "one", "") == "" {
		add(tk.start, tk.end, SeverityError, label+` format="plural" needs one= (the word for a count of 1, e.g. one="photo")`)
	}
}

// valueFormatAttrIssue describes what is wrong with one attribute value, or
// returns "".
func valueFormatAttrIssue(format string, va valueFormatAttr, value string, zones *zoneLookups) string {
	if limit := attrByteCap(va.Name); len(value) > limit {
		return va.Name + "= is longer than " + itoa(limit) + " bytes, so it is ignored"
	}
	v := strings.TrimSpace(value)
	switch va.Name {
	case "unit":
		if v == "" {
			return "" // blank is unset, as at render: seconds
		}
		if format == "duration" {
			if _, ok := durationUnits[v]; !ok {
				return `unit must be ms, s, min, h or d for a duration, not "` + value + `"`
			}
			return ""
		}
		if !epochUnits[v] {
			return `unit must be s or ms for a timestamp, not "` + value + `"`
		}
		return ""
	case "tz":
		_, ok, checked := loadZone(v, zones)
		if !checked {
			return `tz="` + value + `" was not checked: this template names too many time zones to look up in one pass`
		}
		if !ok {
			return `tz="` + value + `" is not a known time zone, so it is ignored`
		}
		return ""
	case "code":
		if !isCurrencyCode(v) {
			return `code must be a three-letter currency code such as EUR, not "` + value + `"`
		}
		return ""
	case "max":
		hi := 100
		if format == "initials" {
			hi = 4
		}
		if n := attrInt(formatSpec{Attrs: map[string]string{"max": v}}, "max", -1, 1, hi); n < 0 {
			return "max must be a whole number from 1 to " + itoa(hi) + `, not "` + value + `"`
		}
		return ""
	case "precision":
		hi := 4
		if format == "relative" {
			hi = 2
		}
		if n := attrInt(formatSpec{Attrs: map[string]string{"p": v}}, "p", -1, 1, hi); n < 0 {
			return "precision must be a whole number from 1 to " + itoa(hi) + `, not "` + value + `"`
		}
		return ""
	}
	switch va.Type {
	case "enum":
		for _, e := range va.Enum {
			if v == e {
				return ""
			}
		}
		return va.Name + " must be one of " + strings.Join(va.Enum, ", ") + `, not "` + value + `"`
	case "number":
		if n := attrInt(formatSpec{Attrs: map[string]string{"n": v}}, "n", -1, va.Min, va.Max); n < 0 {
			return va.Name + " must be a whole number from " + itoa(va.Min) + " to " + itoa(va.Max) + `, not "` + value + `"`
		}
	case "string":
		if va.MaxRunes > 0 && utf8.RuneCountInString(value) > va.MaxRunes {
			return va.Name + " is longer than " + itoa(va.MaxRunes) + " characters, so the default is used"
		}
	}
	return ""
}

func itoa(n int) string { return strconv.Itoa(n) }

func isCurrencyCode(v string) bool {
	if len(v) != 3 {
		return false
	}
	for i := 0; i < 3; i++ {
		c := v[i] | 0x20
		if c < 'a' || c > 'z' {
			return false
		}
	}
	return true
}
