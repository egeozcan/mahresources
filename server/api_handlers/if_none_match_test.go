package api_handlers

import "testing"

func TestIfNoneMatchHits(t *testing.T) {
	const e = `"v2-h-1-1-3"`
	cases := []struct {
		name   string
		values []string
		want   bool
	}{
		{"star alone", []string{"*"}, true},
		{"star padded", []string{" * "}, true},
		{"exact", []string{e}, true},
		{"list match", []string{`"x", ` + e}, true},
		{"weak list no space", []string{`W/"a",W/` + e}, true},
		{"two lines match", []string{`"x"`, e}, true},
		{"no delimiter after tag", []string{`"a"x`}, false},
		{"no delimiter before match", []string{`"a"x, ` + e}, false},
		{"tag then junk", []string{e + `x`}, false},
		{"star line plus tag line", []string{"*", `"x"`}, false},
		{"star in list", []string{`"x", *`}, false},
		{"unterminated", []string{`"v2-h`}, false},
		{"empty", nil, false},
		{"opaque comma", []string{`"a,` + e}, false},
		{"space inside tag", []string{`"a b", ` + e}, false},
		{"tab inside tag", []string{"\"a\tb\", " + e}, false},
		{"space inside tag on separate line", []string{e, `"a b"`}, false},
		{"tab inside tag on separate line", []string{e, "\"a\tb\""}, false},
		{"control byte inside tag on separate line", []string{e, "\"a\x01b\""}, false},
		{"DEL inside tag on separate line", []string{e, "\"a\x7fb\""}, false},
		{"nested quote", []string{e, `"a"b"`}, false},
		{"obs-text in tag is fine", []string{"\"a\xe9b\", " + e}, true},
		{"star with tab padding", []string{"\t*\t"}, true},
		{"star with vertical tab", []string{"\v*"}, false},
		{"star with form feed", []string{"*\f"}, false},
		{"star with NBSP", []string{"\u00a0*"}, false},
		{"star with newline", []string{"*\n"}, false},
	}
	for _, c := range cases {
		if got := ifNoneMatchHits(c.values, e); got != c.want {
			t.Errorf("%s: ifNoneMatchHits(%q) = %v, want %v", c.name, c.values, got, c.want)
		}
	}
}
