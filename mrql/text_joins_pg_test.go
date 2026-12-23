//go:build postgres

package mrql

import "testing"

func TestTextInCountIfPostgres(t *testing.T) { runTextInCountIfCases(t, setupTextSearchPG(t)) }
