//go:build postgres

package api_tests

import "testing"

func TestEmbeddedCardsLoadTheirRelationsPostgres(t *testing.T) {
	runEmbeddedCardsLoadTheirRelations(t, setupPostgresAuthEnv(t))
}
