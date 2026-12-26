//go:build postgres

package mrql

import "testing"

func TestIntegerColumnsPostgres(t *testing.T) { runIntegerColumnCases(t, setupPostgresTestDB(t)) }

func TestIntegerParentsPostgres(t *testing.T) { runIntegerParentCases(t, setupPostgresTestDB(t)) }

func TestMetaNumberInPostgres(t *testing.T) { runMetaNumberInCases(t, setupPostgresTestDB(t)) }
