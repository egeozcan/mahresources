//go:build postgres

package mrql

import "testing"

// Postgres refuses a LIKE pattern ending in the escape character, so the
// trailing-backslash case matters here most.
func TestPG_LikePatternEscapes(t *testing.T) {
	runLikePatternEscapeCases(t, setupPostgresTestDB(t))
}
