package mrql

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"testing"
	"time"

	"gorm.io/gorm"
)

// statRow is one resource of the statistics fixture. The fixture is the only
// data the statistics tests read: it replaces the standard seed, and the Go
// reference computes every expected value from these rows alone.
type statRow struct {
	ID      uint
	CT      string
	Size    int64
	W, H    uint
	Meta    string
	Created time.Time
	Tags    []uint
}

// statFixture builds 36 resources: four content types, file sizes with
// duplicates and a value exactly on a 5 MB boundary, images with a width and a
// height, meta keys of every JSON type (rating, camera and n), creation times
// across 2024 to 2026 in UTC, and zero to three tags each.
func statFixture() []statRow {
	sizes := []int64{100, 2_000_000, 7_340_032, 512_000, 1_024_000, 100, 15_000_000, 5_242_880, 3_000_000, 12_582_912, 2_048_000, 0}
	cameras := []string{`"Canon"`, `"Nikon"`, `"Canon"`, `"Sony"`, ``}
	ns := []string{`7`, `2.5`, `-3`, `"12"`, `"abc"`, `true`, `null`, ``, `"-1.25"`, `4`}
	ratings := []string{`1`, `2`, `3`, `4`, `5`, `"x"`, ``, `4`}
	cts := []string{"image/jpeg", "image/png", "application/pdf", "text/plain"}
	base := time.Date(2024, 11, 15, 12, 0, 0, 0, time.UTC)
	rows := make([]statRow, 0, 36)
	for i := 0; i < 36; i++ {
		r := statRow{ID: uint(100 + i), CT: cts[i%4], Size: sizes[i%len(sizes)], Created: base.AddDate(0, 0, i*17)}
		if i%4 < 2 {
			r.W, r.H = uint(400+100*(i%9)), uint(300+50*(i%7))
		}
		meta := ""
		add := func(key, val string) {
			if val == "" {
				return
			}
			if meta != "" {
				meta += ","
			}
			meta += fmt.Sprintf("%q:%s", key, val)
		}
		add("rating", ratings[i%len(ratings)])
		add("camera", cameras[i%len(cameras)])
		add("n", ns[i%len(ns)])
		r.Meta = "{" + meta + "}"
		for tag := uint(1); tag <= uint(i%4); tag++ {
			r.Tags = append(r.Tags, tag)
		}
		rows = append(rows, r)
	}
	return rows
}

// loadStatFixture replaces the standard seed's resources with the fixture.
func loadStatFixture(t *testing.T, db *gorm.DB, rows []statRow) {
	t.Helper()
	for _, stmt := range []string{`DELETE FROM resource_tags`, `DELETE FROM resources`} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range rows {
		res := testResource{ID: r.ID, Name: fmt.Sprintf("r%d", r.ID), ContentType: r.CT, FileSize: r.Size, Width: r.W, Height: r.H, Meta: r.Meta, CreatedAt: r.Created, UpdatedAt: r.Created}
		if err := db.Create(&res).Error; err != nil {
			t.Fatal(err)
		}
		for _, tag := range r.Tags {
			if err := db.Exec(`INSERT INTO resource_tags (resource_id, tag_id) VALUES (?, ?)`, r.ID, tag).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
}

// metaValue reads a fixture row's meta key under the numeric meta rule: a JSON
// number, or a string of a plain decimal, is a number; anything else is NULL.
func (r statRow) metaNumber(key string) *float64 {
	var m map[string]any
	if err := json.Unmarshal([]byte(r.Meta), &m); err != nil {
		panic(err)
	}
	switch v := m[key].(type) {
	case float64:
		if math.Abs(v) < 1e300 {
			return &v
		}
	case string:
		if plainDecimalRegex.MatchString(v) {
			f, _ := strconv.ParseFloat(v, 64)
			return &f
		}
	}
	return nil
}

func (r statRow) metaRaw(key string) (any, bool) {
	var m map[string]any
	if err := json.Unmarshal([]byte(r.Meta), &m); err != nil {
		panic(err)
	}
	v, ok := m[key]
	return v, ok
}

// ---- the independent reference: sorted-slice percentile and two-pass variance ----

func refPercentile(values []float64, p float64) *float64 {
	if len(values) == 0 {
		return nil
	}
	s := append([]float64(nil), values...)
	sort.Float64s(s)
	rank := float64(len(s)-1) * (p / 100)
	lo, hi := math.Floor(rank), math.Ceil(rank)
	v := s[int(lo)] + (rank-lo)*(s[int(hi)]-s[int(lo)])
	return &v
}

func refVariance(values []float64, sample bool) *float64 {
	n := float64(len(values))
	if n == 0 || (sample && n < 2) {
		return nil
	}
	var mean float64
	for _, v := range values {
		mean += v
	}
	mean /= n
	var ss float64
	for _, v := range values {
		ss += (v - mean) * (v - mean)
	}
	d := n
	if sample {
		d = n - 1
	}
	out := ss / d
	return &out
}

func refStddev(values []float64, sample bool) *float64 {
	v := refVariance(values, sample)
	if v == nil {
		return nil
	}
	out := math.Sqrt(*v)
	return &out
}

func floats[T int64 | uint | float64](rows []statRow, pick func(statRow) (T, bool)) []float64 {
	var out []float64
	for _, r := range rows {
		if v, ok := pick(r); ok {
			out = append(out, float64(v))
		}
	}
	return out
}

func metaFloats(rows []statRow, key string) []float64 {
	var out []float64
	for _, r := range rows {
		if v := r.metaNumber(key); v != nil {
			out = append(out, *v)
		}
	}
	return out
}

func tagCounts(rows []statRow) []float64 {
	out := make([]float64, len(rows))
	for i, r := range rows {
		out[i] = float64(len(r.Tags))
	}
	return out
}

func near(got any, want *float64) error {
	if want == nil {
		if got != nil {
			return fmt.Errorf("got %v, want NULL", got)
		}
		return nil
	}
	if got == nil {
		return fmt.Errorf("got NULL, want %v", *want)
	}
	var g float64
	switch n := got.(type) {
	case int64:
		g = float64(n)
	case int32: // a plain integer key column on PostgreSQL
		g = float64(n)
	case int:
		g = float64(n)
	case float64:
		g = n
	default:
		return fmt.Errorf("got %v (%T), want a number", got, got)
	}
	if diff := math.Abs(g - *want); diff > 1e-9*math.Max(1, math.Abs(*want)) {
		return fmt.Errorf("got %v, want %v", g, *want)
	}
	return nil
}

func ptr(v float64) *float64 { return &v }

// statRun runs an aggregated query through the production translator.
func statRun(t *testing.T, db *gorm.DB, input string) []map[string]any {
	t.Helper()
	q, err := Parse(input)
	if err != nil {
		t.Fatalf("parse %q: %v", input, err)
	}
	q.EntityType = ExtractEntityType(q)
	if err := Validate(q); err != nil {
		t.Fatalf("validate %q: %v", input, err)
	}
	result, err := TranslateGroupBy(q, db, TranslateOptions{})
	if err != nil {
		t.Fatalf("translate %q: %v", input, err)
	}
	derefRows(result.Rows)
	return result.Rows
}

func statOne(t *testing.T, db *gorm.DB, input string) map[string]any {
	t.Helper()
	rows := statRun(t, db, input)
	if len(rows) != 1 {
		t.Fatalf("%s: %d rows, want 1: %v", input, len(rows), rows)
	}
	return rows[0]
}

func expectNear(t *testing.T, row map[string]any, key string, want *float64) {
	t.Helper()
	if err := near(row[key], want); err != nil {
		t.Errorf("%s: %v", key, err)
	}
}
