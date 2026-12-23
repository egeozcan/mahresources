//go:build postgres

package api_tests

import "testing"

func TestMRQLTotalShortcodePostgres(t *testing.T) { runMRQLTotalShortcode(t, SetupPostgresTestEnv(t)) }
