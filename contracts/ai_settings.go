package contracts

// AIGenerationProfiles describes effective generation routing without credentials.
type AIGenerationProfiles struct {
	MRQL     AIGenerationProfile `json:"mrql"`
	Template AIGenerationProfile `json:"template"`
	// Plugin's provider is "off" until an administrator chooses one.
	Plugin AIGenerationProfile `json:"plugin"`
}

type AIGenerationProfile struct {
	Provider       string                    `json:"provider"`
	Model          string                    `json:"model"`
	Configured     bool                      `json:"configured"`
	MaxTokens      int                       `json:"maxTokens"`
	Timeout        string                    `json:"timeout"`
	BundleDeadline string                    `json:"bundleDeadline,omitempty"`
	Profiles       []AIGenerationCallProfile `json:"profiles,omitempty"`
	// Destinations is who plugins can send to: the chosen provider first, then
	// those also on offer, and only the ones that are set up.
	Destinations []AIGenerationDestination `json:"destinations,omitempty"`
}

// AIGenerationDestination is one provider a person can send a plugin's request to.
type AIGenerationDestination struct {
	Provider string `json:"provider"`
	Label    string `json:"label"`
	Model    string `json:"model"`
	Host     string `json:"host"`
}

type AIGenerationCallProfile struct {
	Kind          string `json:"kind"`
	Model         string `json:"model"`
	ReasoningMode string `json:"reasoningMode"`
	MaxTokens     int    `json:"maxTokens"`
	Timeout       string `json:"timeout"`
}
