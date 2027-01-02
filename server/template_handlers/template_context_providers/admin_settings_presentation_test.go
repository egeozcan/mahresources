package template_context_providers

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"mahresources/application_context"
)

func nonAISpecs() map[string]application_context.SettingSpec {
	out := map[string]application_context.SettingSpec{}
	for k, s := range application_context.BuildSpecsExported() {
		if s.Group != application_context.GroupAI {
			out[k] = s
		}
	}
	return out
}

func TestSettingPresentations_CoverEveryRegisteredKey(t *testing.T) {
	specs := nonAISpecs()
	sections := map[string]bool{}
	for _, s := range runtimeSettingsSections {
		sections[s.ID] = true
	}
	seen := map[string]bool{}
	for _, p := range settingPresentations {
		if seen[p.Key] {
			t.Errorf("%s has two presentation entries", p.Key)
		}
		seen[p.Key] = true
		if _, ok := specs[p.Key]; !ok {
			t.Errorf("presentation entry %s names no registered setting", p.Key)
		}
		if strings.TrimSpace(p.SummaryText) == "" || strings.TrimSpace(p.Keywords) == "" {
			t.Errorf("%s needs a SummaryText and Keywords", p.Key)
		}
		if !sections[p.Section] {
			t.Errorf("%s names unknown section %q", p.Key, p.Section)
		}
		if _, ok := takesEffectSentences[p.Timing]; !ok {
			t.Errorf("%s: no page sentence for timing %q", p.Key, p.Timing)
		}
	}
	for k := range specs {
		if !seen[k] {
			t.Errorf("registered setting %s has no presentation entry; add one to settingPresentations", k)
		}
	}
}

func TestSettingPresentations_FormatsMatchSpecs(t *testing.T) {
	specs := nonAISpecs()
	for _, p := range settingPresentations {
		s := specs[p.Key]
		switch p.Format {
		case "":
		case "bytes":
			if s.Type != application_context.SettingTypeInt && s.Type != application_context.SettingTypeInt64 {
				t.Errorf("%s: bytes format on a %s spec", p.Key, s.Type)
			}
		case "flag":
			if s.MinNumeric != 0 || s.MaxNumeric != 1 || !s.AllowZero || p.FlagLabel == "" {
				t.Errorf("%s: flag format needs a 0..1 AllowZero spec and a FlagLabel", p.Key)
			}
		default:
			t.Errorf("%s: unknown format %q", p.Key, p.Format)
		}
		if p.ZeroMeans != "" && (!s.AllowZero || p.Format == "flag") {
			t.Errorf("%s: ZeroMeans set but 0 is not an ordinary allowed value", p.Key)
		}
		if p.EmptyMeans != "" && s.Type != application_context.SettingTypeString {
			t.Errorf("%s: EmptyMeans on a non-string spec", p.Key)
		}
		if s.Secret {
			t.Errorf("%s: a secret cannot be rendered by the generic row", p.Key)
		}
		if p.RangeText != "" && (!strings.HasPrefix(p.RangeText, fmt.Sprintf("%d ", s.MinNumeric)) || !strings.Contains(p.RangeText, fmt.Sprintf(" %d ", s.MaxNumeric))) {
			t.Errorf("%s: RangeText %q does not state the spec bounds %d..%d", p.Key, p.RangeText, s.MinNumeric, s.MaxNumeric)
		}
	}
}

// docsSettingsTable parses the runtime-editable table of the docs page into
// key -> {boot flag, takes effect}.
func docsSettingsTable(t *testing.T) map[string][2]string {
	t.Helper()
	raw, err := os.ReadFile("../../../docs-site/docs/configuration/runtime-settings.md")
	if err != nil {
		t.Fatalf("read docs table: %v", err)
	}
	rows := map[string][2]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		if !strings.HasPrefix(line, "| `") {
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		if len(cells) < 5 {
			continue
		}
		clean := func(s string) string { return strings.Trim(strings.TrimSpace(s), "`") }
		rows[clean(cells[0])] = [2]string{clean(cells[3]), clean(cells[4])}
	}
	return rows
}

func TestSettingPresentations_MatchDocsTable(t *testing.T) {
	docs := docsSettingsTable(t)
	for _, p := range settingPresentations {
		row, ok := docs[p.Key]
		if !ok {
			t.Errorf("%s has no row in runtime-settings.md", p.Key)
			continue
		}
		wantFlag := row[0]
		if wantFlag == "(runtime only)" {
			wantFlag = ""
		}
		if p.BootFlag != wantFlag {
			t.Errorf("%s: BootFlag %q, docs say %q", p.Key, p.BootFlag, row[0])
		}
		if p.Timing != row[1] {
			t.Errorf("%s: Timing %q, docs say %q", p.Key, p.Timing, row[1])
		}
	}
}

func readMainGo(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("../../../main.go")
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}
	return string(raw)
}

// flagLine returns the main.go line declaring -name, or "".
func flagLine(mainGo, name string) string {
	re := regexp.MustCompile(`(?m)^.*flag\.[A-Za-z0-9]+\("` + regexp.QuoteMeta(name) + `".*$`)
	return re.FindString(mainGo)
}

func TestSettingPresentations_EnvVarsMatchMainGo(t *testing.T) {
	mainGo := readMainGo(t)
	for _, p := range settingPresentations {
		if p.BootFlag == "" {
			if p.EnvVar != "" {
				t.Errorf("%s: runtime-only setting with EnvVar %q", p.Key, p.EnvVar)
			}
			continue
		}
		line := flagLine(mainGo, strings.TrimPrefix(p.BootFlag, "-"))
		if line == "" {
			t.Errorf("%s: main.go declares no flag %s", p.Key, p.BootFlag)
			continue
		}
		if p.EnvVar == "" || !strings.Contains(line, `"`+p.EnvVar+`"`) {
			t.Errorf("%s: EnvVar %q is not the env var on main.go's %s line", p.Key, p.EnvVar, p.BootFlag)
		}
	}
}

func TestBootOnlyRows_FlagsAndEnvVarsExistInMainGo(t *testing.T) {
	mainGo := readMainGo(t)
	rows := bootOnlyFields(&application_context.MahresourcesConfig{}, false)
	if len(rows) == 0 {
		t.Fatal("no boot-only rows")
	}
	for _, r := range rows {
		if r.SummaryText == "" || r.Slug == "" {
			t.Errorf("%s: needs a SummaryText and Slug", r.Label)
		}
		for _, f := range r.Flags {
			if flagLine(mainGo, strings.TrimPrefix(f, "-")) == "" {
				t.Errorf("%s: main.go declares no flag %s", r.Label, f)
			}
		}
		for _, e := range r.EnvVars {
			if !strings.Contains(mainGo, `"`+e+`"`) {
				t.Errorf("%s: main.go never reads env var %s", r.Label, e)
			}
		}
	}
}

func TestAICardOwner_EveryAIKeyHasOneOwner(t *testing.T) {
	cards := map[string]bool{}
	for _, id := range aiCardIDs {
		cards[id] = true
	}
	count := map[string]int{}
	for k, s := range application_context.BuildSpecsExported() {
		if s.Group != application_context.GroupAI {
			continue
		}
		owner := aiCardOwner(k)
		if !cards[owner] {
			t.Errorf("%s: owner %q is not a card", k, owner)
		}
		count[owner]++
	}
	for _, id := range aiCardIDs {
		if count[id] == 0 {
			t.Errorf("card %s owns no key", id)
		}
	}
	if aiCardOwner("ai_template_privacy_mode") != "ai-models" {
		t.Error("ai_template_privacy_mode should be explained on the models card")
	}
	for _, key := range []string{"ai_plugin_provider", "ai_plugin_also_offer", "ai_plugin_allow_plain_http", "ai_plugin_custom_input",
		"ai_assistant_provider", "ai_assistant_also_offer", "ai_assistant_custom_input", "ai_assistant_all_tags", "ai_assistant_tags"} {
		if owner := aiCardOwner(key); owner != "ai-models" {
			t.Errorf("%s: owner %q, but the models card edits it", key, owner)
		}
	}
}

// The settings of plugins and the assistant are found by the words of their
// controls and by their keys.
func TestAIModelsCard_FindsThePluginAndAssistantSettings(t *testing.T) {
	var views []application_context.SettingView
	for k, s := range application_context.BuildSpecsExported() {
		views = append(views, application_context.SettingView{Key: k, Group: s.Group})
	}
	card := buildAICards(views).Models
	for _, text := range []string{"requests from plugins", "what this model can read", "also let people send to", "also over plain http",
		"assistant", "tag names", "let the assistant see the names of all tags", "tags it may always see and suggest"} {
		if !strings.Contains(card.SearchVisible, text) {
			t.Errorf("SearchVisible lacks %q", text)
		}
	}
	for _, key := range []string{"ai_plugin_provider", "ai_plugin_also_offer", "ai_plugin_allow_plain_http", "ai_plugin_openai_input",
		"ai_assistant_provider", "ai_assistant_also_offer", "ai_assistant_openai_input", "ai_assistant_all_tags", "ai_assistant_tags"} {
		if !strings.Contains(card.SearchText, key) || !strings.Contains(" "+card.Keys+" ", " "+key+" ") {
			t.Errorf("the models card does not carry %s", key)
		}
	}
	for _, d := range card.Details {
		if d.Label != "Setting keys" {
			continue
		}
		for _, key := range []string{"ai_<feature>_also_offer", "ai_plugin_allow_plain_http", "ai_assistant_all_tags", "ai_assistant_tags"} {
			if !strings.Contains(d.Text, key) {
				t.Errorf("the Setting keys line lacks %s: %q", key, d.Text)
			}
		}
	}
}

func TestAICardDetails_RangesEqualSpecBounds(t *testing.T) {
	specs := application_context.BuildSpecsExported()
	details := aiCardDetails(specs)
	want := map[string]string{
		"Max Turns":                  aiRange(specs["ai_template_max_turns"]),
		"Run deadline":               aiRange(specs["ai_template_run_deadline"]),
		"Token budget":               aiRange(specs["ai_template_run_token_budget"]),
		"Default output token limit": aiRange(specs["ai_template_openai_max_tokens"]),
		"Default call timeout":       aiRange(specs["ai_template_openai_timeout"]),
	}
	found := map[string]bool{}
	for _, items := range details {
		for _, it := range items {
			if r, ok := want[it.Label]; ok {
				found[it.Label] = true
				if !strings.Contains(it.Text, r) {
					t.Errorf("%s: %q does not state the spec range %q", it.Label, it.Text, r)
				}
			}
		}
	}
	for label := range want {
		if !found[label] {
			t.Errorf("no More detail line for %s", label)
		}
	}
	if aiRange(specs["ai_template_run_deadline"]) != "30s to 15m" {
		t.Errorf("deadline range renders as %q", aiRange(specs["ai_template_run_deadline"]))
	}
}

func TestSettingRowView_MarshalsFlat(t *testing.T) {
	v := application_context.SettingView{Key: "max_upload_size", Label: "Max upload size", Type: application_context.SettingTypeInt64, Current: int64(1 << 30)}
	row := newSettingRow(v, presentationByKey()["max_upload_size"], true)
	raw, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"key", "current", "summary", "format", "takesEffect", "zeroMeans"} {
		if _, ok := m[k]; !ok {
			t.Errorf("row JSON lacks top-level %q: %s", k, raw)
		}
	}
	if _, ok := m["SearchText"]; ok {
		t.Error("search text must not be in the row JSON")
	}
	if m["takesEffect"] != "On the next upload." {
		t.Errorf("takesEffect = %v", m["takesEffect"])
	}
}

func TestBuildSettingsSections_UnknownKeyGoesToOther(t *testing.T) {
	views := []application_context.SettingView{
		{Key: "max_upload_size", Label: "Max upload size", Group: application_context.GroupUploads},
		{Key: "brand_new_setting", Label: "Brand new", Description: "Does a thing. More text.", Group: application_context.GroupJobs},
		{Key: "ai_mrql_provider", Group: application_context.GroupAI},
	}
	secs := buildSettingsSections(views)
	if len(secs) != 2 || secs[0].ID != "uploads" || secs[1].ID != "other" {
		t.Fatalf("sections = %+v", secs)
	}
	if got := secs[1].Rows[0].SummaryText; got != "Does a thing." {
		t.Errorf("fallback summary = %q", got)
	}
}

// ws10's row.getByText(/Saved/i).first() must only ever hit a row's status
// region, so no static row copy may contain "saved".
func TestSettingPresentations_NoStaticCopySaysSaved(t *testing.T) {
	for k, s := range nonAISpecs() {
		row := newSettingRow(application_context.SettingView{Key: k, Label: s.Label, Description: s.Description, Type: s.Type}, presentationByKey()[k], true)
		for _, text := range []string{row.SummaryText, row.Description, row.TakesEffect, row.ZeroMeans, row.EmptyMeans, row.FlagLabel, row.Label} {
			if strings.Contains(strings.ToLower(text), "saved") {
				t.Errorf("%s: static copy %q contains \"saved\"", k, text)
			}
		}
	}
}

// "unlimited" is printed in the row's hint, so matching it must not count as
// a match hidden in More detail.
func TestNewSettingRow_HintWordsAreVisibleSearchText(t *testing.T) {
	v := application_context.SettingView{Key: "max_upload_size", Label: "Max upload size"}
	row := newSettingRow(v, presentationByKey()["max_upload_size"], true)
	if !strings.Contains(row.SearchVisible, "unlimited") {
		t.Errorf("SearchVisible %q lacks the zero meaning shown in the hint", row.SearchVisible)
	}
}
