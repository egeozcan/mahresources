//go:build postgres

package api_tests

import (
	"testing"
	"time"

	"mahresources/application_context"
	"mahresources/models"
)

func TestAssistantTellsOnlyWhatWasAdded_Postgres(t *testing.T) {
	tc := setupPostgresTestEnvWith(t, func(c *application_context.MahresourcesConfig) {
		c.AuthEnabled, c.SessionTTL = true, time.Hour
	}, nil)
	if err := tc.DB.AutoMigrate(&models.RuntimeSetting{}); err != nil {
		t.Fatal(err)
	}
	testAssistantTellsOnlyWhatWasAdded(t, tc)
}
