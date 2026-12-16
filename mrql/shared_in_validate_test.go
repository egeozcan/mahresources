package mrql

import (
	"strings"
	"testing"
)

// R3-5: validation must reject shared IN / NOT IN with the same positioned
// error the translator gives, so /v1/mrql/validate and saved-query creation
// never accept a form that execution refuses.
func TestValidate_SharedInRejected(t *testing.T) {
	cases := []struct {
		q   string
		pos int
	}{
		{`type = "note" AND shared IN (true)`, 18},
		{`type = "note" AND shared NOT IN (true, false)`, 18},
		{`type = "note" AND shared IN ("abc")`, 18},
	}
	for _, c := range cases {
		t.Run(c.q, func(t *testing.T) {
			ast, err := Parse(c.q)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			err = Validate(ast)
			ve, ok := err.(*ValidationError)
			if !ok {
				t.Fatalf("want *ValidationError, got %T %v", err, err)
			}
			if !strings.Contains(ve.Message, "shared only supports = or != with true or false") {
				t.Errorf("message = %q", ve.Message)
			}
			if ve.Pos != c.pos || ve.Length != len("shared") {
				t.Errorf("pos/length = %d/%d, want %d/%d", ve.Pos, ve.Length, c.pos, len("shared"))
			}
		})
	}

	t.Run("shared = true still valid", func(t *testing.T) {
		ast, err := Parse(`type = "note" AND shared = true`)
		if err != nil {
			t.Fatal(err)
		}
		if err := Validate(ast); err != nil {
			t.Errorf("unexpected: %v", err)
		}
	})
	t.Run("shared IN on resource is not the note field", func(t *testing.T) {
		ast, err := Parse(`type = "resource" AND shared IN (true)`)
		if err != nil {
			t.Fatal(err)
		}
		if err := Validate(ast); err != nil && strings.Contains(err.Error(), "shared only supports") {
			t.Errorf("resource query got the note-only message: %v", err)
		}
	})
}
