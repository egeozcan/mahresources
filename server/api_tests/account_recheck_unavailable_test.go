package api_tests

import (
	"errors"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"mahresources/models"
)

// failReadsOf makes every read of table fail as a database outage would, until
// the returned func is called (or the test ends).
func failReadsOf(t *testing.T, db *gorm.DB, table string) (failures *atomic.Int64, stop func()) {
	t.Helper()
	failures = &atomic.Int64{}
	name := "test:fail_reads_of_" + table
	require.NoError(t, db.Callback().Query().After("gorm:query").Register(name, func(tx *gorm.DB) {
		if tx.Statement.Table == table {
			failures.Add(1)
			_ = tx.AddError(errors.New("database is locked"))
		}
	}))
	stopped := false
	stop = func() {
		if !stopped {
			stopped = true
			_ = db.Callback().Query().Remove(name)
		}
	}
	t.Cleanup(stop)
	return failures, stop
}

// A recheck that cannot read the account is not an authentication failure: it
// answers 503, so a client retries instead of being sent to sign in, and the
// write does not run (#162 review).
func TestRecheckThatCannotReadTheAccountAnswers503(t *testing.T) {
	tc := setupAuthEnv(t)
	unpinConnections(t, tc)
	_, bearer := adminBearerWithID(t, tc, "recheck-db-admin")

	send := parkRequestAs(t, tc, http.MethodPost, bearer, "/v1/tag", "application/json", `{"Name":`)
	failures, _ := failReadsOf(t, tc.DB, "api_tokens")
	rec := send(`"recheck-outage-tag"}`)

	require.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
	require.NotEmpty(t, rec.Header().Get("Retry-After"))
	require.GreaterOrEqual(t, failures.Load(), int64(2), "the recheck is retried once before giving up")
	var n int64
	require.NoError(t, tc.DB.Model(&models.Tag{}).Where("name = ?", "recheck-outage-tag").Count(&n).Error)
	require.Zero(t, n, "the write ran although its account could not be re-checked")
}

// A single failed read is retried, and the request goes through.
func TestRecheckRetriesOneFailedRead(t *testing.T) {
	tc := setupAuthEnv(t)
	unpinConnections(t, tc)
	_, bearer := adminBearerWithID(t, tc, "recheck-retry-admin")

	send := parkRequestAs(t, tc, http.MethodPost, bearer, "/v1/tag", "application/json", `{"Name":`)
	var once atomic.Bool
	name := "test:fail_one_token_read"
	require.NoError(t, tc.DB.Callback().Query().After("gorm:query").Register(name, func(tx *gorm.DB) {
		if tx.Statement.Table == "api_tokens" && once.CompareAndSwap(false, true) {
			_ = tx.AddError(errors.New("database is locked"))
		}
	}))
	t.Cleanup(func() { _ = tc.DB.Callback().Query().Remove(name) })
	rec := send(`"recheck-retried-tag"}`)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.True(t, once.Load(), "the injected failure never fired")
}
