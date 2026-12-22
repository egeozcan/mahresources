package fts

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseTextSearch(t *testing.T) {
	word := func(text string) TextWord { return TextWord{Text: text} }
	prefix := func(text string) TextWord { return TextWord{Text: text, Prefix: true} }
	tests := []struct {
		name  string
		input string
		want  TextSearch
	}{
		{"words", "quarterly  review\tnotes", TextSearch{word("quarterly"), word("review"), word("notes")}},
		{"empty", " ", nil},
		{"no letter or digit", "!!! * - _ 🎉 \u0301", nil},
		{"punctuation stays in its word", "report.pdf covid-19 IMG_001", TextSearch{word("report.pdf"), word("covid-19"), word("IMG_001")}},
		{"prefix", "photogr* 2024**", TextSearch{prefix("photogr"), prefix("2024")}},
		{"star elsewhere", "*photo ph*to (photo*)", TextSearch{word("*photo"), word("ph*to"), word("(photo*)")}},
		{"prefix of one character", "a* -b* 1*", TextSearch{word("a"), word("-b"), word("1")}},
		{"prefix of two characters", "ab* a-1* 東京*", TextSearch{prefix("ab"), prefix("a-1"), prefix("東京")}},
		{"repeated words", "run run run* run*", TextSearch{word("run"), prefix("run")}},
		{"other spaces", "東京\u3000旅行 a\x00b", TextSearch{word("東京"), word("旅行"), word("a"), word("b")}},
		{"marks stay in their word", "हिन्दी cafe\u0301", TextSearch{word("हिन्दी"), word("cafe\u0301")}},
		{"invalid UTF-8", "ab\xffcd", TextSearch{word("ab"), word("cd")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ParseTextSearch(tt.input); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ParseTextSearch(%q) = %+v, want %+v", tt.input, got, tt.want)
			}
		})
	}
}

func TestTextSearchQuoting(t *testing.T) {
	search := ParseTextSearch(`o'brien say"cheese* back\slash NOT`)
	if got, want := search.SQLiteMatch(), `"o'brien" "say""cheese"* "back\slash" "NOT"`; got != want {
		t.Errorf("SQLiteMatch = %s, want %s", got, want)
	}
	if got, want := SQLiteLiteral(search.SQLiteMatch()), `'"o''brien" "say""cheese"* "back\slash" "NOT"'`; got != want {
		t.Errorf("SQLiteLiteral = %s, want %s", got, want)
	}
	for in, want := range map[string]string{
		`plain`:   `'plain'`,
		`o'brien`: `'o''brien'`,
		`a\'b`:    `E'a\\''b'`,
		`a\`:      `E'a\\'`,
	} {
		if got := postgresLiteral(in); got != want {
			t.Errorf("postgresLiteral(%s) = %s, want %s", in, got, want)
		}
	}
	filter, args := search.PostgresFilter("notes")
	if n := strings.Count(filter, "?"); n != len(args) {
		t.Errorf("%d placeholders for %d values: %s", n, len(args), filter)
	}
	inline := search.PostgresInlineFilter("notes") + search.PostgresRank("notes")
	if strings.Contains(inline, "?") || !strings.Contains(inline, `E'o''brien back\\slash NOT'`) {
		t.Errorf("the words are not inlined and quoted: %s", inline)
	}
}
