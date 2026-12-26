//go:build postgres

package mrql

import "testing"

func TestDateLikeTextPostgres(t *testing.T) { runDateLikeTextCases(t, setupPostgresTestDB(t)) }
