package schemaconcrete

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func mustCompile(t *testing.T, schema string) *CompiledSchema {
	t.Helper()
	cs, err := Compile(context.Background(), schema, CompileOptions{})
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	return cs
}

func TestNoConcreteRulesIsAdvisory(t *testing.T) {
	schema := `{
		"type": "object",
		"required": ["email"],
		"properties": {
			"email": {"type": "string", "format": "email"},
			"count": {"type": "integer", "minimum": 1}
		}
	}`
	cs := mustCompile(t, schema)
	if cs.HasConcrete {
		t.Fatalf("expected HasConcrete=false for advisory schema")
	}
	if cs.Hash != "" {
		t.Fatalf("expected empty hash, got %q", cs.Hash)
	}
	violations, err := cs.Validate([]byte(`{"email": "not-an-email", "count": "oops"}`))
	if err != nil {
		t.Fatalf("Validate error: %v", err)
	}
	if len(violations) != 0 {
		t.Fatalf("expected 0 violations, got %+v", violations)
	}
}

func TestSingleConcretePropertyAndRequiredInteraction(t *testing.T) {
	schema := `{
		"type": "object",
		"required": ["status", "notes"],
		"properties": {
			"status": {"type": "string", "enum": ["open", "closed"], "x-concrete": true},
			"priority": {"type": "integer", "minimum": 1, "maximum": 5, "x-concrete": true},
			"notes": {"type": "string", "minLength": 10}
		}
	}`
	cs := mustCompile(t, schema)
	if !cs.HasConcrete {
		t.Fatalf("expected HasConcrete=true")
	}

	// Missing concrete required "status" fails; missing advisory required "notes" passes.
	vs, err := cs.Validate([]byte(`{}`))
	if err != nil || len(vs) != 1 || vs[0].Path != "status" || vs[0].Keyword != "required" {
		t.Fatalf("expected status required violation, got vs=%+v err=%v", vs, err)
	}

	// Valid status, missing advisory notes, non-conforming advisory notes, omitted optional concrete priority -> passes!
	vs, err = cs.Validate([]byte(`{"status": "open", "notes": 12345}`))
	if err != nil || len(vs) != 0 {
		t.Fatalf("expected valid, got vs=%+v err=%v", vs, err)
	}

	// Optional concrete priority fails when present and invalid.
	vs, err = cs.Validate([]byte(`{"status": "open", "priority": 99}`))
	if err != nil || len(vs) != 1 || vs[0].Path != "priority" {
		t.Fatalf("expected priority violation, got vs=%+v err=%v", vs, err)
	}
}

func TestRootConcreteWithOptOutAndAdditionalUnevaluatedPropertiesFalse(t *testing.T) {
	schema := `{
		"$schema": "https://json-schema.org/draft/2020-12/schema",
		"type": "object",
		"x-concrete": true,
		"required": ["status", "scratch"],
		"additionalProperties": false,
		"unevaluatedProperties": false,
		"properties": {
			"status": {"type": "string", "enum": ["active", "done"]},
			"scratch": {"type": "string", "minLength": 5, "x-concrete": false}
		},
		"patternProperties": {
			"^x_": {"type": "number", "x-concrete": false}
		}
	}`
	cs := mustCompile(t, schema)

	// Opted-out "scratch" can be omitted (removed from required) or carry any value without tripping additionalProperties/unevaluatedProperties: false.
	for _, meta := range []string{
		`{"status": "active"}`,
		`{"status": "active", "scratch": 42, "x_note": "anything"}`,
	} {
		vs, err := cs.Validate([]byte(meta))
		if err != nil || len(vs) != 0 {
			t.Fatalf("expected %s to pass, got vs=%+v err=%v", meta, vs, err)
		}
	}

	// Unknown property still fails additionalProperties: false.
	vs, err := cs.Validate([]byte(`{"status": "active", "unknown": 1}`))
	if err != nil || len(vs) == 0 {
		t.Fatalf("expected unknown property to fail additionalProperties: false")
	}
}

func TestBackupsSystemKeyExemption(t *testing.T) {
	schema := `{
		"type": "object",
		"x-concrete": true,
		"additionalProperties": false,
		"properties": {
			"status": {"type": "string"}
		}
	}`
	cs := mustCompile(t, schema)
	if cs.RootDeclaresBackups {
		t.Fatalf("expected RootDeclaresBackups=false")
	}

	// Top-level "backups" written by MergeGroups/MergeResources must be ignored.
	vs, err := cs.Validate([]byte(`{"status": "ok", "backups": [{"id": 2}]}`))
	if err != nil || len(vs) != 0 {
		t.Fatalf("expected backups key to be exempt, got vs=%+v err=%v", vs, err)
	}

	// If schema explicitly declares "backups", enforce it!
	declaredSchema := `{
		"type": "object",
		"x-concrete": true,
		"properties": {
			"backups": {"type": "string"}
		}
	}`
	cs2 := mustCompile(t, declaredSchema)
	if !cs2.RootDeclaresBackups {
		t.Fatalf("expected RootDeclaresBackups=true")
	}
	vs, err = cs2.Validate([]byte(`{"backups": [1, 2]}`))
	if err != nil || len(vs) == 0 {
		t.Fatalf("expected declared backups property to be validated")
	}
}

func TestNullEmptyAndNonObjectMetaNormalization(t *testing.T) {
	optSchema := `{
		"type": "object",
		"properties": {
			"code": {"type": "string", "x-concrete": true}
		}
	}`
	cs := mustCompile(t, optSchema)
	for _, raw := range [][]byte{nil, []byte(""), []byte("  "), []byte("null")} {
		vs, err := cs.Validate(raw)
		if err != nil || len(vs) != 0 {
			t.Fatalf("expected %q to normalize to {} and pass, got vs=%+v err=%v", string(raw), vs, err)
		}
	}

	// Legacy non-object meta must not panic on !RootDeclaresBackups check.
	rootConcrete := `{"type": "object", "x-concrete": true}`
	csRoot := mustCompile(t, rootConcrete)
	vs, err := csRoot.Validate([]byte(`[1, 2, 3]`))
	if err != nil || len(vs) == 0 {
		t.Fatalf("expected array meta to fail concrete root type:object, got vs=%+v err=%v", vs, err)
	}
}

func TestDualContextDefsAndRecursiveCycles(t *testing.T) {
	schema := `{
		"$schema": "https://json-schema.org/draft/2020-12/schema",
		"type": "object",
		"$defs": {
			"Address": {
				"type": "object",
				"required": ["zip", "street"],
				"properties": {
					"zip": {"type": "string", "pattern": "^[0-9]{5}$", "x-concrete": true},
					"street": {"type": "string", "minLength": 3}
				}
			},
			"Node": {
				"type": "object",
				"properties": {
					"id": {"type": "integer", "x-concrete": true},
					"next": {"$ref": "#/$defs/Node"}
				}
			}
		},
		"properties": {
			"billing": {"$ref": "#/$defs/Address", "x-concrete": true},
			"shipping": {"$ref": "#/$defs/Address"},
			"chain": {"$ref": "#/$defs/Node"}
		}
	}`
	cs := mustCompile(t, schema)

	// billing is concrete (both zip AND street required), shipping is advisory (only zip enforced & required!).
	vs, err := cs.Validate([]byte(`{
		"billing": {"zip": "10001", "street": "Main St"},
		"shipping": {"zip": "90210", "street": 123},
		"chain": {"id": 1, "next": {"id": 2}}
	}`))
	if err != nil || len(vs) != 0 {
		t.Fatalf("expected dual-context $defs + cycle to pass, got vs=%+v err=%v", vs, err)
	}

	// billing missing street fails; shipping bad zip fails; nested chain non-int id fails.
	vs, err = cs.Validate([]byte(`{
		"billing": {"zip": "10001"},
		"shipping": {"zip": "bad"},
		"chain": {"id": 1, "next": {"id": "not-int"}}
	}`))
	if err != nil || len(vs) < 3 {
		t.Fatalf("expected 3 violations, got vs=%+v err=%v", vs, err)
	}
}

func TestTransitiveRefRequiredUnderAdvisoryParent(t *testing.T) {
	schema := `{
		"type": "object",
		"required": ["strictAlias", "softAlias"],
		"$defs": {
			"Strict": {"type": "string", "minLength": 2, "x-concrete": true},
			"StrictWrap": {"$ref": "#/$defs/Strict"},
			"SoftWithConcreteChild": {
				"type": "object",
				"properties": {"inner": {"type": "integer", "x-concrete": true}}
			}
		},
		"properties": {
			"strictAlias": {"$ref": "#/$defs/StrictWrap"},
			"softAlias": {"$ref": "#/$defs/SoftWithConcreteChild"}
		}
	}`
	cs := mustCompile(t, schema)

	// strictAlias is transitively concrete -> required; softAlias is advisory with concrete child -> NOT required.
	vs, err := cs.Validate([]byte(`{}`))
	if err != nil || len(vs) != 1 || vs[0].Path != "strictAlias" {
		t.Fatalf("expected only strictAlias required, got vs=%+v err=%v", vs, err)
	}
	vs, err = cs.Validate([]byte(`{"strictAlias": "ok"}`))
	if err != nil || len(vs) != 0 {
		t.Fatalf("expected valid without softAlias, got vs=%+v err=%v", vs, err)
	}
	vs, err = cs.Validate([]byte(`{"strictAlias": "ok", "softAlias": {"inner": "bad"}}`))
	if err != nil || len(vs) != 1 || vs[0].Path != "softAlias.inner" {
		t.Fatalf("expected softAlias.inner violation, got vs=%+v err=%v", vs, err)
	}
}

func TestDraft07SchemaPreservationAndRefStripping(t *testing.T) {
	schema := `{
		"$schema": "http://json-schema.org/draft-07/schema#",
		"type": "object",
		"definitions": {
			"Code": {"type": "string", "pattern": "^[A-Z]{3}$"}
		},
		"properties": {
			"code": {"$ref": "#/definitions/Code", "x-concrete": true},
			"tuple": {
				"type": "array",
				"x-concrete": true,
				"items": [
					{"type": "string"},
					{"type": "integer", "x-concrete": false}
				],
				"additionalItems": false
			}
		}
	}`
	proj, err := ExtractConcreteSchema(schema)
	if err != nil {
		t.Fatalf("ExtractConcreteSchema failed: %v", err)
	}
	if !strings.Contains(string(proj.ProjectedJSON), "draft-07") {
		t.Fatalf("expected $schema draft-07 preserved in %s", string(proj.ProjectedJSON))
	}
	cs := mustCompile(t, schema)
	vs, err := cs.Validate([]byte(`{"code": "ABC", "tuple": ["hi", "opted-out-any"]}`))
	if err != nil || len(vs) != 0 {
		t.Fatalf("expected draft-07 tuple opt-out to pass, got vs=%+v err=%v", vs, err)
	}
	vs, err = cs.Validate([]byte(`{"code": "abc", "tuple": ["hi", 1, "extra"]}`))
	if err != nil || len(vs) < 2 {
		t.Fatalf("expected code + additionalItems violations, got vs=%+v err=%v", vs, err)
	}
}

func TestConditionalIfRefRewriteAndBranchProjection(t *testing.T) {
	schema := `{
		"type": "object",
		"$defs": {
			"PaidCheck": {
				"properties": {"kind": {"const": "paid"}},
				"required": ["kind"]
			}
		},
		"if": {"$ref": "#/$defs/PaidCheck"},
		"then": {
			"required": ["amount"],
			"properties": {
				"amount": {"type": "number", "minimum": 1, "x-concrete": true},
				"memo": {"type": "string"}
			}
		}
	}`
	cs := mustCompile(t, schema)

	// When kind == "paid", concrete amount is required and >= 1.
	vs, err := cs.Validate([]byte(`{"kind": "paid"}`))
	if err != nil || len(vs) != 1 || vs[0].Path != "amount" {
		t.Fatalf("expected amount required when paid, got vs=%+v err=%v", vs, err)
	}
	// When kind == "free", then branch does not apply.
	vs, err = cs.Validate([]byte(`{"kind": "free"}`))
	if err != nil || len(vs) != 0 {
		t.Fatalf("expected free to pass, got vs=%+v err=%v", vs, err)
	}
}

func TestCustomFormatsURLAndDateTime(t *testing.T) {
	schema := `{
		"type": "object",
		"x-concrete": true,
		"properties": {
			"website": {"type": "string", "format": "url"},
			"eventAt": {"type": "string", "format": "date-time"},
			"email": {"type": "string", "format": "email"}
		}
	}`
	cs := mustCompile(t, schema)

	// RFC 3339 AND HTML datetime-local must both pass!
	for _, dt := range []string{
		"2026-12-27T12:34:56Z",
		"2026-12-27T12:34:56+02:00",
		"2026-12-27T12:34",
		"2026-12-27T12:34:56",
	} {
		vs, err := cs.Validate([]byte(`{"website":"https://example.com/a","eventAt":"` + dt + `","email":"a@b.com"}`))
		if err != nil || len(vs) != 0 {
			t.Fatalf("expected date-time %q to pass, got vs=%+v err=%v", dt, vs, err)
		}
	}

	// Bad URL, bad date-time, bad email must fail!
	vs, err := cs.Validate([]byte(`{"website":"not a url","eventAt":"2026-13-99T25:99","email":"nope"}`))
	if err != nil || len(vs) != 3 {
		t.Fatalf("expected 3 format violations, got vs=%+v err=%v", vs, err)
	}
}

func TestUseNumberPrecisionAndDataLiteralIsolation(t *testing.T) {
	// Large 64-bit integer that float64 would round, plus data literal containing "x-concrete": "not-a-bool".
	schema := `{
		"type": "object",
		"x-concrete": true,
		"properties": {
			"big": {"const": 9007199254740993},
			"literal": {"const": {"x-concrete": "not-a-bool", "$ref": "ignored"}}
		}
	}`
	cs := mustCompile(t, schema)
	vs, err := cs.Validate([]byte(`{"big": 9007199254740993}`))
	if err != nil || len(vs) != 0 {
		t.Fatalf("expected exact big integer to pass, got vs=%+v err=%v", vs, err)
	}
	vs, err = cs.Validate([]byte(`{"big": 9007199254740992}`))
	if err != nil || len(vs) == 0 {
		t.Fatalf("expected off-by-1 big integer to fail exact const check")
	}
}

func TestInvalidAnnotationsRejected(t *testing.T) {
	cases := []struct {
		name   string
		schema string
		want   error
	}{
		{
			name:   "non-boolean x-concrete",
			schema: `{"type":"object","properties":{"a":{"type":"string","x-concrete":"yes"}}}`,
			want:   ErrInvalidAnnotation,
		},
		{
			name:   "concrete inside advisory oneOf",
			schema: `{"type":"object","oneOf":[{"properties":{"a":{"type":"string","x-concrete":true}}},{"properties":{"b":{"type":"number"}}}]}`,
			want:   ErrInvalidAnnotation,
		},
		{
			name:   "concrete inside advisory not",
			schema: `{"type":"object","not":{"properties":{"a":{"type":"string","x-concrete":true}}}}`,
			want:   ErrInvalidAnnotation,
		},
		{
			name:   "opt-out inside concrete not",
			schema: `{"type":"object","x-concrete":true,"not":{"properties":{"a":{"type":"string","x-concrete":false}}}}`,
			want:   ErrInvalidAnnotation,
		},
		{
			name:   "opt-out inside concrete oneOf",
			schema: `{"type":"object","x-concrete":true,"oneOf":[{"properties":{"a":{"type":"string","x-concrete":false}}},{"properties":{"b":{"type":"number"}}}]}`,
			want:   ErrInvalidAnnotation,
		},
		{
			name:   "concrete inside if without concrete then/else",
			schema: `{"type":"object","if":{"properties":{"a":{"const":"x","x-concrete":true}}},"then":{"properties":{"b":{"type":"string"}}}}`,
			want:   ErrInvalidAnnotation,
		},
		{
			name:   "dynamicRef inside concrete schema",
			schema: `{"type":"object","x-concrete":true,"$dynamicRef":"#meta"}`,
			want:   ErrUnsupportedConcreteConstruct,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ExtractConcreteSchema(tc.schema)
			if !errors.Is(err, tc.want) {
				t.Fatalf("expected %v, got %v", tc.want, err)
			}
		})
	}
}

func TestHashUnchangedOnAdvisoryOrWhitespaceEdits(t *testing.T) {
	s1 := `{"type":"object","properties":{"a":{"type":"string","x-concrete":true},"b":{"type":"number"}}}`
	s2 := `{
		"type": "object",
		"properties": {
			"a": { "type": "string", "x-concrete": true },
			"b": { "type": "string", "minLength": 99 }
		}
	}`
	p1, err := ExtractConcreteSchema(s1)
	if err != nil {
		t.Fatal(err)
	}
	p2, err := ExtractConcreteSchema(s2)
	if err != nil {
		t.Fatal(err)
	}
	if p1.Hash == "" || p1.Hash != p2.Hash {
		t.Fatalf("expected identical concrete hash for advisory-only change: %q vs %q", p1.Hash, p2.Hash)
	}
}

func TestViolationErrorCappingAndJSON(t *testing.T) {
	var vs []Violation
	for i := 0; i < 12; i++ {
		vs = append(vs, Violation{Path: "f", Keyword: "type", Message: "wrong"})
	}
	ve := &ViolationError{
		CarrierType: "category",
		CarrierID:   7,
		CarrierName: "Projects",
		Violations:  vs,
	}
	msg := ve.Error()
	if !strings.Contains(msg, "(+7 more)") {
		t.Fatalf("expected capped error summary, got %q", msg)
	}
	raw, err := json.Marshal(ve)
	if err != nil || !strings.Contains(string(raw), `"violations"`) {
		t.Fatalf("expected structured JSON, got %s err=%v", string(raw), err)
	}
}

func TestCompileCacheReusesCompiledSchema(t *testing.T) {
	cache := NewCompileCache(8)
	schema := `{"type":"object","properties":{"status":{"type":"string","x-concrete":true}}}`
	cs1, err := cache.GetOrCompile(context.Background(), schema, CompileOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cs2, err := cache.GetOrCompile(context.Background(), schema, CompileOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if cs1 != cs2 {
		t.Fatalf("expected cache hit to return same compiled pointer")
	}
}

func TestAnyOfConcreteBranchOptOutRejected(t *testing.T) {
	schema := `{
		"type": "object",
		"x-concrete": true,
		"anyOf": [
			{"properties": {"a": {"type": "string"}}, "required": ["a"]},
			{"properties": {"b": {"type": "number"}}, "required": ["b"], "x-concrete": false}
		]
	}`
	if _, err := ExtractConcreteSchema(schema); err == nil {
		t.Fatalf("expected x-concrete:false inside concrete anyOf to be rejected")
	}
}

func TestAdvisoryRecursiveRefDoesNotTriggerConcrete(t *testing.T) {
	advisoryRecursive := `{
		"type": "object",
		"$defs": {
			"Node": {
				"type": "object",
				"properties": {
					"label": {"type": "string"},
					"child": {"$ref": "#/$defs/Node"}
				}
			}
		},
		"properties": {
			"root": {"$ref": "#/$defs/Node"}
		}
	}`
	proj, err := ExtractConcreteSchema(advisoryRecursive)
	if err != nil {
		t.Fatalf("ExtractConcreteSchema failed: %v", err)
	}
	if proj.HasConcrete {
		t.Fatalf("expected purely advisory recursive $ref schema to have HasConcrete=false, got projected: %s", string(proj.ProjectedJSON))
	}

	// Recursive $ref with a concrete leaf MUST still be concrete and enforce nested leaves.
	concreteRecursive := `{
		"type": "object",
		"$defs": {
			"Node": {
				"type": "object",
				"properties": {
					"id": {"type": "integer", "minimum": 1, "x-concrete": true},
					"child": {"$ref": "#/$defs/Node"}
				}
			}
		},
		"properties": {
			"root": {"$ref": "#/$defs/Node"}
		}
	}`
	cs := mustCompile(t, concreteRecursive)
	if !cs.HasConcrete {
		t.Fatalf("expected recursive schema with concrete leaf to have HasConcrete=true")
	}
	vs, err := cs.Validate([]byte(`{"root":{"id":1,"child":{"id":0}}}`))
	if err != nil || len(vs) != 1 {
		t.Fatalf("expected nested concrete leaf violation, got vs=%+v err=%v", vs, err)
	}
}

func TestAdvisoryAdditionalPropertiesAndDraft2020PrefixItems(t *testing.T) {
	// 1. Advisory object with advisory properties + patternProperties + concrete additionalProperties.
	addPropsSchema := `{
		"type": "object",
		"properties": {
			"title": {"type": "string"}
		},
		"patternProperties": {
			"^note_": {"type": "string"}
		},
		"additionalProperties": {"type": "number", "x-concrete": true}
	}`
	cs := mustCompile(t, addPropsSchema)
	vs, err := cs.Validate([]byte(`{"title":"Hello","note_a":"free text","extra":42}`))
	if err != nil || len(vs) != 0 {
		t.Fatalf("expected advisory title and patternProperty to pass alongside concrete additionalProperties, got vs=%+v err=%v", vs, err)
	}
	vs, err = cs.Validate([]byte(`{"title":"Hello","extra":"not-a-number"}`))
	if err != nil || len(vs) != 1 || vs[0].Path != "extra" {
		t.Fatalf("expected extra to fail concrete additionalProperties, got vs=%+v err=%v", vs, err)
	}

	// 2. Draft 2020-12 advisory array with advisory prefixItems + concrete items.
	tupleSchema := `{
		"$schema": "https://json-schema.org/draft/2020-12/schema",
		"type": "object",
		"properties": {
			"row": {
				"type": "array",
				"prefixItems": [{"type": "string"}],
				"items": {"type": "integer", "x-concrete": true}
			}
		}
	}`
	cs2 := mustCompile(t, tupleSchema)
	vs, err = cs2.Validate([]byte(`{"row":["label", 1, 2]}`))
	if err != nil || len(vs) != 0 {
		t.Fatalf("expected advisory prefixItem[0] string + concrete trailing ints to pass, got vs=%+v err=%v", vs, err)
	}
	vs, err = cs2.Validate([]byte(`{"row":["label", "bad-int"]}`))
	if err != nil || len(vs) != 1 {
		t.Fatalf("expected trailing non-int to fail concrete items, got vs=%+v err=%v", vs, err)
	}

	// 3. Concrete array with unevaluatedItems:false and opted-out single items.
	unevalSchema := `{
		"$schema": "https://json-schema.org/draft/2020-12/schema",
		"type": "object",
		"x-concrete": true,
		"properties": {
			"tags": {
				"type": "array",
				"items": {"type": "string", "x-concrete": false},
				"unevaluatedItems": false
			}
		}
	}`
	cs3 := mustCompile(t, unevalSchema)
	vs, err = cs3.Validate([]byte(`{"tags":[1, "a", true]}`))
	if err != nil || len(vs) != 0 {
		t.Fatalf("expected opted-out items with unevaluatedItems:false to allow arbitrary elements, got vs=%+v err=%v", vs, err)
	}
}

func TestConditionalIfRefToConcreteThenValidated(t *testing.T) {
	schema := `{
		"type": "object",
		"$defs": {
			"ConcreteThen": {
				"properties": {"amount": {"type": "number", "x-concrete": true}}
			}
		},
		"if": {"properties": {"kind": {"const": "paid", "x-concrete": false}}},
		"then": {"$ref": "#/$defs/ConcreteThen"}
	}`
	if _, err := ExtractConcreteSchema(schema); err == nil {
		t.Fatalf("expected x-concrete:false inside if when then $ref points to concrete def to be rejected")
	}
}

func TestConcreteParentRefToOptedOutDefDoesNotEmitEmptyRef(t *testing.T) {
	// 1. Draft 2020-12: concrete parent with additionalProperties:false + required $ref to x-concrete:false def.
	schema2020 := `{
		"$schema": "https://json-schema.org/draft/2020-12/schema",
		"type": "object",
		"x-concrete": true,
		"$defs": {
			"AdvisoryNote": {"type": "string", "x-concrete": false}
		},
		"properties": {
			"title": {"type": "string"},
			"memo": {"$ref": "#/$defs/AdvisoryNote"}
		},
		"required": ["title", "memo"],
		"additionalProperties": false
	}`
	proj, err := ExtractConcreteSchema(schema2020)
	if err != nil {
		t.Fatalf("ExtractConcreteSchema(2020-12) failed: %v", err)
	}
	if strings.Contains(string(proj.ProjectedJSON), `"$ref":""`) {
		t.Fatalf("projected schema must never emit empty $ref self-reference: %s", string(proj.ProjectedJSON))
	}
	cs := mustCompile(t, schema2020)
	// Valid title + arbitrary memo (or missing memo because opted out) must PASS.
	for _, payload := range []string{`{"title":"ok","memo":"free text"}`, `{"title":"ok","memo":12345}`, `{"title":"ok"}`} {
		vs, err := cs.Validate([]byte(payload))
		if err != nil || len(vs) != 0 {
			t.Fatalf("expected %s to pass, got vs=%+v err=%v", payload, vs, err)
		}
	}
	// Missing required concrete title or unknown extra key must still FAIL.
	vs, err := cs.Validate([]byte(`{"memo":"only"}`))
	if err != nil || len(vs) == 0 {
		t.Fatalf("expected missing concrete title to fail")
	}
	vs, err = cs.Validate([]byte(`{"title":"ok","unknown":1}`))
	if err != nil || len(vs) == 0 {
		t.Fatalf("expected unknown additional property to fail")
	}

	// 2. Draft-07: concrete parent referencing opted-out definition.
	schema07 := `{
		"$schema": "http://json-schema.org/draft-07/schema#",
		"type": "object",
		"x-concrete": true,
		"definitions": {
			"AdvisoryNote": {"type": "string", "x-concrete": false}
		},
		"properties": {
			"title": {"type": "string"},
			"memo": {"$ref": "#/definitions/AdvisoryNote"}
		},
		"required": ["title", "memo"],
		"additionalProperties": false
	}`
	proj07, err := ExtractConcreteSchema(schema07)
	if err != nil {
		t.Fatalf("ExtractConcreteSchema(draft-07) failed: %v", err)
	}
	if strings.Contains(string(proj07.ProjectedJSON), `"$ref":""`) {
		t.Fatalf("projected draft-07 schema must never emit empty $ref: %s", string(proj07.ProjectedJSON))
	}
	cs07 := mustCompile(t, schema07)
	vs, err = cs07.Validate([]byte(`{"title":"ok","memo":999}`))
	if err != nil || len(vs) != 0 {
		t.Fatalf("expected draft-07 opted-out $ref property to allow arbitrary value, got vs=%+v err=%v", vs, err)
	}
}

func TestAdvisoryUnevaluatedPropertiesAndItems(t *testing.T) {
	schema := `{
		"$schema": "https://json-schema.org/draft/2020-12/schema",
		"type": "object",
		"properties": {
			"title": {"type": "string"}
		},
		"unevaluatedProperties": {"type": "integer", "x-concrete": true}
	}`
	cs := mustCompile(t, schema)
	vs, err := cs.Validate([]byte(`{"title":"hello","extra":7}`))
	if err != nil || len(vs) != 0 {
		t.Fatalf("expected advisory title + concrete integer extra to pass, got vs=%+v err=%v", vs, err)
	}
	vs, err = cs.Validate([]byte(`{"title":"hello","extra":"bad"}`))
	if err != nil || len(vs) != 1 {
		t.Fatalf("expected bad extra under concrete unevaluatedProperties to fail, got vs=%+v err=%v", vs, err)
	}
}

func TestExplicitOptOutOnRefWrapperOverridesConcreteDef(t *testing.T) {
	// 1. Advisory root: shipping explicitly opts out of concrete $defs/Address.
	advisoryRoot := `{
		"$schema": "https://json-schema.org/draft/2020-12/schema",
		"type": "object",
		"$defs": {
			"Address": {
				"type": "object",
				"x-concrete": true,
				"properties": {"city": {"type": "string"}},
				"required": ["city"]
			}
		},
		"properties": {
			"billing": {"$ref": "#/$defs/Address"},
			"shipping": {"$ref": "#/$defs/Address", "x-concrete": false}
		}
	}`
	cs := mustCompile(t, advisoryRoot)
	vs, err := cs.Validate([]byte(`{"billing":{"city":"Berlin"},"shipping":"arbitrary-legacy-string"}`))
	if err != nil || len(vs) != 0 {
		t.Fatalf("expected opted-out shipping $ref to allow arbitrary value, got vs=%+v err=%v", vs, err)
	}
	vs, err = cs.Validate([]byte(`{"billing":{},"shipping":"ok"}`))
	if err != nil || len(vs) != 1 {
		t.Fatalf("expected non-opted-out billing $ref to still enforce city, got vs=%+v err=%v", vs, err)
	}

	// 2. Advisory root where ONLY an opted-out $ref points to concrete $def -> HasConcrete=false!
	onlyOptedOut := `{
		"$schema": "https://json-schema.org/draft/2020-12/schema",
		"type": "object",
		"$defs": {
			"Address": {"type": "object", "x-concrete": true, "required": ["city"]}
		},
		"properties": {
			"shipping": {"$ref": "#/$defs/Address", "x-concrete": false}
		}
	}`
	proj, err := ExtractConcreteSchema(onlyOptedOut)
	if err != nil {
		t.Fatalf("ExtractConcreteSchema failed: %v", err)
	}
	if proj.HasConcrete {
		t.Fatalf("expected HasConcrete=false when only reference to concrete $def is opted out, got %s", string(proj.ProjectedJSON))
	}

	// 3. Concrete root with additionalProperties:false + opted-out $ref wrapper -> allows arbitrary shipping value.
	concreteRoot := `{
		"$schema": "https://json-schema.org/draft/2020-12/schema",
		"type": "object",
		"x-concrete": true,
		"$defs": {
			"Address": {
				"type": "object",
				"x-concrete": true,
				"properties": {"city": {"type": "string"}},
				"required": ["city"]
			}
		},
		"properties": {
			"billing": {"$ref": "#/$defs/Address"},
			"shipping": {"$ref": "#/$defs/Address", "x-concrete": false}
		},
		"required": ["billing", "shipping"],
		"additionalProperties": false
	}`
	cs3 := mustCompile(t, concreteRoot)
	vs, err = cs3.Validate([]byte(`{"billing":{"city":"Berlin"},"shipping":123}`))
	if err != nil || len(vs) != 0 {
		t.Fatalf("expected concrete root + additionalProperties:false to accept opted-out shipping $ref, got vs=%+v err=%v", vs, err)
	}
}
