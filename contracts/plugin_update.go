package contracts

// PluginUpdateOptions carry the operator's approval of an update.
type PluginUpdateOptions struct {
	// Commit is the candidate the operator reviewed. Required with either
	// confirmation, so an approval cannot carry over to a different version.
	Commit             string
	ConfirmPermissions bool
	ConfirmCommands    bool
	// Approval is the token the preview or the 409 gave for what it showed.
	// Required with either confirmation: the commit alone does not pin what is
	// asked for, which depends on the consent on record as well as the
	// candidate, and both can change between review and click.
	Approval string
}

// PluginUpdateResult describes an applied update.
type PluginUpdateResult struct {
	Plugin   string `json:"name"`
	Version  string `json:"version"`
	Commit   string `json:"commit"`
	Enabled  bool   `json:"enabled"`
	Warning  string `json:"warning,omitempty"`
	Previous string `json:"previousVersion"`
}
