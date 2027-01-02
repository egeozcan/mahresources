package template_context_providers

import (
	"fmt"
	"strings"
	"time"

	"mahresources/application_context"
)

// The AI section keeps its own Alpine component (aiSettings.js). For search,
// nav and "Only changed" the page treats each of its four cards as one item.

// aiCardIDs in display order; each is the id of a wrapper in aiSettings.tpl.
var aiCardIDs = []string{"ai-models", "ai-runs", "ai-endpoint", "ai-keys"}

var aiRunKeys = map[string]bool{
	"ai_template_generation_mode":  true,
	"ai_template_max_turns":        true,
	"ai_template_run_deadline":     true,
	"ai_template_run_token_budget": true,
}

// aiCardOwner names the card that edits (or, for the privacy mode, explains)
// an AI key. Every AI key has exactly one owner.
func aiCardOwner(key string) string {
	switch {
	case strings.HasSuffix(key, "_api_key"):
		return "ai-keys"
	case key == "ai_custom_base_url":
		return "ai-endpoint"
	case aiRunKeys[key]:
		return "ai-runs"
	default:
		return "ai-models"
	}
}

// aiDetailItem is one line of an AI card's More detail.
type aiDetailItem struct {
	Label string
	Text  string
}

// aiCardView is the page copy and search data for one AI card.
type aiCardView struct {
	ID          string
	SummaryText string
	Details     []aiDetailItem
	// Keys is the space-separated list of owned keys, for cardChanged().
	Keys string
	// SearchText is what search matches; SearchDetails is the text inside the
	// profile forms' "Advanced limits" disclosures (models card only).
	SearchText    string
	SearchDetails string
	// SearchVisible is the card's own visible text; SearchMore is its More
	// detail, which search opens for a word found only there.
	SearchVisible string
	SearchMore    string
}

var aiProviderLabels = "DeepSeek OpenRouter OpenAI Anthropic OpenAI-compatible custom endpoint"

var aiCardSummaries = map[string]string{
	"ai-models":   "Which provider and model write MRQL queries and category templates for you, which ones plugins may ask, and which one answers in the chat.",
	"ai-runs":     "Limits for a whole template-generation run: how many steps, how long, how many tokens.",
	"ai-endpoint": "Point the custom provider at any OpenAI-compatible server, such as a local LLM.",
	"ai-keys":     "API keys for each provider. Keys are write-only: you can replace or clear them, never read them back.",
}

// aiCardVisibleText is each card's visible titles and field labels.
var aiCardVisibleText = map[string]string{
	"ai-models":   "MRQL generation Template generation Requests from plugins Assistant Provider Model ID What this model can read Also let people send to Also over plain HTTP Tag names Let the assistant see the names of all tags Tags it may always see and suggest Reason Save profile Reset feature",
	"ai-runs":     "Template generation runs Mode Harness Classic Max Turns Run deadline Token budget Reason Save run settings",
	"ai-endpoint": "OpenAI-compatible endpoint Base URL Reason Save base URL Reset base URL",
	"ai-keys":     "Provider API keys DeepSeek OpenRouter OpenAI Anthropic New API key Replace key Clear key Reset key",
}

// aiAdvancedSearchText is the visible text of the "Advanced limits and
// template call profiles" disclosure inside each profile form.
const aiAdvancedSearchText = "advanced limits and template call profiles default output token limit default call timeout model override output token limit call timeout css slot html/css pair design plan single-call bundle metaschema"

func aiRange(spec application_context.SettingSpec) string {
	if spec.Type == application_context.SettingTypeDuration {
		return ShortDuration(time.Duration(spec.MinNumeric)) + " to " + ShortDuration(time.Duration(spec.MaxNumeric))
	}
	return fmt.Sprintf("%d to %d", spec.MinNumeric, spec.MaxNumeric)
}

// aiCardDetails builds each card's More detail from the AI specs, so the
// stated ranges always equal the spec bounds.
func aiCardDetails(specs map[string]application_context.SettingSpec) map[string][]aiDetailItem {
	tokens := specs["ai_mrql_deepseek_max_tokens"]
	timeout := specs["ai_mrql_deepseek_timeout"]
	turns := specs["ai_template_max_turns"]
	deadline := specs["ai_template_run_deadline"]
	budget := specs["ai_template_run_token_budget"]
	return map[string][]aiDetailItem{
		"ai-models": {
			{"Provider", "Which AI service answers these requests. Each provider keeps its own saved models."},
			{"Model ID", "The exact model ID from the selected provider. It must support text generation."},
			{"Default output token limit", "Most tokens one reply may use, " + aiRange(tokens) + ". 0 = the provider's default."},
			{"Default call timeout", "Longest one call may take, " + aiRange(timeout) + ", such as 60s or 2m. 0s = the provider's default."},
			{"Template call profiles", "Template generation can use another model, limit or timeout for each kind of call. An empty model or a 0 limit uses the default above."},
			{"Requests from plugins", "Off until you choose a provider here, also when the other features have keys. A person sees each request and sends it."},
			{"Assistant", "The chat. Off until you choose a provider here, also when the other features have keys. It reads what people add to a chat and nothing else in the library."},
			{"What this model can read", "Text, pictures and PDFs differ by model. A provider refuses a request with something its model does not read, and a person is not offered a provider that cannot read what is attached."},
			{"Also let people send to", "Further providers for plugins and for the chat. Without a tick only the chosen provider is on offer, whatever keys and models are stored."},
			{"Also over plain HTTP", "Browsers protect the review window only over https and on localhost. Off, plugins cannot ask an AI over plain http."},
			{"Tag names", "The assistant sees the tags on the items added to a chat and those in the allow list, or the names of all tags if you let it."},
			{"Template privacy mode", "Not set on this page. Set it with mr admin settings set ai_template_privacy_mode always (or per-run), or through the API."},
			{"Setting keys", "ai_<feature>_provider and ai_<feature>_<provider>_<field>, such as ai_mrql_openai_model. For plugins and the assistant also ai_<feature>_<provider>_input and ai_<feature>_also_offer, for plugins ai_plugin_allow_plain_http, and for the assistant ai_assistant_all_tags and ai_assistant_tags."},
		},
		"ai-runs": {
			{"Mode", "Harness lets the model read your data with tools over several turns before it submits a draft. Classic makes one call with repair and fan-out."},
			{"Max Turns", "How many steps a run may take, " + aiRange(turns) + "."},
			{"Run deadline", "Wall-clock limit of a whole run, " + aiRange(deadline) + "."},
			{"Token budget", "Tokens a whole run may use, " + aiRange(budget) + ". Cached prompt tokens count a quarter."},
			{"Setting keys", "ai_template_generation_mode, ai_template_max_turns, ai_template_run_deadline, ai_template_run_token_budget."},
		},
		"ai-endpoint": {
			{"Base URL", "Requests go to the base URL followed by /chat/completions. Works with llama.cpp, vLLM, LM Studio or Ollama. No user info, query or fragment."},
			{"API key", "Optional: save one under Provider API keys if the server needs it."},
			{"Slow local models", "Raise the call timeout under Advanced limits and, for template generation, the run deadline."},
			{"Security", "Over plain http, your data crosses the network unencrypted unless the network itself is. Saving does not contact the server."},
			{"Setting key", "ai_custom_base_url."},
		},
		"ai-keys": {
			{"Replace", "Saves a new key for that provider."},
			{"Clear", "Removes the saved key and disables the environment fallback."},
			{"Reset", "Removes the saved key and goes back to the environment fallback, if one is set."},
			{"Storage", "Keys persist unencrypted in the server database and are never sent back to this page."},
			{"Setting keys", "ai_<provider>_api_key, such as ai_openai_api_key."},
		},
	}
}

// aiCardsView names the four cards for the template.
type aiCardsView struct {
	Models, Runs, Endpoint, Keys aiCardView
}

// buildAICards returns the four AI cards with their owned keys and search
// text, built from the AI views the server lists.
func buildAICards(views []application_context.SettingView) aiCardsView {
	cards := buildAICardMap(views)
	return aiCardsView{Models: cards["ai-models"], Runs: cards["ai-runs"], Endpoint: cards["ai-endpoint"], Keys: cards["ai-keys"]}
}

func buildAICardMap(views []application_context.SettingView) map[string]aiCardView {
	specs := application_context.BuildSpecsExported()
	details := aiCardDetails(specs)
	keys := map[string][]string{}
	for _, v := range views {
		if v.Group == application_context.GroupAI {
			owner := aiCardOwner(v.Key)
			keys[owner] = append(keys[owner], v.Key)
		}
	}
	cards := make(map[string]aiCardView, len(aiCardIDs))
	for _, id := range aiCardIDs {
		parts := []string{aiCardSummaries[id]}
		var more []string
		for _, d := range details[id] {
			parts = append(parts, d.Label, d.Text)
			more = append(more, d.Label, d.Text)
		}
		for _, k := range keys[id] {
			parts = append(parts, k, strings.ReplaceAll(k, "_", " "))
		}
		card := aiCardView{ID: id, SummaryText: aiCardSummaries[id], Details: details[id], Keys: strings.Join(keys[id], " "),
			SearchVisible: strings.ToLower(aiCardSummaries[id] + " " + aiCardVisibleText[id]), SearchMore: strings.ToLower(strings.Join(more, " "))}
		switch id {
		case "ai-models":
			parts = append(parts, "ai generation mrql generation template generation plugins assistant chat provider model id privacy", aiProviderLabels)
			card.SearchDetails = aiAdvancedSearchText
		case "ai-runs":
			parts = append(parts, "template generation runs harness classic")
		case "ai-endpoint":
			parts = append(parts, "openai-compatible endpoint custom provider local llm")
		case "ai-keys":
			parts = append(parts, "provider api keys key token secret credential", aiProviderLabels)
		}
		card.SearchText = strings.ToLower(strings.Join(parts, " "))
		cards[id] = card
	}
	return cards
}
