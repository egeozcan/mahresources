package api_handlers

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"mahresources/application_context"
	"mahresources/models/database_scopes"
	"mahresources/plugin_system"
	"mahresources/schemaconcrete"

	"gorm.io/gorm"
)

// mrqlFilterErrorStatus is the status for an MRQLFilterError: the caller's
// input, unless the filter was good and ran out of time.
func mrqlFilterErrorStatus(err error) int {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return http.StatusGatewayTimeout
	case errors.Is(err, context.Canceled):
		return http.StatusRequestTimeout
	}
	return http.StatusBadRequest
}

// isMRQLFilterError reports whether err originates from a bad list-page MRQL
// filter expression (the package 5 `mrql=` parameter). Such errors are caused by
// the caller's input and must map to HTTP 400 rather than 404/500.
func isMRQLFilterError(err error) bool {
	var mfe *application_context.MRQLFilterError
	return errors.As(err, &mfe)
}

// statusCodeForError inspects an error message and returns an appropriate HTTP
// status code. This centralises the mapping so that handlers return consistent
// codes for well-known error categories.
//
//   - an MRQL list filter      -> 400, 504 or 408 (mrqlFilterErrorStatus)
//   - "record not found"      -> 404 (GORM's ErrRecordNotFound)
//   - "not found"             -> 404 (download queue / generic)
//   - undecodable media       -> 415
//   - validation-style errors -> 400
//   - missing ffmpeg          -> 503
//   - "attempt to write"      -> 400 (readonly DB violation)
//   - default                 -> the supplied fallback
func statusCodeForError(err error, fallback int) int {
	if err == nil {
		return fallback
	}

	if isMRQLFilterError(err) {
		return mrqlFilterErrorStatus(err)
	}

	// Typed refusals are matched first, and deliberately: these are
	// authorization answers, and they carry wording the substring scan below
	// would claim for something else. "your role does not have permission…"
	// and "not available to a group-limited principal…" would have to be
	// phrased around "cannot be" and "not found" forever to keep their status,
	// which is not a property a message should have to have.
	if errors.Is(err, application_context.ErrRoleCapability) ||
		errors.Is(err, application_context.ErrGlobalCascadeScoped) ||
		errors.Is(err, application_context.ErrSavedSQLScoped) ||
		errors.Is(err, application_context.ErrPrivateStoragePath) ||
		errors.Is(err, application_context.ErrAccountChanged) {
		return http.StatusForbidden
	}

	if errors.Is(err, application_context.ErrTooManyResources) {
		return http.StatusBadRequest
	}

	// A manual schedule run that was refused. Typed for the same reason the two
	// above are: "no such plugin schedule" contains no "not found", and "already
	// running" matches nothing in the scan below, so both would fall through to
	// 500 — an outage's status for an answer that is simply no.
	//
	// The other four are 409 rather than 400: the request is well formed and the
	// operator asked for something reasonable, and what refuses is the state of
	// the row, or of the plugin and the job budget a run that did not start was
	// waiting for. That is the status ErrLastAdmin already uses for the same shape.
	if errors.Is(err, application_context.ErrScheduleNotFound) {
		return http.StatusNotFound
	}
	if errors.Is(err, application_context.ErrScheduleNotDeclared) ||
		errors.Is(err, application_context.ErrScheduleUnowned) ||
		errors.Is(err, application_context.ErrScheduleBusy) ||
		errors.Is(err, application_context.ErrScheduleDidNotStart) {
		return http.StatusConflict
	}
	// A cancel of a deferred download that had already ended. Its wording matches
	// nothing in the scan below, so it would fall through to 500 for an answer
	// that is simply no; 409 because what refuses is the state of the row.
	if errors.Is(err, application_context.ErrScheduledDownloadEnded) {
		return http.StatusConflict
	}

	// Template Revision refusals, typed because the wording ("rejected",
	// "is invalid") matches nothing in the scan below.
	if errors.Is(err, application_context.ErrTemplateRevisionNotFound) {
		return http.StatusNotFound
	}
	if errors.Is(err, application_context.ErrTemplateRevisionInvalid) {
		return http.StatusBadRequest
	}

	// A dependency the deployment does not have. Not the caller's fault and not
	// a missing resource, so neither 400 nor 404: the request is well formed and
	// the video is there, and what cannot be done is the operation. Typed for the
	// same reason as the refusals above -- "ffmpeg not found" is the natural way
	// to say this, and the scan below would answer it 404, telling the caller
	// their resource does not exist.
	if errors.Is(err, application_context.ErrFfmpegUnavailable) {
		return http.StatusServiceUnavailable
	}
	// Saved SQL refused because the PostgreSQL role behind DB_READONLY_DSN can
	// do more than read the content tables. 503 for the same reason as ffmpeg:
	// the request is well formed and the caller is allowed to make it; what is
	// missing is the deployment's configuration, and the refusal lifts by
	// itself, within a minute, once an administrator fixes the role. Neither
	// 403 (it is not about who asks) nor 409 (no resource's state conflicts).
	if errors.Is(err, application_context.ErrSavedSQLUnavailable) {
		return http.StatusServiceUnavailable
	}

	// Resource Reduction refusals, typed for the same reason the ones above are:
	// "no such Resource Reduction" contains no "not found", and the conflict's
	// wording matches nothing in the scan below, so both would fall through to
	// 500 — an outage's status for an answer that is simply no. 409 rather than
	// 400 for the last two: the request is well formed and what refuses is the
	// state of the row, which is the shape ErrLastAdmin already uses.
	if errors.Is(err, application_context.ErrReductionNotFound) {
		return http.StatusNotFound
	}
	// Being upgraded or still building its indexes is the deployment's state, and it
	// lifts by itself: 503, not a conflict the caller could resolve.
	if errors.Is(err, application_context.ErrReductionUpgrading) ||
		errors.Is(err, application_context.ErrReductionIndexesBuilding) {
		return http.StatusServiceUnavailable
	}
	if errors.Is(err, application_context.ErrReductionConflict) ||
		errors.Is(err, application_context.ErrReductionBusy) ||
		errors.Is(err, application_context.ErrReductionLeaseLost) ||
		errors.Is(err, application_context.ErrReductionClusterReadOnly) ||
		errors.Is(err, application_context.ErrReductionClusterFixedSeed) ||
		errors.Is(err, application_context.ErrReductionClusterSettled) ||
		errors.Is(err, application_context.ErrReductionCountMismatch) ||
		errors.Is(err, application_context.ErrReductionApplyFiguresChanged) ||
		errors.Is(err, application_context.ErrReductionClusterStale) ||
		errors.Is(err, application_context.ErrReductionNothingToRemove) ||
		errors.Is(err, application_context.ErrReductionClusterNotOpen) {
		return http.StatusConflict
	}
	// A refusal about the request rather than about the state of the row: an
	// unacknowledged oversized Cluster, a restore with no match to put back, or a
	// restore of a member outside the Extent, which may never become a Loser.
	// All are 400, because the request is missing something it must carry.
	if errors.Is(err, application_context.ErrReductionOversizedUnexpanded) ||
		errors.Is(err, application_context.ErrReductionRestoreUnpaired) ||
		errors.Is(err, application_context.ErrReductionRestoreOutsider) ||
		errors.Is(err, application_context.ErrReductionBulkTarget) ||
		errors.Is(err, application_context.ErrReductionBulkTooMany) ||
		errors.Is(err, application_context.ErrReductionSelectionTooLarge) ||
		errors.Is(err, application_context.ErrReductionBulkNeedsCount) {
		return http.StatusBadRequest
	}

	// A malformed date bound: `?createdAfter=last%20tuesday`, or a year no
	// database here can hold. Typed for the same reason the refusals above are —
	// "is not a valid date" matches nothing in the scan below, so it fell through
	// to 500 and reported the caller's own typo as an outage.
	if errors.Is(err, database_scopes.ErrInvalidDateFilter) {
		return http.StatusBadRequest
	}

	// Mass-edit refusals, typed before the substring scan for the same reason
	// as every block above. ErrMassEditSetChanged and ErrMassEditOwnershipCycle
	// are 409: the request is well formed and what refuses is the state of the
	// world, as is ErrScopedDeleteCycle (the stored hierarchy loops through
	// the group a group-limited account deletes) and ErrLinkTargetGone (a linked
	// entity was deleted after the request validated it). ErrMassEditOwnerClearScoped is an authorization answer (403) whose
	// wording contains no generic pattern. ErrMassEditTooLarge is 400 — it asks
	// for more than policy allows — and its message names the cap.
	if errors.Is(err, application_context.ErrMassEditSetChanged) ||
		errors.Is(err, application_context.ErrMassEditOwnershipCycle) ||
		errors.Is(err, application_context.ErrScopedDeleteCycle) ||
		errors.Is(err, application_context.ErrLinkTargetGone) {
		return http.StatusConflict
	}
	// An interactive group owner change that gave up waiting for the tree lock
	// a long delete or merge holds: nothing was written, so retry later.
	if errors.Is(err, application_context.ErrGroupTreeBusy) {
		return http.StatusServiceUnavailable
	}
	if errors.Is(err, application_context.ErrMassEditOwnerClearScoped) ||
		errors.Is(err, application_context.ErrScopedOwnerClear) {
		return http.StatusForbidden
	}
	if errors.Is(err, application_context.ErrMassEditTooLarge) ||
		errors.Is(err, application_context.ErrInvalidMRQLSnapshot) {
		return http.StatusBadRequest
	}

	// A plugin veto from a before-hook. The status used to come from the scan
	// below, over the message "plugin aborted: <the plugin author's own
	// words>" — so a reason phrased "this cannot be deleted" produced 400 and
	// "protected by policy" produced 500, for the same event. Plugin API
	// endpoints already answer 400 for mah.abort (api_endpoints.go), and one
	// event should not have two statuses depending on which door it came
	// through, so the CRUD path joins them rather than inventing a third.
	var abort *plugin_system.PluginAbortError
	if errors.As(err, &abort) {
		return http.StatusBadRequest
	}

	var concreteErr *schemaconcrete.ViolationError
	if errors.As(err, &concreteErr) {
		return http.StatusBadRequest
	}

	msg := strings.ToLower(err.Error())

	// Not-found conditions
	if msg == "record not found" || strings.Contains(msg, "not found") {
		return http.StatusNotFound
	}

	// Unsupported media: the request is well formed, but the resource's
	// stored bytes are not something the image pipeline can process. Checked
	// before the validation patterns below, whose "must be"/"cannot be"
	// wording would otherwise claim these first.
	unsupportedMediaPatterns := []string{
		"is not a raster image format",
		"could not be decoded as an image",
	}
	for _, pattern := range unsupportedMediaPatterns {
		if strings.Contains(msg, pattern) {
			return http.StatusUnsupportedMediaType
		}
	}

	// Validation / bad-request conditions
	validationPatterns := []string{
		"invalid json",
		"invalid meta",
		"is required",
		"is not in a",
		"must be",
		"cannot be",
		"cannot delete",
		"attempt to write",
		"readonly database",
	}
	for _, pattern := range validationPatterns {
		if strings.Contains(msg, pattern) {
			return http.StatusBadRequest
		}
	}

	return fallback
}

// aggregateStatusCode picks one status for a batch operation that collected
// several per-item errors. When every item failed the same way the batch
// reports that specific status; a mixture falls back, because no single code
// describes it honestly.
func aggregateStatusCode(errs []error, fallback int) int {
	if len(errs) == 0 {
		return fallback
	}

	status := statusCodeForError(errs[0], fallback)
	for _, err := range errs[1:] {
		if statusCodeForError(err, fallback) != status {
			return fallback
		}
	}
	return status
}

// joinErrors flattens a batch's errors into one message, de-duplicating
// identical causes so a bulk action over 50 unreadable files does not produce
// 50 copies of the same sentence.
func joinErrors(errs []error) error {
	if len(errs) == 0 {
		return nil
	}

	seen := make(map[string]struct{}, len(errs))
	messages := make([]string, 0, len(errs))
	for _, err := range errs {
		msg := err.Error()
		if _, dup := seen[msg]; dup {
			continue
		}
		seen[msg] = struct{}{}
		messages = append(messages, msg)
	}

	return errors.New(strings.Join(messages, "; "))
}

// ownerFormErrorStatus is the status the group and note create/edit handlers
// answer a write error with: 403 for an owner clear a group-limited account
// may not make, 503 for an owner change that gave up waiting for the group
// tree lock (nothing was written, so the client may retry), 400 otherwise.
// HandleFormErrorWithStatus sends it to JSON clients only; an HTML form post
// gets the usual redirect back to the form with the message.
func ownerFormErrorStatus(err error) int {
	switch {
	case errors.Is(err, application_context.ErrScopedOwnerClear):
		return http.StatusForbidden
	case errors.Is(err, application_context.ErrGroupTreeBusy):
		return http.StatusServiceUnavailable
	}
	return http.StatusBadRequest
}

// updateErrorStatus is the status an update handler answers a write error
// with: 404 when the row was gone by the time the write reached it
// (saveExisting returns gorm.ErrRecordNotFound for a row deleted after it was
// read, rather than inserting it again), and the handler's own status, given
// as fallback, for anything else. An account changed since the request was
// bound is 403, matched first: ErrAccountChanged wraps gorm.ErrRecordNotFound.
func updateErrorStatus(err error, fallback int) int {
	switch {
	case errors.Is(err, application_context.ErrAccountChanged):
		return http.StatusForbidden
	case errors.Is(err, gorm.ErrRecordNotFound):
		return http.StatusNotFound
	}
	return fallback
}
