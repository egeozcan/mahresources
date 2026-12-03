package template_context_providers

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"

	"mahresources/models"
)

// The version panel may offer a version for a comparison of three or more only
// when the multi-slot page would accept it: an image whose number is positive
// and names one version.
func TestImageVersionNumbersOnlyAddressableImages(t *testing.T) {
	got := imageVersionNumbers([]models.ResourceVersion{
		{VersionNumber: 5, ContentType: "image/png"},
		{VersionNumber: 4, ContentType: "image/svg+xml"},
		{VersionNumber: 3, ContentType: "image/png"},
		{VersionNumber: 3, ContentType: "image/jpeg"},
		{VersionNumber: 2, ContentType: "application/pdf"},
		{VersionNumber: 1, ContentType: "image/png"},
		{VersionNumber: 0, ContentType: "image/png"},
	})
	if !slices.Equal(got, []int{5, 1}) {
		t.Errorf("imageVersionNumbers = %v, want [5 1]", got)
	}
}

// Created is shown to the minute, but two versions seconds apart still differ.
func TestCompareMetaRowsComparesExactCreationTimes(t *testing.T) {
	at := func(sec int) time.Time { return time.Date(2026, 12, 3, 12, 30, sec, 0, time.UTC) }
	rows := compareMetaRows([]CompareSlot{{CreatedAt: at(1)}, {CreatedAt: at(59)}, {CreatedAt: at(1)}})
	for _, row := range rows {
		if row.Key == "created" {
			if !row.Differs {
				t.Error("12:30:01 and 12:30:59 must be marked as differing")
			}
			return
		}
	}
	t.Fatal("no created row")
}

// File sizes are shown rounded, but two different byte counts are a difference.
func TestCompareMetaRowsComparesRawSizes(t *testing.T) {
	rows := compareMetaRows([]CompareSlot{{FileSize: 10240}, {FileSize: 10241}, {FileSize: 10240}})
	for _, row := range rows {
		if row.Key != "fileSize" {
			continue
		}
		if row.Cells[0].Value != row.Cells[1].Value {
			t.Fatalf("fixture expected equal rounded labels, got %q and %q", row.Cells[0].Value, row.Cells[1].Value)
		}
		if !row.Differs {
			t.Error("10240 and 10241 bytes must be marked as differing")
		}
		return
	}
	t.Fatal("no fileSize row")
}

// The bulk Compare action decides in the browser whether a selection may hold
// more than two items (isComparableImage in src/components/bulkAction.js), and
// the compare page decides again here. Both read the same cases, so the button
// and the page cannot disagree about what an image is.
func TestContentCategoryForMatchesTheBulkActionCases(t *testing.T) {
	raw, err := os.ReadFile("../../../src/components/comparableImageCases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases [][2]any
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range cases {
		contentType, want := c[0].(string), c[1].(bool)
		if got := contentCategoryFor(contentType) == "image"; got != want {
			t.Errorf("contentCategoryFor(%q) == image is %v, want %v", contentType, got, want)
		}
	}
}
