package query_models

import "mahresources/models/types"

// These types describe the owner routes of note apps for the OpenAPI document
// and the MCP tool schemas. The handlers decode the bodies themselves, with
// exact keys, so a field that is not listed here is refused rather than ignored.

// NoteAppCreateRequest is the body of POST /v1/note/app.
type NoteAppCreateRequest struct {
	NoteID  uint   `json:"noteId"`
	Name    string `json:"name"`
	OwnerID uint   `json:"ownerId"`
	Title   string `json:"title"`
	HTML    string `json:"html"`
	Lang    string `json:"lang"`
	// Grants are proposed grants, always saved pending: [{name, kind, label, config}].
	Grants []types.JSON `json:"grants"`
}

// NoteAppContentRequest is the body of PUT /v1/note/app/content.
type NoteAppContentRequest struct {
	BlockID uint    `json:"blockId"`
	Title   *string `json:"title"`
	HTML    *string `json:"html"`
	Lang    *string `json:"lang"`
	// BaseHash is the draftContentHash the editor read; a different current hash gives 409.
	BaseHash *string `json:"baseHash"`
}

// NoteAppGrantsRequest is the body of PUT /v1/note/app/grants.
type NoteAppGrantsRequest struct {
	BlockID uint `json:"blockId"`
	// Grants is the complete set: [{name, kind, label, config}].
	Grants []types.JSON `json:"grants"`
	// ExpectedVersions lists every existing grant by name with the version read.
	ExpectedVersions map[string]uint `json:"expectedVersions"`
	DryRun           bool            `json:"dryRun"`
	// StripPrivateFields allows removing a collection grant whose entries hold
	// private fields: those keys are removed from the entry notes in the same save.
	StripPrivateFields bool `json:"stripPrivateFields"`
	// DropEntries allows removing (or renaming) a grant that holds live entries.
	// The entry notes stay but lose their link to the app. Without it such a save
	// is refused with 409 grant_has_entries.
	DropEntries bool `json:"dropEntries"`
}

// NoteAppGrantRefRequest names one grant at the version a person saw.
type NoteAppGrantRefRequest struct {
	ID      uint `json:"id"`
	Version uint `json:"version"`
}

// NoteAppEnableRequest is the body of POST /v1/note/app/grant/enable.
type NoteAppEnableRequest struct {
	BlockID     uint                     `json:"blockId"`
	ContentHash string                   `json:"contentHash"`
	Grants      []NoteAppGrantRefRequest `json:"grants"`
	// AcknowledgeCheck is "problems" to publish despite accessibility findings.
	AcknowledgeCheck string `json:"acknowledgeCheck"`
	// Share also shares the note and returns the link.
	Share bool `json:"share"`
}

// NoteAppDisableRequest is the body of POST /v1/note/app/grant/disable.
type NoteAppDisableRequest struct {
	BlockID uint     `json:"blockId"`
	Names   []string `json:"names"`
}

// NoteAppBlockRequest is the body of POST /v1/note/app/pause and /resume.
type NoteAppBlockRequest struct {
	BlockID uint `json:"blockId"`
}

// NoteAppCallRequest is the body of POST /v1/note/app/call.
type NoteAppCallRequest struct {
	BlockID uint       `json:"blockId"`
	Mode    string     `json:"mode"`
	Grant   string     `json:"grant"`
	Op      string     `json:"op"`
	Args    types.JSON `json:"args"`
}

// NoteAppCheckRequest is the body of POST /v1/note/app/check.
type NoteAppCheckRequest struct {
	BlockID     uint         `json:"blockId"`
	ContentHash string       `json:"contentHash"`
	Findings    []types.JSON `json:"findings"`
}

// NoteShareRotateRequest is the body of POST /v1/note/share/rotate.
type NoteShareRotateRequest struct {
	NoteID uint `json:"noteId"`
}
