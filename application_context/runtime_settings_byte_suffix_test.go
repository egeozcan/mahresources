package application_context

import "testing"

// A suffixed value whose product does not fit int64 must be rejected, not
// wrapped: "9999999999T" multiplied by 1<<40 used to come back as a small or
// negative number that could then pass a bounds check.
func TestParseIntWithByteSuffix_RejectsOverflow(t *testing.T) {
	for _, raw := range []string{"9999999999T", "-9999999999T", "9999999999999G"} {
		if v, err := parseIntWithByteSuffix(raw); err == nil {
			t.Errorf("parseIntWithByteSuffix(%q) = %d, want an overflow error", raw, v)
		}
	}
}

func TestParseIntWithByteSuffix_AcceptsInRangeValues(t *testing.T) {
	cases := map[string]int64{"2G": 2 << 30, "8388607T": 8388607 << 40, "-1K": -1024, "1048576": 1048576}
	for raw, want := range cases {
		got, err := parseIntWithByteSuffix(raw)
		if err != nil || got != want {
			t.Errorf("parseIntWithByteSuffix(%q) = %d, %v; want %d", raw, got, err, want)
		}
	}
}
