package application_context

import (
	"strings"
	"testing"
	"time"
)

func TestEnvelopeRoundTrip(t *testing.T) {
	tests := []struct {
		name string
		in   any
		typ  string
	}{
		{"int64", int64(1 << 31), "int64"},
		{"int", int(500), "int"},
		{"uint64", uint64(42), "uint64"},
		{"duration", 2 * time.Hour, "duration"},
		{"string_empty", "", "string"},
		{"string_url", "https://example.com", "string"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			enc, err := encodeSettingValue(tc.typ, tc.in)
			if err != nil {
				t.Fatalf("encode: %v", err)
			}
			got, err := decodeSettingValue(tc.typ, enc)
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			if got != tc.in {
				t.Fatalf("round-trip: got %v want %v", got, tc.in)
			}
		})
	}
}

func TestEnvelopeTypeMismatch(t *testing.T) {
	enc, _ := encodeSettingValue("int64", int64(1))
	if _, err := decodeSettingValue("string", enc); err == nil {
		t.Fatal("expected mismatch error, got nil")
	}
}

func TestEnvelopeDurationEncodedAsNanos(t *testing.T) {
	enc, err := encodeSettingValue("duration", 500*time.Millisecond)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	// Envelope payload should be the nanosecond count, i.e. 500_000_000.
	wantSubstr := `"value":500000000`
	if !strings.Contains(string(enc), wantSubstr) {
		t.Fatalf("duration envelope %q should contain %q", string(enc), wantSubstr)
	}
}

func TestBuildSpecs_AllKeys(t *testing.T) {
	specs := buildSpecs()
	expected := []string{
		KeyMaxUploadSize, KeyMaxImportSize, KeyMRQLDefaultLimit, KeyMRQLPageQueryBudget, KeyMRQLQueryTimeout,
		KeyExportRetention, KeyRemoteConnectTimeout, KeyRemoteIdleTimeout, KeyRemoteOverallTimeout, KeyRemoteUserAgent, KeySharePublicURL,
		KeyDocsSiteBaseURL, KeyDocsLinksDisabled, KeyNoteAppsBrowserApproval, KeyHashSimilarityThreshold, KeyHashAHashThreshold, KeyHashBackfillPaused,
		KeyDownloadFailedRetention, KeyDownloadHistoryRetention, KeyDownloadCockpitLimit,
		KeyUploadConcurrency, KeyUploadWidgetFileCount, KeyUploadWidgetSizeBytes,
		KeyJobReplayRetention, KeyJobHistoryRetention, KeyJobAttentionRetention, KeyJobPinLimit,
	}
	// Counted from the list rather than written as a literal: the claim is that
	// the registry holds exactly these keys, and a separate number only ever
	// fails later for the uninteresting reason that a setting was added.
	for key, spec := range specs {
		if spec.Group == GroupAI {
			expected = append(expected, key)
		}
	}
	if len(specs) != len(expected) {
		t.Fatalf("want %d specs, got %d", len(expected), len(specs))
	}
	for _, k := range expected {
		if _, ok := specs[k]; !ok {
			t.Errorf("missing spec for key %q", k)
		}
	}
	// Every registered spec must also have a default, or the setting reads as
	// its type's zero value until an operator sets it.
	defaults := BuildDefaultsFromConfig(&MahresourcesConfig{})
	for k := range specs {
		if _, ok := defaults[k]; !ok {
			t.Errorf("spec %q has no entry in BuildDefaultsFromConfig", k)
		}
	}
}

func TestValidateDocsSiteBaseURL(t *testing.T) {
	ok := []string{"https://example.com", "http://example.com:8080/base", "https://example.com/docs/"}
	bad := []string{"", "/relative", "no-scheme.example.com", "ftp://example.com", "http://", "https:///nohost"}
	for _, s := range ok {
		if err := validateDocsSiteBaseURL(s); err != nil {
			t.Errorf("want accept %q, got %v", s, err)
		}
	}
	for _, s := range bad {
		if err := validateDocsSiteBaseURL(s); err == nil {
			t.Errorf("want reject %q, got nil error", s)
		}
	}
}

func TestValidateSharePublicURL(t *testing.T) {
	ok := []string{"", "https://example.com", "http://example.com:8080/base"}
	bad := []string{"/relative", "no-scheme.example.com", "ftp://example.com", "http://", "https:///nohost"}
	for _, s := range ok {
		if err := validateSharePublicURL(s); err != nil {
			t.Errorf("want accept %q, got %v", s, err)
		}
	}
	for _, s := range bad {
		if err := validateSharePublicURL(s); err == nil {
			t.Errorf("want reject %q, got nil error", s)
		}
	}
}
