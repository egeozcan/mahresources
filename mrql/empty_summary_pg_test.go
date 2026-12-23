//go:build postgres

package mrql

import "testing"

func TestEmptySummaryRowPG(t *testing.T) { runEmptySummaryRow(t, setupPostgresTestDB(t)) }
