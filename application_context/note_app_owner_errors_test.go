package application_context

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"gorm.io/gorm"
)

// An error from creating the note or its group is a 4xx only when it is one the
// caller can fix; anything else is the generic 500 with the cause in the log.
func TestOwnerCreateError(t *testing.T) {
	for _, known := range []string{"note name needed", "owner group not found", "note type not found", "group name needed"} {
		e := ownerCreateError(fmt.Errorf("could not create the group for grant %q: %w", "g", errors.New(known)))
		assert.Equal(t, http.StatusUnprocessableEntity, e.Status, known)
		assert.Contains(t, e.Err, known)
	}
	raw := ownerCreateError(errors.New(`pq: duplicate key value violates unique constraint "groups_pkey" (dsn=host=db password=hunter2)`))
	assert.Equal(t, http.StatusInternalServerError, raw.Status)
	assert.Equal(t, "internal error", raw.Err)
	assert.NotContains(t, raw.Body()["message"], "hunter2")
}

// A note owner change that gave up waiting for the group tree lock wrote
// nothing and may be retried: 503, like every other ErrGroupTreeBusy.
func TestOwnerCreateErrorGroupTreeBusyIs503(t *testing.T) {
	e := ownerCreateError(fmt.Errorf("%w (waited 5s)", ErrGroupTreeBusy))
	assert.Equal(t, http.StatusServiceUnavailable, e.Status)
}

// A refusal for an account changed after the request was bound is 403, though
// ErrAccountChanged wraps gorm.ErrRecordNotFound (R3-3).
func TestOwnerCreateErrorAccountChangedIs403(t *testing.T) {
	e := ownerCreateError(fmt.Errorf("could not create the note: %w", ErrAccountChanged))
	assert.Equal(t, http.StatusForbidden, e.Status)
}

// A failed read of the carrier note is a 404 only when the note is gone (or
// outside the caller's scope); any other failure is a 500, not a 404 that tells
// the caller the note does not exist (R5-4).
func TestNoteLookupError(t *testing.T) {
	missing := noteLookupError(fmt.Errorf("read note 7: %w", gorm.ErrRecordNotFound))
	assert.Equal(t, http.StatusNotFound, missing.Status)

	broken := noteLookupError(errors.New("pq: canceling statement due to statement timeout"))
	assert.Equal(t, http.StatusInternalServerError, broken.Status)
	assert.Equal(t, "internal error", broken.Err)
	assert.NotContains(t, broken.Body()["message"], "statement timeout")
}
