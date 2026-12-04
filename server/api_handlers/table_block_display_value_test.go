package api_handlers

import (
	"encoding/json"
	"math"
	"testing"
	"time"
)

// Every value tableBlockDisplayValue returns must encode: one value JSON cannot
// hold makes the encoder fail and the table endpoint answer with an empty body.
func TestTableBlockDisplayValueAlwaysEncodes(t *testing.T) {
	cases := map[string]struct {
		in   any
		want any
	}{
		"+Inf":          {math.Inf(1), "Infinity"},
		"-Inf":          {math.Inf(-1), "-Infinity"},
		"NaN":           {math.NaN(), "NaN"},
		"finite float":  {1.5, 1.5},
		"year 10000":    {time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC), "10000-01-01 00:00:00 +0000 UTC"},
		"offset of 24h": {time.Date(2026, 1, 1, 0, 0, 0, 0, time.FixedZone("", 24*3600)), "2026-01-01 00:00:00 +2400 +2400"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got := tableBlockDisplayValue(c.in)
			if _, err := json.Marshal(got); err != nil {
				t.Fatalf("%#v does not encode: %v", got, err)
			}
			if got != c.want {
				t.Errorf("got %#v, want %#v", got, c.want)
			}
		})
	}
	ordinary := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if got := tableBlockDisplayValue(ordinary); got != ordinary {
		t.Errorf("an ordinary time changed: %#v", got)
	}
}
