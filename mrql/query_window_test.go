package mrql

import "testing"

func TestDropWindow(t *testing.T) {
	for query, want := range map[string]string{
		`type = note ORDER BY name LIMIT 3 OFFSET 1`:           `type = note ORDER BY name`,
		`type = note offset 4`:                                 `type = note`,
		`type = note AND name = " LIMIT 3" AND meta.limit = 2`: `type = note AND name = " LIMIT 3" AND meta.limit = 2`,
		`type = note AND meta.offset = 2 LIMIT 3`:              `type = note AND meta.offset = 2`,
		`type = note`: `type = note`,
	} {
		if got := DropWindow(query); got != want {
			t.Errorf("%s: got %s", query, got)
		}
	}
}

func TestDropLimit(t *testing.T) {
	for query, want := range map[string]string{
		`type = note ORDER BY name LIMIT 3 OFFSET 1`:                `type = note ORDER BY name OFFSET 1`,
		`type = note  limit 4`:                                      `type = note`,
		`type = note  OFFSET 4`:                                     `type = note  OFFSET 4`,
		`type = note AND name = " LIMIT 3" AND meta.limit = 2`:      `type = note AND name = " LIMIT 3" AND meta.limit = 2`,
		`type = note GROUP BY owner COUNT() ORDER BY count LIMIT 3`: `type = note GROUP BY owner COUNT() ORDER BY count`,
		`type = note`: `type = note`,
	} {
		if got := DropLimit(query); got != want {
			t.Errorf("%s: got %s", query, got)
		}
	}
}
