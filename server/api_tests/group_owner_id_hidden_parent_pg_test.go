//go:build postgres

package api_tests

import (
	"testing"
	"time"

	"mahresources/application_context"
)

func setupHiddenParentPostgres(t *testing.T) *TestContext {
	t.Helper()
	tc := setupPostgresTestEnvWith(t, func(c *application_context.MahresourcesConfig) {
		c.AuthEnabled = true
		c.SessionTTL = time.Hour
	}, nil)
	if _, err := tc.AppCtx.EnsureAdminUser("admin", "adminpw1"); err != nil {
		t.Fatalf("bootstrap admin: %v", err)
	}
	return tc
}

func TestGroupOwnerIdHiddenParentOverHTTPPostgres(t *testing.T) {
	runGroupOwnerIdHiddenParent(t, setupHiddenParentPostgres(t))
}

func TestGroupOwnerIdHiddenParentNestedOverHTTPPostgres(t *testing.T) {
	runGroupOwnerIdHiddenParentNested(t, setupHiddenParentPostgres(t))
}
