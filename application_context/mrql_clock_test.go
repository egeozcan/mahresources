package application_context

import (
	"testing"
	"time"
)

// A query without a type is translated once per entity type, and a bucketed
// one once per bucket, from one set of options: they carry the clock.
func TestMRQLTranslateOptionsCarryTheClock(t *testing.T) {
	ctx := setupTestContext(t)
	before := time.Now()
	now := ctx.mrqlTranslateOptions().Now
	if now.Before(before) || now.After(time.Now()) {
		t.Errorf("Now is %v, want the time of the call", now)
	}
}
