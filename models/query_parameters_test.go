package models

import (
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/jmoiron/sqlx"
)

// runnerText applies the doubling RunReadOnlyQuery does before handing the
// text to sqlx (application_context/query_context.go). It is copied here on
// purpose: the runner is not changed, and the runner tests in
// server/api_tests (ws11_query_*) go through the real RunReadOnlyQuery.
func runnerText(text string) string {
	return strings.ReplaceAll(text, "::", "::::")
}

// sqlxNames returns the names sqlx v1.4.0 reads from text, in order and with
// repeats, by binding it with sqlx.Named and adding each name the bind asks for.
// A compile error (such as "unexpected `:`") is returned as is.
func sqlxNames(text string) ([]string, error) {
	args := map[string]any{}
	for range 500 {
		_, values, err := sqlx.Named(text, args)
		if err == nil {
			names := make([]string, len(values))
			for i, v := range values {
				names[i] = v.(string)
			}
			return names, nil
		}
		const prefix = "could not find name "
		const suffix = " in map[string]interface {}"
		msg := err.Error()
		if !strings.HasPrefix(msg, prefix) {
			return nil, err
		}
		rest := strings.TrimPrefix(msg, prefix)
		end := strings.Index(rest, suffix)
		if end < 0 {
			return nil, fmt.Errorf("unparsed sqlx error: %w", err)
		}
		args[rest[:end]] = rest[:end]
	}
	return nil, fmt.Errorf("too many names in %q", text)
}

// bindExactly binds text the way the runner does, with exactly names as keys.
func bindExactly(text string, names []string) error {
	args := map[string]any{}
	for _, n := range names {
		args[n] = ""
	}
	_, _, err := sqlx.Named(runnerText(text), args)
	return err
}

func TestScanQueryParameters(t *testing.T) {
	many := make([]string, 30)
	manyWant := make([]string, 30)
	for i := range many {
		manyWant[i] = fmt.Sprintf("p%d", i)
		many[i] = ":" + manyWant[i]
	}

	cases := []struct {
		text       string
		want       []string
		sqlxErrors bool // binding exactly want through sqlx fails, as it does at the runner today
	}{
		{text: "SELECT x::int, :id", want: []string{"id"}},
		{text: "SELECT :id::int", want: []string{"id"}, sqlxErrors: true},
		{text: "SELECT CAST(:id AS int)", want: []string{"id"}},
		{text: "x := 1", want: []string{}},
		{text: "SELECT '12:30'", want: []string{"30"}},
		{text: "SELECT '12:30:45'", want: []string{"30", "45"}, sqlxErrors: true},
		{text: "SELECT :abc:def", want: []string{"abc", "def"}, sqlxErrors: true},
		{text: "SELECT :a.b", want: []string{"a.b"}},
		{text: "SELECT :a.b x", want: []string{"a.b"}},
		{text: "x = :a.", want: []string{"a"}},
		{text: "x = :a_", want: []string{"a"}},
		{text: "x = :ab", want: []string{"ab"}},
		{text: "SELECT :a, :a, :b", want: []string{"a", "b"}},
		{text: "SELECT 1", want: []string{}},
		{text: "", want: []string{}},
		{text: ":first, :last", want: []string{"first", "last"}},
		{text: strings.Join(many, ", "), want: manyWant},
		{text: "x = :", want: []string{}},
		{text: "SELECT arr[1:2]", want: []string{"2"}},
		{text: "SELECT 'Re: x'", want: []string{}, sqlxErrors: true},
		{text: "SELECT 1 -- note: x", want: []string{}, sqlxErrors: true},
		{text: "SELECT (:)", want: []string{}, sqlxErrors: true},
		{text: "SELECT :é x", want: []string{}, sqlxErrors: true},
		{text: "SELECT :naïve x", want: []string{}, sqlxErrors: true},
		{text: "SELECT :ê x", want: []string{"ê"}},
		{text: "SELECT :ú x", want: []string{"ú"}},
		{text: "SELECT :a_b", want: []string{"a_b"}},
		{text: "SELECT :_x", want: []string{"_x"}},
		{text: "SELECT :::a", want: []string{"a"}},
		{text: "SELECT a:::b", want: []string{"b"}},
		{text: "SELECT x::int::text", want: []string{}},
		{text: "SELECT x::::int", want: []string{}},
	}
	for _, c := range cases {
		t.Run(c.text, func(t *testing.T) {
			got := ScanQueryParameters(c.text)
			if got == nil {
				t.Fatalf("ScanQueryParameters(%q) = nil, want a non-nil slice", c.text)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("ScanQueryParameters(%q) = %q, want %q", c.text, got, c.want)
			}
			err := bindExactly(c.text, got)
			if c.sqlxErrors && err == nil {
				t.Fatalf("binding %q with %q through sqlx succeeded, want an error", c.text, got)
			}
			if !c.sqlxErrors && err != nil {
				t.Fatalf("binding %q with %q through sqlx: %v", c.text, got, err)
			}
		})
	}
}

// TestScanQueryParametersMatchesSqlx compares the scanner with sqlx itself on
// random text: whenever sqlx compiles the runner's text, the scanner lists
// sqlx's names in first-seen order, without the empty and cut-mid-character
// names no form can send.
func TestScanQueryParametersMatchesSqlx(t *testing.T) {
	alphabet := []string{":", "=", "_", ".", "a", "Z", "1", "é", "ê", "'", "-", "(", ")", " "}
	rng := rand.New(rand.NewSource(20261214))
	compiled := 0
	for range 20000 {
		var b strings.Builder
		for range rng.Intn(25) {
			b.WriteString(alphabet[rng.Intn(len(alphabet))])
		}
		text := b.String()
		names, err := sqlxNames(runnerText(text))
		if err != nil {
			continue
		}
		compiled++
		want := []string{}
		seen := map[string]bool{}
		for _, n := range names {
			if n == "" || !utf8.ValidString(n) || seen[n] {
				continue
			}
			seen[n] = true
			want = append(want, n)
		}
		if got := ScanQueryParameters(text); !reflect.DeepEqual(got, want) {
			t.Fatalf("ScanQueryParameters(%q) = %q, sqlx reads %q (want %q)", text, got, names, want)
		}
	}
	if compiled < 5000 {
		t.Fatalf("only %d of 20000 random texts compiled in sqlx; the comparison is too thin", compiled)
	}
}

func TestQueryHasText(t *testing.T) {
	for text, want := range map[string]bool{"": false, " \n\t": false, "SELECT 1": true, "  x ": true} {
		if got := (Query{Text: text}).HasText(); got != want {
			t.Errorf("Query{Text: %q}.HasText() = %v, want %v", text, got, want)
		}
	}
	if got := (Query{Text: "SELECT :a"}).Parameters(); !reflect.DeepEqual(got, []string{"a"}) {
		t.Errorf("Parameters() = %q", got)
	}
	if got := (Query{}).Parameters(); got == nil || len(got) != 0 {
		t.Errorf("Parameters() on an empty query = %#v, want an empty non-nil slice", got)
	}
}
