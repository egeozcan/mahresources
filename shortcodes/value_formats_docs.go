package shortcodes

import "strings"

// valueFormatShortcodes are the shortcodes whose format= takes the value
// formats, and what part of the table each takes.
var valueFormatShortcodes = map[string]bool{"property": true, "meta": true, "item": true, "mrql": true, "calc": true, "stats": true}

// valueFormatNames lists the table's formats, numeric ones only when
// numericOnly.
func valueFormatNames(numericOnly bool) []string {
	var names []string
	for _, f := range valueFormats {
		if !numericOnly || f.Numeric {
			names = append(names, f.Name)
		}
	}
	return names
}

// valueFormatSummary is one line per format for an attribute description.
func valueFormatSummary(numericOnly bool) string {
	var b strings.Builder
	for _, f := range valueFormats {
		if numericOnly && !f.Numeric {
			continue
		}
		if b.Len() > 0 {
			b.WriteString(" ")
		}
		b.WriteString(f.Name + ": " + f.Description)
		if f.LayoutNote != "" && !numericOnly {
			b.WriteString(" " + f.LayoutNote)
		}
	}
	return b.String()
}

// withValueFormatDocs fills in the format= enum and the format attributes of
// the value shortcodes from the table, so docs, autocomplete and lint follow
// value_formats.go.
func withValueFormatDocs(docs []BuiltinDoc) []BuiltinDoc {
	for i := range docs {
		d := &docs[i]
		if !valueFormatShortcodes[d.Name] {
			continue
		}
		numericOnly := d.Name == "calc" || d.Name == "stats"
		have := map[string]bool{}
		for j := range d.Attrs {
			a := &d.Attrs[j]
			have[a.Name] = true
			if a.Name != "format" {
				continue
			}
			switch d.Name {
			case "calc":
				a.Enum = append([]string{"number", "grouped", "percent"}, filterOut(valueFormatNames(true), "number", "grouped", "percent")...)
				a.Description = "number is a plain decimal (1234567.89, the default); grouped puts a separator between every three integer digits (1,234,567.89, not locale-aware); percent multiplies the result by 100 and appends % (0.256 gives 25.6%). The other number formats of [property] apply too; a result one cannot show renders default. The output is HTML-escaped. " + valueFormatSummary(true)
			case "stats":
				a.Enum = valueFormatNames(true)
				a.Description = "Formats the numeric statistic (plain integer when omitted). Use filesize for byte metrics (own_resource_size, tree_resource_size), grouped/compact for counts, or plural with one=/other=/zero=. The output is HTML-escaped. " + valueFormatSummary(true)
			case "mrql":
				// The enum stays the layouts: completion cannot tell the two
				// modes apart, and a value format offered without value= does
				// nothing.
				a.ValueModeEnum = valueFormatNames(false)
				a.Description = "Result layout: table, list, compact or custom; empty auto-resolves to custom templates when available. With value=, it is instead the value's format, as on [property] (there list joins an array and compact abbreviates a number): " + strings.Join(valueFormatNames(false), ", ") + "."
			default:
				prefix := ""
				if d.Name == "meta" {
					prefix = "With inline only. "
				}
				a.Enum = valueFormatNames(false)
				a.Description = prefix + "Post-processes the value. A value that is not the format's input renders unchanged. An unknown format is ignored: the value renders as with no format, so layout= still applies. " + valueFormatSummary(false)
			}
		}
		for _, f := range valueFormats {
			if numericOnly && !f.Numeric {
				continue
			}
			for _, name := range f.Attrs {
				if have[name] {
					continue
				}
				have[name] = true
				va := valueFormatAttrs[name]
				d.Attrs = append(d.Attrs, DocAttr{
					Name: va.Name, Type: va.Type, Default: va.Default, Enum: va.Enum,
					Description: "Value format attribute (" + strings.Join(formatsReading(name, numericOnly), ", ") + "). " + va.Description,
				})
			}
		}
	}
	return docs
}

// formatsReading lists the formats that read attribute name.
func formatsReading(name string, numericOnly bool) []string {
	var out []string
	for _, f := range valueFormats {
		if numericOnly && !f.Numeric {
			continue
		}
		for _, a := range f.Attrs {
			if a == name {
				out = append(out, f.Name)
			}
		}
	}
	return out
}

func filterOut(names []string, drop ...string) []string {
	out := names[:0:0]
	for _, n := range names {
		keep := true
		for _, d := range drop {
			if n == d {
				keep = false
			}
		}
		if keep {
			out = append(out, n)
		}
	}
	return out
}
