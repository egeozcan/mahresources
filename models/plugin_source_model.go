package models

import "time"

// PluginSource records where a git-installed plugin came from, which version of
// it is installed, and the newer version a check found, if any.
//
// A plugin without a row was placed in the plugin directory by hand and is
// never offered an update or an uninstall.
type PluginSource struct {
	ID        uint      `gorm:"primarykey"`
	CreatedAt time.Time `gorm:"index"`
	UpdatedAt time.Time `gorm:"index"`

	PluginName string `gorm:"uniqueIndex:idx_plugin_source_name"`
	RepoURL    string
	// Ref is the branch or tag being followed, or the pinned commit. For a
	// semver tag it is the installed tag and moves forward with each update.
	Ref string
	// TrackKind is plugingit.TrackBranch, TrackTag or TrackCommit.
	TrackKind string
	// Subdir is the plugin's directory inside the repository, empty for its
	// root.
	Subdir string

	InstalledCommit  string
	InstalledVersion string
	InstalledAt      time.Time

	// The candidate is the newer version the last check found and staged.
	// Empty CandidateCommit means no update is available.
	CandidateCommit  string
	CandidateRef     string
	CandidateVersion string
	// CandidateGrants is the plugin_system.GrantsFingerprint of what the
	// candidate declared when the check staged it. The preview shows that, and
	// an update applies the candidate only while it still declares it: a
	// plugin.lua that declares something different on another read cannot have
	// one version approved and another applied.
	CandidateGrants string

	LastCheckedAt *time.Time
	LastError     string `gorm:"type:text"`
}
