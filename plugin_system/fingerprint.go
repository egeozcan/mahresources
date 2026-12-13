package plugin_system

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
)

// ErrCommandsChangedSinceReview is returned when a command confirmation names
// commands other than the ones the plugin declares now: the plugin's files
// were replaced after the confirmation was shown.
var ErrCommandsChangedSinceReview = errors.New("the plugin's commands changed since they were shown; review them again")

// ErrPermissionsChangedSinceReview is returned when an enable names grants
// other than the ones the plugin declares now: its files were replaced after
// the page that offered the enable was shown.
var ErrPermissionsChangedSinceReview = errors.New("the plugin's permissions changed since they were shown; review them again")

// ApprovalFingerprint identifies an arbitrary review payload.
func ApprovalFingerprint(v any) string {
	return fingerprintJSON(v)
}

// CommandsFingerprint identifies the command review data an operator is shown
// for m (names, argv, timeouts, input files). A confirmation that carries it
// covers exactly those commands.
func CommandsFingerprint(m Manifest) string {
	return fingerprintJSON(CommandDisplays(m))
}

// GrantsFingerprint identifies a set of grants, for binding an approval to
// what was reviewed.
func GrantsFingerprint(g Grants) string {
	return fingerprintJSON(g)
}

func fingerprintJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
