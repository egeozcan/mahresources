package application_context

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mahresources/contracts"
	"mahresources/models"
	"mahresources/plugin_commands"
	"mahresources/plugin_system"
)

// Optional capabilities over a plugin's life: only an administrator's enable
// decides about one, and a refusal stays until somebody allows it.

func optionalPluginSource(version, optional, initBody string) string {
	return `plugin = { name = "opt", version = "` + version + `", api_version = 1, capabilities = {"pages"}, optional_capabilities = {` + optional + `} }
function init() ` + initBody + ` end
`
}

// placePlugin writes a plugin into the plugin directory and makes it known, as a
// restart would.
func placePlugin(t *testing.T, ctx *MahresourcesContext, dir, name, source string) {
	t.Helper()
	writeConsentTestPlugin(t, dir, name, source)
	dp, err := ctx.pluginManager.InspectPluginDir(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	if err := ctx.pluginManager.AddDiscoveredPlugin(dp); err != nil {
		t.Fatal(err)
	}
	if _, err := ctx.EnsurePluginStates(); err != nil {
		t.Fatal(err)
	}
}

// optionalPluginContext has the plugin "opt" on disk, not enabled yet.
func optionalPluginContext(t *testing.T, optional, initBody string) (*MahresourcesContext, string) {
	t.Helper()
	ctx, dir := newGitSourceTestContext(t)
	placePlugin(t, ctx, dir, "opt", optionalPluginSource("1.0.0", optional, initBody))
	return ctx, dir
}

func decide(ctx *MahresourcesContext, allowed ...string) error {
	return ctx.SetPluginEnabledWithOptions("opt", true, PluginEnableOptions{DecideOptional: true, Optional: allowed})
}

func mustDecide(t *testing.T, ctx *MahresourcesContext, allowed ...string) {
	t.Helper()
	if err := decide(ctx, allowed...); err != nil {
		t.Fatalf("deciding for %v: %v", allowed, err)
	}
}

// assertOptional checks what the running plugin was given beside its required
// "pages", and what the record says was refused.
func assertOptional(t *testing.T, ctx *MahresourcesContext, granted, refused []string) {
	t.Helper()
	var running []string
	found := false
	for _, p := range ctx.pluginManager.Plugins() {
		if p.Name == "opt" {
			found = true
			running = p.Manifest.Capabilities().Sorted()
		}
	}
	if !found {
		t.Fatal("the plugin does not run")
	}
	running = slices.DeleteFunc(running, func(c string) bool { return c == "pages" })
	if !slices.Equal(running, granted) {
		t.Errorf("runs with %v, want %v", running, granted)
	}
	if got := storedGrants(t, ctx, "opt").Refused; !slices.Equal(got, refused) {
		t.Errorf("recorded as refused %v, want %v", got, refused)
	}
}

func TestAllowAndWithdrawReloadARunningPlugin(t *testing.T) {
	ctx, _ := optionalPluginContext(t, `"kv", "agent"`, "")
	mustDecide(t, ctx)
	assertOptional(t, ctx, nil, []string{"agent", "kv"})

	mustDecide(t, ctx, "agent")
	assertOptional(t, ctx, []string{"agent"}, []string{"kv"})

	mustDecide(t, ctx, "agent", "kv")
	assertOptional(t, ctx, []string{"kv", "agent"}, nil)

	mustDecide(t, ctx, "kv")
	assertOptional(t, ctx, []string{"kv"}, []string{"agent"})
	if state, _ := ctx.GetPluginState("opt"); !state.Enabled {
		t.Error("the reload left the plugin disabled in the database")
	}
}

func TestADecisionAboutSomethingNotOptionalChangesNothing(t *testing.T) {
	ctx, _ := optionalPluginContext(t, `"kv"`, "")
	mustDecide(t, ctx, "kv")
	generation := ctx.pluginManager.Plugins()[0].Generation
	if err := decide(ctx, "kv", "db:write"); !errors.Is(err, plugin_system.ErrNotOptional) {
		t.Fatalf("allowing an undeclared capability: %v", err)
	}
	assertOptional(t, ctx, []string{"kv"}, nil)
	if ctx.pluginManager.Plugins()[0].Generation != generation {
		t.Error("a refused decision reloaded the plugin")
	}
}

func TestAPluginThatFailsWithWhatWasAllowedRunsAsBefore(t *testing.T) {
	ctx, _ := optionalPluginContext(t, `"kv"`, `if mah.kv then error("no") end`)
	mustDecide(t, ctx)
	before := consentTestState(t, ctx, "opt").GrantsJSON

	err := decide(ctx, "kv")
	if err == nil || !strings.Contains(err.Error(), "runs as before") {
		t.Fatalf("err = %v, want one that says the plugin runs as before", err)
	}
	assertOptional(t, ctx, nil, []string{"kv"})
	if got := consentTestState(t, ctx, "opt"); got.GrantsJSON != before || !got.Enabled {
		t.Fatalf("state after a failed allow: enabled %v, record %s, want %s", got.Enabled, got.GrantsJSON, before)
	}
}

func TestAPluginThatFailsWithoutWhatWasWithdrawnStaysOff(t *testing.T) {
	ctx, _ := optionalPluginContext(t, `"kv"`, `if not mah.kv then error("needs it") end`)
	mustDecide(t, ctx, "kv")

	err := decide(ctx)
	if err == nil || !strings.Contains(err.Error(), "stays off") {
		t.Fatalf("err = %v, want one that says the plugin stays off", err)
	}
	if ctx.pluginManager.IsEnabled("opt") || consentTestState(t, ctx, "opt").Enabled {
		t.Fatal("the plugin was started again")
	}
	if got := storedGrants(t, ctx, "opt"); !slices.Equal(got.Refused, []string{"kv"}) || slices.Contains(got.Capabilities, "kv") {
		t.Fatalf("the withdrawn capability was given back: %+v", got)
	}
	// An enable without a decision does not give it back either.
	if err := ctx.SetPluginEnabled("opt", true); err == nil {
		t.Fatal("the plugin started without a decision")
	}
	if got := storedGrants(t, ctx, "opt"); !slices.Equal(got.Refused, []string{"kv"}) {
		t.Fatalf("an enable without a decision changed the refusal: %+v", got)
	}
}

func TestARefusalOutlivesDisableAndEnable(t *testing.T) {
	ctx, _ := optionalPluginContext(t, `"kv", "agent"`, "")
	mustDecide(t, ctx, "kv")
	if err := ctx.SetPluginEnabled("opt", false); err != nil {
		t.Fatal(err)
	}
	if err := ctx.SetPluginEnabled("opt", true); err != nil {
		t.Fatal(err)
	}
	assertOptional(t, ctx, []string{"kv"}, []string{"agent"})
}

func TestAnEnableWithoutADecisionAllowsWhatNobodyDecidedAbout(t *testing.T) {
	ctx, _ := optionalPluginContext(t, `"agent"`, "")
	if err := ctx.SetPluginEnabled("opt", true); err != nil {
		t.Fatal(err)
	}
	assertOptional(t, ctx, []string{"agent"}, nil)
}

// Enabling a plugin that runs changes nothing, so it must record nothing: the
// record would otherwise say that the running plugin holds what it does not.
func TestEnablingARunningPluginWithoutADecisionRecordsNothing(t *testing.T) {
	ctx, _ := optionalPluginContext(t, `"kv"`, "")
	mustDecide(t, ctx)
	before := storedGrants(t, ctx, "opt")
	before.Refused = nil // nobody decided
	if err := (&pluginConsentStore{ctx: ctx}).RecordConsent("opt", before); err != nil {
		t.Fatal(err)
	}
	recorded := consentTestState(t, ctx, "opt").GrantsJSON
	if err := ctx.SetPluginEnabled("opt", true); !errors.Is(err, plugin_system.ErrAlreadyEnabled) {
		t.Fatalf("err = %v, want ErrAlreadyEnabled", err)
	}
	if got := consentTestState(t, ctx, "opt"); got.GrantsJSON != recorded || !got.Enabled {
		t.Fatalf("the record changed to %s (enabled %v)", got.GrantsJSON, got.Enabled)
	}
}

func TestAStaleDecisionLeavesTheRunningPluginAlone(t *testing.T) {
	ctx, dir := optionalPluginContext(t, `"kv"`, "")
	mustDecide(t, ctx)
	err := ctx.SetPluginEnabledWithOptions("opt", true, PluginEnableOptions{
		DecideOptional: true, Optional: []string{"kv"}, GrantsFingerprint: "of another page",
	})
	if !errors.Is(err, plugin_system.ErrPermissionsChangedSinceReview) {
		t.Fatalf("a decision made on another page's list: %v", err)
	}
	assertOptional(t, ctx, nil, []string{"kv"})

	// Files that changed under a running plugin would be loaded unreviewed.
	writeConsentTestPlugin(t, dir, "opt", optionalPluginSource("1.0.0", `"kv", "http"`, ""))
	if err := decide(ctx, "kv"); err == nil {
		t.Fatal("the reload loaded a plugin.lua nobody reviewed")
	}
	assertOptional(t, ctx, nil, []string{"kv"})
}

func TestADecisionExcludesOtherStateChanges(t *testing.T) {
	ctx, _ := optionalPluginContext(t, `"kv"`, "")
	mustDecide(t, ctx)

	done, err := ctx.pluginSources.beginDecision("opt")
	if err != nil {
		t.Fatal(err)
	}
	if err := decide(ctx, "kv"); !errors.Is(err, ErrPluginStateChangeInProgress) {
		t.Errorf("a second decision beside the first: %v", err)
	}
	if err := ctx.SetPluginEnabled("opt", false); !errors.Is(err, ErrPluginStateChangeInProgress) {
		t.Errorf("a disable beside a decision: %v", err)
	}
	done()

	done, err = ctx.pluginSources.beginStateChange("opt")
	if err != nil {
		t.Fatal(err)
	}
	if err := decide(ctx, "kv"); !errors.Is(err, ErrPluginStateChangeInProgress) {
		t.Errorf("a decision beside another state change: %v", err)
	}
	done()
	mustDecide(t, ctx, "kv")
}

// installedOptionalPlugin installs "opt" from git and enables it with the given
// decision.
func installedOptionalPlugin(t *testing.T, optional string, allowed ...string) (*MahresourcesContext, *gitPluginRepo) {
	t.Helper()
	ctx, _ := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("", optionalPluginSource("1.0.0", optional, ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	mustDecide(t, ctx, allowed...)
	return ctx, repo
}

func checkAndUpdate(t *testing.T, ctx *MahresourcesContext) error {
	t.Helper()
	if _, err := ctx.CheckPluginUpdates(context.Background(), "opt"); err != nil {
		t.Fatal(err)
	}
	preview := ctx.PluginUpdatePreview("opt")
	if preview == nil {
		t.Fatal("the update was not found")
	}
	_, err := ctx.UpdatePlugin(context.Background(), "opt", contracts.PluginUpdateOptions{})
	return err
}

func TestARefusalOutlivesAnUpdateAndItsRollback(t *testing.T) {
	ctx, repo := installedOptionalPlugin(t, `"kv", "agent"`, "kv")
	repo.publish("", optionalPluginSource("2.0.0", `"kv", "agent"`, ""))
	if err := checkAndUpdate(t, ctx); err != nil {
		t.Fatal(err)
	}
	if v := runningVersion(ctx, "opt"); v != "2.0.0" {
		t.Fatalf("running %q", v)
	}
	assertOptional(t, ctx, []string{"kv"}, []string{"agent"})

	before := consentTestState(t, ctx, "opt").GrantsJSON
	repo.publish("", optionalPluginSource("3.0.0", `"kv", "agent"`, `error("broken release")`))
	if err := checkAndUpdate(t, ctx); err == nil || !strings.Contains(err.Error(), "rolled back") {
		t.Fatalf("a broken update: %v", err)
	}
	assertOptional(t, ctx, []string{"kv"}, []string{"agent"})
	if got := consentTestState(t, ctx, "opt").GrantsJSON; got != before {
		t.Fatalf("record after the rollback %s, want %s", got, before)
	}
}

func TestAnUpdateAsksForANewOptionalCapabilityWithoutTakingIt(t *testing.T) {
	ctx, repo := installedOptionalPlugin(t, `"kv"`, "kv")
	repo.publish("", optionalPluginSource("2.0.0", `"kv", "agent"`, ""))
	if _, err := ctx.CheckPluginUpdates(context.Background(), "opt"); err != nil {
		t.Fatal(err)
	}
	preview := ctx.PluginUpdatePreview("opt")
	if preview == nil || preview.NeedsPermissions || !slices.Equal(preview.Delta.NewOptional, []string{"agent"}) {
		t.Fatalf("the review of the update: %+v", preview)
	}
	if _, err := ctx.UpdatePlugin(context.Background(), "opt", contracts.PluginUpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	assertOptional(t, ctx, []string{"kv"}, nil)
	assertUndecided := func(when string) {
		t.Helper()
		for _, c := range ctx.PluginOptionalCapabilities("opt") {
			if c.Name == "agent" && c.State != plugin_system.OptionalUndecided {
				t.Errorf("%s agent is %s, want undecided", when, c.State)
			}
		}
	}
	assertUndecided("after the update")

	repo.publish("", optionalPluginSource("3.0.0", `"kv", "agent"`, `error("broken release")`))
	if err := checkAndUpdate(t, ctx); err == nil {
		t.Fatal("the broken update went live")
	}
	assertOptional(t, ctx, []string{"kv"}, nil)
	assertUndecided("after the rollback")

	// The next enable by an administrator decides.
	if err := ctx.SetPluginEnabled("opt", false); err != nil {
		t.Fatal(err)
	}
	if err := ctx.SetPluginEnabled("opt", true); err != nil {
		t.Fatal(err)
	}
	assertOptional(t, ctx, []string{"kv", "agent"}, nil)
}

// A release that did not know optional_capabilities fingerprinted the staged
// update without it. The next check finds the same commit and has to put that
// right, or the update is refused until its author publishes another one.
func TestACheckFingerprintsAnUpdateFoundByAnOlderReleaseAgain(t *testing.T) {
	ctx, repo := installedOptionalPlugin(t, `"kv"`, "kv")
	repo.publish("", optionalPluginSource("2.0.0", `"kv", "agent"`, ""))
	if _, err := ctx.CheckPluginUpdates(context.Background(), "opt"); err != nil {
		t.Fatal(err)
	}
	if err := ctx.db.Model(&models.PluginSource{}).Where("plugin_name = ?", "opt").
		Update("candidate_grants", "as an older release computed it").Error; err != nil {
		t.Fatal(err)
	}
	if err := checkAndUpdate(t, ctx); err != nil {
		t.Fatalf("the update found by an older release: %v", err)
	}
	if v := runningVersion(ctx, "opt"); v != "2.0.0" {
		t.Fatalf("running %q", v)
	}
}

// What runs is what was granted: the code outside the loader that decides by a
// running plugin's manifest must not see a capability that was refused.
func TestARefusedDBWriteCannotImportCommandOutput(t *testing.T) {
	ctx, dir := newGitSourceTestContext(t)
	placePlugin(t, ctx, dir, "importer", `plugin = {
  name = "importer", version = "1.0", api_version = 1,
  capabilities = {"commands"}, optional_capabilities = {"db:write"},
  commands = {{ name = "download", argv = {"yt-dlp", "{{url}}"} }},
}
function init() end
`)
	actor := models.User{Username: "importer-admin", Role: models.RoleAdmin}
	if err := ctx.db.Create(&actor).Error; err != nil {
		t.Fatal(err)
	}
	const refusal = "requires commands and db:write"
	validate := func(allowed ...string) error {
		t.Helper()
		if err := ctx.SetPluginEnabledWithOptions("importer", true, PluginEnableOptions{
			ConfirmCommands: true, DecideOptional: true, Optional: allowed,
		}); err != nil {
			t.Fatal(err)
		}
		return ctx.ValidateImport(plugin_commands.ImportValidation{
			PluginName: "importer", PluginGeneration: ctx.pluginManager.Plugins()[0].Generation, ActorUserID: &actor.ID,
		})
	}
	if err := validate(); err == nil || !strings.Contains(err.Error(), refusal) {
		t.Errorf("importing with db:write refused: %v", err)
	}
	if err := validate("db:write"); err != nil && strings.Contains(err.Error(), refusal) {
		t.Errorf("importing with db:write allowed: %v", err)
	}
	if names := ctx.pluginCommandImportRetryPluginNames(); !slices.Equal(names, []string{"importer"}) {
		t.Errorf("plugins that may import: %v", names)
	}
	_ = validate()
	if names := ctx.pluginCommandImportRetryPluginNames(); len(names) != 0 {
		t.Errorf("plugins that may import after the withdrawal: %v", names)
	}
}

// The setting check of the reload comes before the plugin is stopped.
func TestADecisionThatCouldNotRestartThePluginDoesNotStopIt(t *testing.T) {
	ctx, dir := newGitSourceTestContext(t)
	placePlugin(t, ctx, dir, "opt", `plugin = { name = "opt", version = "1.0.0", api_version = 1, capabilities = {"pages"}, optional_capabilities = {"kv"},
  settings = {{ name = "key", type = "string", label = "Key", required = true }} }
function init() end
`)
	setSettings := func(raw string) {
		t.Helper()
		if err := ctx.db.Model(&models.PluginState{}).Where("plugin_name = ?", "opt").Update("settings_json", raw).Error; err != nil {
			t.Fatal(err)
		}
	}
	setSettings(`{"key":"x"}`)
	mustDecide(t, ctx)
	setSettings(`{}`)
	if err := decide(ctx, "kv"); err == nil || !strings.Contains(err.Error(), "missing required settings") {
		t.Fatalf("err = %v", err)
	}
	assertOptional(t, ctx, nil, []string{"kv"})
}
