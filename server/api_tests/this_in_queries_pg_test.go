//go:build postgres

package api_tests

import "testing"

func TestThisInQueriesPostgres(t *testing.T) { runThisInQueries(t, SetupPostgresTestEnv(t)) }
