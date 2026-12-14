package mrql

import (
	"strings"
	"testing"
)

func fingerprintQuery(t *testing.T, source string, scope ScopeShape) string {
	t.Helper()
	q, err := Parse(source)
	if err != nil {
		t.Fatalf("parse %q: %v", source, err)
	}
	if err := Validate(q); err != nil {
		t.Fatalf("validate %q: %v", source, err)
	}
	return QueryShapeFingerprint(q, scope)
}

func TestQueryShapeFingerprintRedactsValues(t *testing.T) {
	first := fingerprintQuery(t, `type = "resource" AND name ~ "top-secret-a" AND fileSize > 100 LIMIT 10 OFFSET 20`, ScopeShapeNone)
	second := fingerprintQuery(t, `type = "resource" AND name ~ "top-secret-b" AND fileSize > 900 LIMIT 10 OFFSET 20`, ScopeShapeNone)

	if first != second {
		t.Fatalf("literal values must not change the shape fingerprint:\n%s\n%s", first, second)
	}
	if strings.Contains(first, "top-secret") {
		t.Fatalf("fingerprint leaked a literal: %s", first)
	}
	if !strings.HasPrefix(first, QueryShapeFingerprintVersion+":") {
		t.Fatalf("fingerprint %q lacks version prefix %q", first, QueryShapeFingerprintVersion)
	}
}

func TestQueryShapeFingerprintPreservesEffectiveStructure(t *testing.T) {
	base := fingerprintQuery(t, `type = "resource" AND name ~ "x" LIMIT 10 OFFSET 20`, ScopeShapeNone)
	cases := map[string]string{
		"operator": fingerprintQuery(t, `type = "resource" AND name = "x" LIMIT 10 OFFSET 20`, ScopeShapeNone),
		"entity":   fingerprintQuery(t, `type = "note" AND name ~ "x" LIMIT 10 OFFSET 20`, ScopeShapeNone),
		"limit":    fingerprintQuery(t, `type = "resource" AND name ~ "x" LIMIT 11 OFFSET 20`, ScopeShapeNone),
		"offset":   fingerprintQuery(t, `type = "resource" AND name ~ "x" LIMIT 10 OFFSET 21`, ScopeShapeNone),
		"scope":    fingerprintQuery(t, `type = "resource" AND name ~ "x" LIMIT 10 OFFSET 20`, ScopeShapeForced),
	}
	for name, got := range cases {
		if got == base {
			t.Errorf("%s change did not change fingerprint", name)
		}
	}
}

func TestQueryShapeFingerprintIncludesSQLShapingPolicy(t *testing.T) {
	q, err := Parse(`type = "resource" AND SIMILAR TO resource(1)`)
	if err != nil {
		t.Fatal(err)
	}
	if err := Validate(q); err != nil {
		t.Fatal(err)
	}
	base := QueryShapeFingerprintWithPolicy(q, ScopeShapeNone, QueryShapePolicy{Dialect: "sqlite", SimilarityThreshold: 10, AHashThreshold: 5, FTSAvailable: true})
	cases := []QueryShapePolicy{
		{Dialect: "postgres", SimilarityThreshold: 10, AHashThreshold: 5, FTSAvailable: true},
		{Dialect: "sqlite", SimilarityThreshold: 11, AHashThreshold: 5, FTSAvailable: true},
		{Dialect: "sqlite", SimilarityThreshold: 10, AHashThreshold: 0, FTSAvailable: true},
		{Dialect: "sqlite", SimilarityThreshold: 10, AHashThreshold: 5, FTSAvailable: false},
	}
	for _, policy := range cases {
		if got := QueryShapeFingerprintWithPolicy(q, ScopeShapeNone, policy); got == base {
			t.Errorf("policy %#v did not change fingerprint", policy)
		}
	}
}

func TestQueryShapeFingerprintIgnoresSourceFormattingAndPositions(t *testing.T) {
	first := fingerprintQuery(t, `type="resource" AND name~"one"`, ScopeShapeExplicit)
	second := fingerprintQuery(t, "  type = \"resource\"\nAND name ~ \"two\"  ", ScopeShapeExplicit)
	if first != second {
		t.Fatalf("source formatting/token positions changed fingerprint:\n%s\n%s", first, second)
	}
}

func TestQueryShapeFingerprintRetainsShapeChangingBooleanAndTypeValues(t *testing.T) {
	shared := fingerprintQuery(t, `type = "note" AND shared = true`, ScopeShapeNone)
	notShared := fingerprintQuery(t, `type = "note" AND shared = false`, ScopeShapeNone)
	if shared == notShared {
		t.Fatal("boolean polarity changes generated SQL shape")
	}

	resources := fingerprintQuery(t, `type = "resource"`, ScopeShapeNone)
	notes := fingerprintQuery(t, `type = "note"`, ScopeShapeNone)
	if resources == notes {
		t.Fatal("entity type changes execution shape")
	}
}

// Pins the fingerprint of queries that predate statistics, computed on the
// commit before the statistics grammar landed: the new constructs must add
// digest input only when present.
func TestQueryShapeFingerprintLegacyQueriesUnchanged(t *testing.T) {
	cases := []struct{ query, want string }{
		{`type = "resource" AND name ~ "x" LIMIT 10 OFFSET 20`, "mrql-shape-v1:7b0f8eeeaf19e456239fe15e8a9d6b898e19461aefeda41f7fc6d5c742861b8a"},
		{`type = "resource" GROUP BY contentType COUNT() SUM(fileSize) HAVING COUNT() > 1 ORDER BY count DESC LIMIT 5`, "mrql-shape-v1:8b1f2b5e2ace332fcfa1eaa244f6f0ccd6484e8c31b95f900b41177254a49b2e"},
		{`type = "resource" GROUP BY created.month, tags`, "mrql-shape-v1:98b9ce0867fab449219bef696b86c6b58d570f4ec9bd91ddb2f8a8e5822bb383"},
		{`type = "note" AND tags IS EMPTY OR name ~ "a"`, "mrql-shape-v1:fb1cbe7b8207b689b33c2622c0f3a1342606161705be7acd6589251114bc94ba"},
	}
	for _, tc := range cases {
		if got := fingerprintQuery(t, tc.query, ScopeShapeNone); got != tc.want {
			t.Errorf("%s\n got %s\nwant %s", tc.query, got, tc.want)
		}
	}
}

func TestQueryShapeFingerprintStatisticsConstructs(t *testing.T) {
	fp := func(src string) string { return fingerprintQuery(t, src, ScopeShapeNone) }

	// Structural literals change the shape: p, BIN width and unit, DISTINCT,
	// and the condition's shape.
	differ := [][2]string{
		{`type = resource PERCENTILE(fileSize, 90)`, `type = resource PERCENTILE(fileSize, 95)`},
		{`type = resource GROUP BY BIN(fileSize, 5mb) COUNT()`, `type = resource GROUP BY BIN(fileSize, 10mb) COUNT()`},
		{`type = resource GROUP BY BIN(width, 5) COUNT()`, `type = resource GROUP BY BIN(width, 0.5) COUNT()`},
		{`type = resource GROUP BY BIN(width, 5) COUNT()`, `type = resource GROUP BY width COUNT()`},
		{`type = resource COUNT(meta.x)`, `type = resource COUNT(DISTINCT meta.x)`},
		{`type = resource COUNT_IF(tags IS EMPTY) AS a`, `type = resource COUNT_IF(tags IS NOT EMPTY) AS a`},
		{`type = resource COUNT()`, `type = resource COUNT() AS n`},
		{`type = resource MEDIAN(width)`, `type = resource IQR(width)`},
		{`type = resource COUNT()`, `type = resource COUNT() LIMIT 1`},
		{`type = resource COUNT() LIMIT 1`, `type = resource COUNT() LIMIT 2`},
		{`type = resource COUNT()`, `type = resource COUNT() OFFSET 1`},
		{`type = resource COUNT()`, `type = resource GROUP BY contentType COUNT()`},
		{`type = resource COUNT()`, `type = resource COUNT() HAVING COUNT() > 1`},
	}
	for _, pair := range differ {
		if fp(pair[0]) == fp(pair[1]) {
			t.Errorf("fingerprints must differ:\n  %s\n  %s", pair[0], pair[1])
		}
	}
	// Literal values inside a condition stay redacted, and formatting is
	// ignored.
	same := [][2]string{
		{`type = resource COUNT_IF(meta.rating >= 4) AS a`, `type = resource COUNT_IF(meta.rating >= 5) AS a`},
		{`type = resource COUNT_IF(meta.rating >= $min) AS a`, `type = resource   COUNT_IF( meta.rating >= $other )  AS  a`},
		{`type = resource MEDIAN(width) LIMIT 1`, "type = resource\n MEDIAN( width )\n LIMIT 1"},
		{`type = resource COUNT() AS a`, `type = resource COUNT() AS b`},
	}
	for _, pair := range same {
		if fp(pair[0]) != fp(pair[1]) {
			t.Errorf("fingerprints must match:\n  %s\n  %s", pair[0], pair[1])
		}
	}
}
