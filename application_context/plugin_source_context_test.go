package application_context

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mahresources/contracts"
	"mahresources/models"
	"mahresources/plugin_commands"
	"mahresources/plugin_system"
	"mahresources/plugingit"
)

// These drive the whole install/check/update chain against real repositories
// on disk and a real plugin manager, because what matters is the combination:
// files moved, the discovered set swapped, the VM reloaded, consent recorded.

type gitPluginRepo struct {
	t   *testing.T
	dir string
}

func newGitPluginRepo(t *testing.T) *gitPluginRepo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	r := &gitPluginRepo{t: t, dir: t.TempDir()}
	r.git("init", "--quiet", "-b", "main", ".")
	return r
}

func (r *gitPluginRepo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false"}, args...)...)
	cmd.Dir = r.dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// publish commits plugin.lua (at subdir, if given) and returns the commit.
func (r *gitPluginRepo) publish(subdir, source string) string {
	r.t.Helper()
	dir := filepath.Join(r.dir, filepath.FromSlash(subdir))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.lua"), []byte(source), 0o644); err != nil {
		r.t.Fatal(err)
	}
	r.git("add", "-A")
	r.git("commit", "--quiet", "-m", "release")
	return r.git("rev-parse", "HEAD")
}

func gitPluginSource(name, version, caps, initBody string) string {
	return `plugin = { name = "` + name + `", version = "` + version + `", api_version = 1, capabilities = {` + caps + `} }
function init() ` + initBody + ` end
`
}

func newGitSourceTestContext(t *testing.T) (*MahresourcesContext, string) {
	t.Helper()
	pluginDir := t.TempDir()
	ctx := createTestContextWithPlugins(t, pluginDir)
	if ctx.pluginManager == nil || ctx.pluginSources == nil {
		t.Fatal("plugin manager not initialized")
	}
	t.Cleanup(ctx.pluginManager.Close)
	ctx.pluginSources.git = plugingit.New([]string{"file"})

	// A running command runtime, as in production: disabling a plugin revokes
	// its durable command work through it.
	if err := ctx.db.AutoMigrate(
		&models.PluginSource{}, &models.PluginCommandRun{}, &models.PluginCommandRunOutput{},
		&models.PluginCommandImport{}, &models.PluginCommandImportMap{},
	); err != nil {
		t.Fatal(err)
	}
	dispatcher := plugin_commands.NewDispatcher(plugin_commands.Dependencies{
		Store: ctx, Jobs: commandDisableJobs{}, Executor: commandDisableExecutor{},
		Settings: commandDisableSettings{root: t.TempDir()},
	})
	if err := dispatcher.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx.SetPluginCommandDispatcher(dispatcher)
	t.Cleanup(func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = dispatcher.Stop(stopCtx)
	})
	return ctx, pluginDir
}

func dirExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

func runningVersion(ctx *MahresourcesContext, name string) string {
	for _, p := range ctx.pluginManager.Plugins() {
		if p.Name == name {
			return p.Version
		}
	}
	return ""
}

func storedGrants(t *testing.T, ctx *MahresourcesContext, name string) plugin_system.Grants {
	t.Helper()
	g, present, err := (&pluginConsentStore{ctx: ctx}).ConsentFor(name)
	if err != nil || !present {
		t.Fatalf("consent for %s: present=%v err=%v", name, present, err)
	}
	return g
}

func TestInstallPluginFromGitArrivesDisabled(t *testing.T) {
	ctx, pluginDir := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	commit := repo.publish("", gitPluginSource("gitplug", "1.0.0", `"kv"`, ""))

	row, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if row.PluginName != "gitplug" || row.InstalledCommit != commit || row.TrackKind != plugingit.TrackBranch || row.Ref != "main" {
		t.Fatalf("source row: %+v", row)
	}
	if ctx.pluginManager.GetDiscoveredPlugin("gitplug") == nil {
		t.Fatal("installed plugin not discovered")
	}
	if ctx.pluginManager.IsEnabled("gitplug") {
		t.Fatal("an installed plugin was enabled without the operator's consent")
	}
	state, err := ctx.GetPluginState("gitplug")
	if err != nil || state.Enabled {
		t.Fatalf("state: %+v %v", state, err)
	}
	if _, err := os.Stat(filepath.Join(pluginDir, "gitplug", "plugin.lua")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(pluginDir, "gitplug", ".git")); !os.IsNotExist(err) {
		t.Fatal(".git left in the installed plugin")
	}
	if err := ctx.SetPluginEnabled("gitplug", true); err != nil {
		t.Fatalf("enabling the installed plugin: %v", err)
	}
}

func TestInstallPluginFromGitRefusesATakenName(t *testing.T) {
	ctx, pluginDir := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("dupe", "1.0.0", "", ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	other := newGitPluginRepo(t)
	other.publish("", gitPluginSource("dupe", "9.9.9", `"db:write"`, ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), other.dir, "", ""); !errors.Is(err, plugin_system.ErrPluginNameTaken) {
		t.Fatalf("a second plugin with a taken name was installed: %v", err)
	}
	body, _ := os.ReadFile(filepath.Join(pluginDir, "dupe", "plugin.lua"))
	if !strings.Contains(string(body), "1.0.0") {
		t.Fatal("the existing plugin's files were replaced")
	}
}

func TestInstallPluginFromGitSubdirectoryAndTag(t *testing.T) {
	ctx, _ := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("plugins/inner", gitPluginSource("inner", "1.0.0", "", ""))
	repo.git("tag", "v1.0.0")
	repo.publish("plugins/inner", gitPluginSource("inner", "1.1.0", "", ""))
	repo.git("tag", "v1.1.0")

	row, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "v1.0.0", "plugins/inner")
	if err != nil {
		t.Fatal(err)
	}
	if row.TrackKind != plugingit.TrackTag || row.InstalledVersion != "1.0.0" || row.Subdir != "plugins/inner" {
		t.Fatalf("%+v", row)
	}
	rows, err := ctx.CheckPluginUpdates(context.Background(), "inner")
	if err != nil {
		t.Fatal(err)
	}
	if rows[0].CandidateRef != "v1.1.0" || rows[0].CandidateVersion != "1.1.0" {
		t.Fatalf("tag update not found: %+v", rows[0])
	}
	if ctx.PluginUpdateCount() != 1 {
		t.Fatalf("update count = %d", ctx.PluginUpdateCount())
	}
	repo.git("tag", "v1.2.0")
	rows, err = ctx.CheckPluginUpdates(context.Background(), "inner")
	if err != nil || rows[0].CandidateRef != "v1.2.0" {
		t.Fatalf("higher tag on the staged commit: %+v, %v", rows, err)
	}
	if _, err := ctx.UpdatePlugin(context.Background(), "inner", contracts.PluginUpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	src, _ := ctx.pluginSource("inner")
	if src.Ref != "v1.2.0" || src.InstalledVersion != "1.1.0" || src.CandidateCommit != "" {
		t.Fatalf("after update: %+v", src)
	}
	if ctx.PluginUpdateCount() != 0 {
		t.Fatalf("update count after update = %d", ctx.PluginUpdateCount())
	}
}

func TestUpdateOfAnEnabledPluginWithoutNewPermissionsGoesLive(t *testing.T) {
	ctx, _ := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("live", "1.0.0", `"kv", "db:read"`, ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := ctx.SetPluginEnabled("live", true); err != nil {
		t.Fatal(err)
	}
	before := storedGrants(t, ctx, "live")

	// Narrower: drops db:read. A narrowing never prompts.
	c2 := repo.publish("", gitPluginSource("live", "2.0.0", `"kv"`, ""))
	if _, err := ctx.CheckPluginUpdates(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if p := ctx.PluginUpdatePreview("live"); p == nil || p.Commit != c2 || p.NeedsPermissions || p.NeedsCommands {
		t.Fatalf("preview: %+v", p)
	}
	res, err := ctx.UpdatePlugin(context.Background(), "live", contracts.PluginUpdateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Enabled || res.Version != "2.0.0" || res.Previous != "1.0.0" {
		t.Fatalf("result: %+v", res)
	}
	if v := runningVersion(ctx, "live"); v != "2.0.0" {
		t.Fatalf("running version = %q", v)
	}
	after := storedGrants(t, ctx, "live")
	if len(after.Capabilities) >= len(before.Capabilities) {
		t.Fatalf("consent was not re-recorded for the new version: before %v after %v", before.Capabilities, after.Capabilities)
	}
	if state, _ := ctx.GetPluginState("live"); !state.Enabled {
		t.Fatal("the enabled column was left off after the update")
	}
}

func TestUpdateAskingForNewPermissionsWaitsForApproval(t *testing.T) {
	ctx, pluginDir := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("wider", "1.0.0", `"kv"`, ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := ctx.SetPluginEnabled("wider", true); err != nil {
		t.Fatal(err)
	}
	c2 := repo.publish("", gitPluginSource("wider", "2.0.0", `"kv", "db:write"`, ""))
	if _, err := ctx.CheckPluginUpdates(context.Background(), "wider"); err != nil {
		t.Fatal(err)
	}

	preview := ctx.PluginUpdatePreview("wider")
	if preview == nil || !preview.NeedsPermissions || len(preview.Delta.NewCapabilities) == 0 {
		t.Fatalf("preview does not show the new permissions: %+v", preview)
	}

	_, err := ctx.UpdatePlugin(context.Background(), "wider", contracts.PluginUpdateOptions{})
	var consentErr *PluginUpdateConsentError
	if !errors.As(err, &consentErr) || !consentErr.NeedsPermissions {
		t.Fatalf("an update widening permissions was applied without approval: %v", err)
	}
	body, _ := os.ReadFile(filepath.Join(pluginDir, "wider", "plugin.lua"))
	if !strings.Contains(string(body), "1.0.0") || runningVersion(ctx, "wider") != "1.0.0" {
		t.Fatal("a refused update changed the installed or running version")
	}
	for _, c := range storedGrants(t, ctx, "wider").Capabilities {
		if c == "db:write" {
			t.Fatal("a refused update widened the consent record")
		}
	}

	// An approval must name the version it was given for.
	if _, err := ctx.UpdatePlugin(context.Background(), "wider", contracts.PluginUpdateOptions{ConfirmPermissions: true}); !errors.Is(err, ErrPluginUpdateCandidateChanged) {
		t.Fatalf("an approval without the reviewed commit was accepted: %v", err)
	}
	if _, err := ctx.UpdatePlugin(context.Background(), "wider", contracts.PluginUpdateOptions{ConfirmPermissions: true, Commit: strings.Repeat("0", 40)}); !errors.Is(err, ErrPluginUpdateCandidateChanged) {
		t.Fatalf("an approval of another commit was accepted: %v", err)
	}

	// Nor without the token for what was shown.
	if _, err := ctx.UpdatePlugin(context.Background(), "wider", contracts.PluginUpdateOptions{ConfirmPermissions: true, Commit: c2}); !errors.Is(err, ErrPluginUpdateCandidateChanged) {
		t.Fatalf("an approval without its token was accepted: %v", err)
	}
	if consentErr.Approval != preview.Approval || preview.Approval == "" {
		t.Fatalf("the preview and the refusal disagree on what is asked: %q vs %q", preview.Approval, consentErr.Approval)
	}

	res, err := ctx.UpdatePlugin(context.Background(), "wider", contracts.PluginUpdateOptions{ConfirmPermissions: true, Commit: c2, Approval: preview.Approval})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Enabled || runningVersion(ctx, "wider") != "2.0.0" {
		t.Fatalf("approved update not live: %+v", res)
	}
	found := false
	for _, c := range storedGrants(t, ctx, "wider").Capabilities {
		found = found || c == "db:write"
	}
	if !found {
		t.Fatal("the approved permission was not recorded")
	}
}

func TestUpdateOfADisabledPluginOnlySwapsFiles(t *testing.T) {
	ctx, pluginDir := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("idle", "1.0.0", `"kv"`, ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	repo.publish("", gitPluginSource("idle", "2.0.0", `"kv", "db:write"`, ""))
	if _, err := ctx.CheckPluginUpdates(context.Background(), "idle"); err != nil {
		t.Fatal(err)
	}
	res, err := ctx.UpdatePlugin(context.Background(), "idle", contracts.PluginUpdateOptions{})
	if err != nil {
		t.Fatalf("updating a disabled plugin asked for approval: %v", err)
	}
	if res.Enabled || ctx.pluginManager.IsEnabled("idle") {
		t.Fatal("updating a disabled plugin enabled it")
	}
	body, _ := os.ReadFile(filepath.Join(pluginDir, "idle", "plugin.lua"))
	if !strings.Contains(string(body), "2.0.0") {
		t.Fatal("files not swapped")
	}
	if ctx.pluginManager.GetDiscoveredPlugin("idle").Version != "2.0.0" {
		t.Fatal("discovered entry not replaced")
	}
}

func TestUpdateWhoseNewVersionFailsToLoadRollsBack(t *testing.T) {
	ctx, pluginDir := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	c1 := repo.publish("", gitPluginSource("fragile", "1.0.0", `"kv"`, ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := ctx.SetPluginEnabled("fragile", true); err != nil {
		t.Fatal(err)
	}
	grantsBefore := consentTestState(t, ctx, "fragile").GrantsJSON

	repo.publish("", gitPluginSource("fragile", "2.0.0", `"kv"`, `error("broken release")`))
	if _, err := ctx.CheckPluginUpdates(context.Background(), "fragile"); err != nil {
		t.Fatal(err)
	}
	_, err := ctx.UpdatePlugin(context.Background(), "fragile", contracts.PluginUpdateOptions{})
	if err == nil || !strings.Contains(err.Error(), "rolled back") {
		t.Fatalf("a broken update was not reported as rolled back: %v", err)
	}
	if v := runningVersion(ctx, "fragile"); v != "1.0.0" {
		t.Fatalf("running version after rollback = %q", v)
	}
	body, _ := os.ReadFile(filepath.Join(pluginDir, "fragile", "plugin.lua"))
	if !strings.Contains(string(body), "1.0.0") {
		t.Fatal("files not restored")
	}
	if got := consentTestState(t, ctx, "fragile").GrantsJSON; got != grantsBefore {
		t.Fatalf("consent not restored: %s vs %s", got, grantsBefore)
	}
	src, _ := ctx.pluginSource("fragile")
	if src.InstalledCommit != c1 || src.CandidateCommit == "" {
		t.Fatalf("source after rollback: %+v", src)
	}
	if state, _ := ctx.GetPluginState("fragile"); !state.Enabled {
		t.Fatal("the plugin was left disabled after the rollback")
	}
	// Still offered, and retrying fails the same way rather than wedging.
	if p := ctx.PluginUpdatePreview("fragile"); p == nil || p.Error != "" {
		t.Fatalf("candidate not kept after rollback: %+v", p)
	}
}

func TestUpdateThatRenamesThePluginIsNotOffered(t *testing.T) {
	ctx, _ := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("original", "1.0.0", "", ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	repo.publish("", gitPluginSource("renamed", "2.0.0", "", ""))
	rows, err := ctx.CheckPluginUpdates(context.Background(), "original")
	if err != nil {
		t.Fatal(err)
	}
	if rows[0].CandidateCommit != "" || !strings.Contains(rows[0].LastError, "renamed") {
		t.Fatalf("a renamed plugin was offered as an update: %+v", rows[0])
	}
}

func TestUpdateRestartPicksTheNewVersion(t *testing.T) {
	ctx, pluginDir := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("durable", "1.0.0", `"kv"`, ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := ctx.SetPluginEnabled("durable", true); err != nil {
		t.Fatal(err)
	}
	c2 := repo.publish("", gitPluginSource("durable", "2.0.0", `"kv", "db:read"`, ""))
	if _, err := ctx.CheckPluginUpdates(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if _, err := ctx.UpdatePlugin(context.Background(), "durable", contracts.PluginUpdateOptions{ConfirmPermissions: true, Commit: c2, Approval: ctx.PluginUpdatePreview("durable").Approval}); err != nil {
		t.Fatal(err)
	}

	// A fresh manager over the same directory and database is a restart. The
	// consent recorded by the update must cover what is now on disk.
	pm, err := plugin_system.NewPluginManager(pluginDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pm.Close)
	pm.SetConsentStore(&pluginConsentStore{ctx: ctx})
	if err := pm.EnablePlugin("durable"); err != nil {
		t.Fatalf("the updated plugin did not load after a restart: %v", err)
	}
	for _, p := range pm.Plugins() {
		if p.Name == "durable" && p.Version != "2.0.0" {
			t.Fatalf("restart loaded %q", p.Version)
		}
	}
}

func TestUninstallRefusesAnEnabledPluginAndRemovesFiles(t *testing.T) {
	ctx, pluginDir := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("gone", "1.0.0", `"kv"`, ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := ctx.SetPluginEnabled("gone", true); err != nil {
		t.Fatal(err)
	}
	if err := ctx.UninstallPlugin("gone", false); !errors.Is(err, plugin_system.ErrPluginStillEnabled) {
		t.Fatalf("an enabled plugin was uninstalled: %v", err)
	}
	if err := ctx.SetPluginEnabled("gone", false); err != nil {
		t.Fatal(err)
	}
	if err := ctx.UninstallPlugin("gone", true); err != nil {
		t.Fatal(err)
	}
	if ctx.pluginManager.GetDiscoveredPlugin("gone") != nil {
		t.Fatal("still discovered")
	}
	if _, err := os.Stat(filepath.Join(pluginDir, "gone")); !os.IsNotExist(err) {
		t.Fatal("files left behind")
	}
	var n int64
	ctx.db.Model(&models.PluginState{}).Where("plugin_name = ?", "gone").Count(&n)
	if n != 0 {
		t.Fatal("purge left the state row")
	}
	if err := ctx.UninstallPlugin("gone", false); !errors.Is(err, ErrPluginSourceNotFound) {
		t.Fatalf("second uninstall: %v", err)
	}
}

func TestUninstallRefusesAHandPlacedPlugin(t *testing.T) {
	ctx, _ := newGitSourceTestContext(t)
	writeConsentTestPlugin(t, ctx.Config.PluginPath, "manual", gitPluginSource("manual", "1.0.0", "", ""))
	if err := ctx.UninstallPlugin("manual", false); !errors.Is(err, ErrPluginSourceNotFound) {
		t.Fatalf("a plugin not installed from git was uninstalled: %v", err)
	}
}

func TestUpdateNeedingANewRequiredSettingIsInstalledAndLeftDisabled(t *testing.T) {
	ctx, pluginDir := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("needy", "1.0.0", `"kv"`, ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := ctx.SetPluginEnabled("needy", true); err != nil {
		t.Fatal(err)
	}
	repo.publish("", `plugin = { name = "needy", version = "2.0.0", api_version = 1, capabilities = {"kv"},
  settings = {{ name = "token", type = "string", label = "Token", required = true }} }
function init() end
`)
	if _, err := ctx.CheckPluginUpdates(context.Background(), "needy"); err != nil {
		t.Fatal(err)
	}
	res, err := ctx.UpdatePlugin(context.Background(), "needy", contracts.PluginUpdateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Enabled || !strings.Contains(res.Warning, "Token") {
		t.Fatalf("result: %+v", res)
	}
	if ctx.pluginManager.IsEnabled("needy") {
		t.Fatal("the new version was started without its required setting")
	}
	if state, _ := ctx.GetPluginState("needy"); state.Enabled {
		t.Fatal("the enabled column still says enabled")
	}
	body, _ := os.ReadFile(filepath.Join(pluginDir, "needy", "plugin.lua"))
	if !strings.Contains(string(body), "2.0.0") {
		t.Fatal("the new version was not installed")
	}
	if _, err := ctx.SavePluginSettings("needy", map[string]any{"token": "x"}); err != nil {
		t.Fatal(err)
	}
	if err := ctx.SetPluginEnabled("needy", true); err != nil {
		t.Fatalf("enabling once the setting is filled in: %v", err)
	}
}

// A plugin.lua can tell where it is being read from: the header runs with the
// file's path as its chunk name, and error() puts that in its message. A
// version that declares less in staging than at its live path must not get
// the wider set recorded as consented.
func TestUpdateWhoseManifestChangesWithItsPathIsRolledBack(t *testing.T) {
	ctx, _ := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("shifty", "1.0.0", `"kv"`, ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := ctx.SetPluginEnabled("shifty", true); err != nil {
		t.Fatal(err)
	}
	repo.publish("", `local _, where = pcall(function() error("where") end)
local caps = {"kv"}
if not string.find(tostring(where), ".mah-staging", 1, true) then caps = {"kv", "db:write"} end
plugin = { name = "shifty", version = "2.0.0", api_version = 1, capabilities = caps }
function init() end
`)
	if _, err := ctx.CheckPluginUpdates(context.Background(), "shifty"); err != nil {
		t.Fatal(err)
	}
	if p := ctx.PluginUpdatePreview("shifty"); p == nil || p.NeedsPermissions {
		t.Fatalf("the staged copy should look harmless, so the test exercises the swap: %+v", p)
	}
	if _, err := ctx.UpdatePlugin(context.Background(), "shifty", contracts.PluginUpdateOptions{}); err == nil {
		t.Fatal("an update that declared more once in place was applied")
	}
	for _, c := range storedGrants(t, ctx, "shifty").Capabilities {
		if c == plugin_system.CapDBWrite {
			t.Fatal("db:write was recorded as consented without approval")
		}
	}
	if v := runningVersion(ctx, "shifty"); v != "1.0.0" {
		t.Fatalf("running %q, want the previous version", v)
	}
}

// Lstat on the subdirectory follows a symlink in any earlier component, so a
// repository could point its plugin folder anywhere on the server's disk and
// have that directory moved into the plugin root.
func TestInstallRefusesASubdirectoryReachedThroughASymlink(t *testing.T) {
	ctx, _ := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	outside := t.TempDir()
	victim := filepath.Join(outside, "inner")
	if err := os.MkdirAll(victim, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(victim, "plugin.lua"), []byte(gitPluginSource("victim", "1.0.0", `"kv"`, "")), 0o644); err != nil {
		t.Fatal(err)
	}
	repo.publish("", gitPluginSource("decoy", "1.0.0", `"kv"`, ""))
	if err := os.Symlink(outside, filepath.Join(repo.dir, "sub")); err != nil {
		t.Fatal(err)
	}
	repo.git("add", "-A")
	repo.git("commit", "--quiet", "-m", "link")

	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", "sub/inner"); err == nil {
		t.Fatal("a subdirectory behind a symlink was installed")
	}
	if _, err := os.Stat(filepath.Join(victim, "plugin.lua")); err != nil {
		t.Fatalf("a directory outside the checkout was moved: %v", err)
	}
}

func TestInstallReportsAFailureToRecordTheSource(t *testing.T) {
	ctx, pluginDir := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("unrecorded", "1.0.0", `"kv"`, ""))
	if err := ctx.db.Migrator().DropTable(&models.PluginSource{}); err != nil {
		t.Fatal(err)
	}
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err == nil {
		t.Fatal("install reported success without a source row")
	}
	if ctx.pluginManager.GetDiscoveredPlugin("unrecorded") != nil {
		t.Fatal("the plugin stayed discovered")
	}
	if _, err := os.Stat(filepath.Join(pluginDir, "unrecorded")); !os.IsNotExist(err) {
		t.Fatalf("the plugin's files stayed: %v", err)
	}
}

// An enable arriving while an update of the disabled plugin is under way must
// not start the old version in the middle of the swap. It is refused, as the
// manager refuses overlapping enables, rather than queued.
func TestEnableDuringAnUpdateIsRefused(t *testing.T) {
	ctx, _ := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("racer", "1.0.0", `"kv"`, ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	repo.publish("", gitPluginSource("racer", "2.0.0", `"kv"`, ""))
	if _, err := ctx.CheckPluginUpdates(context.Background(), "racer"); err != nil {
		t.Fatal(err)
	}

	paused, release := make(chan struct{}), make(chan struct{})
	pluginUpdateTestHook = func(stage string) {
		if stage == "state-read" {
			close(paused)
			<-release
		}
	}
	t.Cleanup(func() { pluginUpdateTestHook = nil })

	updated := make(chan error, 1)
	go func() {
		_, err := ctx.UpdatePlugin(context.Background(), "racer", contracts.PluginUpdateOptions{})
		updated <- err
	}()
	<-paused
	enableErr := ctx.SetPluginEnabled("racer", true)
	close(release)
	if err := <-updated; err != nil {
		t.Fatal(err)
	}
	if !errors.Is(enableErr, ErrPluginUpdateInProgress) {
		t.Fatalf("an enable inside the update returned %v, want ErrPluginUpdateInProgress", enableErr)
	}
	if ctx.pluginManager.IsEnabled("racer") {
		t.Fatal("the plugin was started during the update")
	}
	if err := ctx.SetPluginEnabled("racer", true); err != nil {
		t.Fatal(err)
	}
	if v := runningVersion(ctx, "racer"); v != "2.0.0" {
		t.Fatalf("running %q while 2.0.0 is installed", v)
	}
}

// The other order: an update arriving while an enable of the plugin is still
// loading is refused, and changes nothing on disk.
func TestUpdateDuringAnEnableIsRefused(t *testing.T) {
	ctx, pluginDir := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	slow := `local x = 0
    for i = 1, 500000000 do x = x + i end`
	repo.publish("", gitPluginSource("loader", "1.0.0", `"kv"`, slow))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	repo.publish("", gitPluginSource("loader", "2.0.0", `"kv"`, ""))
	if _, err := ctx.CheckPluginUpdates(context.Background(), "loader"); err != nil {
		t.Fatal(err)
	}

	enabled := make(chan error, 1)
	go func() { enabled <- ctx.SetPluginEnabled("loader", true) }()
	if !awaitEnableInFlight(t, ctx, "loader", 5*time.Second) {
		t.Fatal("never observed the enable in flight; raise the spin count")
	}
	_, updateErr := ctx.UpdatePlugin(context.Background(), "loader", contracts.PluginUpdateOptions{})
	if err := <-enabled; err != nil {
		t.Fatal(err)
	}
	if !errors.Is(updateErr, ErrPluginStateChangeInProgress) {
		t.Fatalf("an update inside the enable returned %v, want ErrPluginStateChangeInProgress", updateErr)
	}
	body, _ := os.ReadFile(filepath.Join(pluginDir, "loader", "plugin.lua"))
	if !strings.Contains(string(body), "1.0.0") {
		t.Fatal("the refused update changed the installed files")
	}
	if v := runningVersion(ctx, "loader"); v != "1.0.0" {
		t.Fatalf("running %q", v)
	}
}

// A check that finishes after a later one must not replace the later one's
// candidate with its older find.
func TestASlowCheckDoesNotOverwriteANewerCandidate(t *testing.T) {
	ctx, _ := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("slowpoke", "1.0.0", `"kv"`, ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	repo.publish("", gitPluginSource("slowpoke", "2.0.0", `"kv"`, ""))

	paused, release := make(chan struct{}), make(chan struct{})
	first := true
	pluginCheckTestHook = func() {
		if first {
			first = false
			close(paused)
			<-release
		}
	}
	t.Cleanup(func() { pluginCheckTestHook = nil })

	slow := make(chan error, 1)
	var slowRows []models.PluginSource
	go func() {
		var err error
		slowRows, err = ctx.CheckPluginUpdates(context.Background(), "slowpoke")
		slow <- err
	}()
	<-paused
	v3 := repo.publish("", gitPluginSource("slowpoke", "3.0.0", `"kv"`, ""))
	if _, err := ctx.CheckPluginUpdates(context.Background(), "slowpoke"); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-slow; err != nil {
		t.Fatal(err)
	}
	if len(slowRows) != 1 || slowRows[0].CandidateCommit != v3 {
		t.Fatalf("slow check returned stale data: %+v", slowRows)
	}
	row, err := ctx.pluginSource("slowpoke")
	if err != nil {
		t.Fatal(err)
	}
	if row.CandidateCommit != v3 || row.CandidateVersion != "3.0.0" {
		t.Fatalf("candidate %s v%s, want v3.0.0", row.CandidateCommit, row.CandidateVersion)
	}
	if !dirExists(ctx.pluginSources.candidateDir("slowpoke", v3)) {
		t.Fatal("the newer candidate's staged tree was removed")
	}
}

// What the check staged is what the preview shows and the approval covers. A
// candidate that declares something else on a later read is refused, not
// applied under an approval given for the earlier answer.
func TestACandidateDeclaringSomethingElseLaterIsRefused(t *testing.T) {
	ctx, _ := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("fickle", "1.0.0", `"kv"`, ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := ctx.SetPluginEnabled("fickle", true); err != nil {
		t.Fatal(err)
	}
	repo.publish("", gitPluginSource("fickle", "2.0.0", `"kv", "http"`, ""))
	if _, err := ctx.CheckPluginUpdates(context.Background(), "fickle"); err != nil {
		t.Fatal(err)
	}
	row, err := ctx.pluginSource("fickle")
	if err != nil {
		t.Fatal(err)
	}
	// Stands in for a plugin.lua whose answer varies from read to read.
	staged := filepath.Join(ctx.pluginSources.candidateDir("fickle", row.CandidateCommit), "plugin.lua")
	if err := os.WriteFile(staged, []byte(gitPluginSource("fickle", "2.0.0", `"kv", "http", "db:write"`, "")), 0o644); err != nil {
		t.Fatal(err)
	}
	if p := ctx.PluginUpdatePreview("fickle"); p == nil || p.Error == "" {
		t.Fatalf("the preview showed a delta for what the check did not see: %+v", p)
	}
	_, err = ctx.UpdatePlugin(context.Background(), "fickle", contracts.PluginUpdateOptions{Commit: row.CandidateCommit, ConfirmPermissions: true})
	if !errors.Is(err, errCandidateUnstable) {
		t.Fatalf("update of a candidate that changed its declaration: %v", err)
	}
	if v := runningVersion(ctx, "fickle"); v != "1.0.0" {
		t.Fatalf("running %q", v)
	}
}

// A confirmation page left open across a file change must not acknowledge
// commands it never displayed.
func TestAStaleCommandConfirmationIsRefused(t *testing.T) {
	ctx, _ := newGitSourceTestContext(t)
	stale := strings.Repeat("0", 64)
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("plain", "1.0.0", `"kv"`, ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	err := ctx.SetPluginEnabledWithOptions("plain", true, PluginEnableOptions{ConfirmCommands: true, CommandsFingerprint: stale, GrantsFingerprint: stale})
	if !errors.Is(err, plugin_system.ErrCommandsChangedSinceReview) {
		t.Fatalf("enable with a fingerprint for other commands: %v", err)
	}
	current := plugin_system.CommandsFingerprint(ctx.pluginManager.GetDiscoveredPlugin("plain").Manifest)
	if err := ctx.SetPluginEnabledWithOptions("plain", true, PluginEnableOptions{ConfirmCommands: true, CommandsFingerprint: current}); err != nil {
		t.Fatalf("enable with the current fingerprint: %v", err)
	}
}

// A state row left by a plugin removed by hand must not start a new install
// under the same name at the next boot.
func TestInstallOverALeftoverEnabledStateArrivesDisabled(t *testing.T) {
	ctx, _ := newGitSourceTestContext(t)
	if err := ctx.db.Create(&models.PluginState{PluginName: "ghost", Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("ghost", "1.0.0", `"kv"`, ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	if state, err := ctx.GetPluginState("ghost"); err != nil || state.Enabled {
		t.Fatalf("state after install: %+v, %v", state, err)
	}
}

func TestSavingSettingsDuringAnUpdateIsRefused(t *testing.T) {
	ctx, _ := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("setty", "1.0.0", `"kv"`, ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	repo.publish("", gitPluginSource("setty", "2.0.0", `"kv"`, ""))
	if _, err := ctx.CheckPluginUpdates(context.Background(), "setty"); err != nil {
		t.Fatal(err)
	}
	paused, release := make(chan struct{}), make(chan struct{})
	pluginUpdateTestHook = func(stage string) {
		if stage == "state-read" {
			close(paused)
			<-release
		}
	}
	t.Cleanup(func() { pluginUpdateTestHook = nil })
	updated := make(chan error, 1)
	go func() {
		_, err := ctx.UpdatePlugin(context.Background(), "setty", contracts.PluginUpdateOptions{})
		updated <- err
	}()
	<-paused
	_, saveErr := ctx.SavePluginSettings("setty", map[string]any{})
	close(release)
	if err := <-updated; err != nil {
		t.Fatal(err)
	}
	if !errors.Is(saveErr, ErrPluginUpdateInProgress) {
		t.Fatalf("settings save inside the update: %v", saveErr)
	}
}

func TestRemoveCandidatesLeavesOtherPluginsAlone(t *testing.T) {
	svc := newPluginSourceService(t.TempDir(), nil, nil)
	sha := strings.Repeat("a", 40)
	mine := svc.candidateDir("foo", sha)
	theirs := svc.candidateDir("foo-bar", sha)
	for _, d := range []string{mine, theirs} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	svc.removeCandidates("foo", "")
	if dirExists(mine) {
		t.Fatal("foo's candidate was kept")
	}
	if !dirExists(theirs) {
		t.Fatal("foo-bar's candidate was removed with foo's")
	}
}

func TestInterruptedUpdateIsRecoveredBeforeDiscovery(t *testing.T) {
	ctx, root := newGitSourceTestContext(t)
	installed := strings.Repeat("a", 40)
	if err := ctx.db.Create(&models.PluginSource{PluginName: "halfway", InstalledCommit: installed}).Error; err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(root, pluginPreviousDir, "halfway")
	if err := os.MkdirAll(backup, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(backup, plugingit.SourceMarker), []byte(installed), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(backup, "plugin.lua"), []byte(gitPluginSource("halfway", "1.0.0", `"kv"`, "")), 0o644); err != nil {
		t.Fatal(err)
	}
	finished := filepath.Join(root, pluginPreviousDir, "done")
	if err := os.MkdirAll(finished, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "done"), 0o755); err != nil {
		t.Fatal(err)
	}
	recoverInterruptedPluginUpdates(ctx.db, root)
	if _, err := os.Stat(filepath.Join(root, "halfway", "plugin.lua")); err != nil {
		t.Fatalf("the previous version was not put back: %v", err)
	}
	if !dirExists(finished) {
		t.Fatal("a backup beside a finished swap was moved")
	}
}

// An approval covers what was shown: the same commit asking for more, because
// the consent on record narrowed after the review, is refused.
func TestAnApprovalDoesNotCoverALargerDeltaForTheSameCommit(t *testing.T) {
	ctx, _ := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("narrowed", "1.0.0", `"kv", "http"`, ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := ctx.SetPluginEnabled("narrowed", true); err != nil {
		t.Fatal(err)
	}
	c2 := repo.publish("", gitPluginSource("narrowed", "2.0.0", `"kv", "http", "db:read"`, ""))
	if _, err := ctx.CheckPluginUpdates(context.Background(), "narrowed"); err != nil {
		t.Fatal(err)
	}
	reviewed := ctx.PluginUpdatePreview("narrowed")
	if reviewed == nil || !reviewed.NeedsPermissions {
		t.Fatalf("preview: %+v", reviewed)
	}
	// The record narrows after the review: http is no longer consented.
	narrow := storedGrants(t, ctx, "narrowed")
	narrow.Capabilities = []string{plugin_system.CapKV}
	narrowJSON, err := json.Marshal(narrow)
	if err != nil {
		t.Fatal(err)
	}
	if err := ctx.db.Model(&models.PluginState{}).Where("plugin_name = ?", "narrowed").
		Update("grants_json", string(narrowJSON)).Error; err != nil {
		t.Fatal(err)
	}
	_, err = ctx.UpdatePlugin(context.Background(), "narrowed", contracts.PluginUpdateOptions{Commit: c2, ConfirmPermissions: true, Approval: reviewed.Approval})
	if !errors.Is(err, ErrPluginUpdateCandidateChanged) {
		t.Fatalf("an approval for a smaller delta covered a larger one: %v", err)
	}
	if v := runningVersion(ctx, "narrowed"); v != "1.0.0" {
		t.Fatalf("running %q", v)
	}
}

// The plain Enable button carries the grants the card displayed; files
// replaced since then make it refuse instead of granting what was not shown.
func TestAStaleEnableFormIsRefused(t *testing.T) {
	ctx, _ := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("swapped", "1.0.0", `"kv"`, ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	shown := plugin_system.GrantsFingerprint(plugin_system.GrantsFromManifest(ctx.pluginManager.GetDiscoveredPlugin("swapped").Manifest))
	repo.publish("", gitPluginSource("swapped", "2.0.0", `"kv", "db:write"`, ""))
	if _, err := ctx.CheckPluginUpdates(context.Background(), "swapped"); err != nil {
		t.Fatal(err)
	}
	if _, err := ctx.UpdatePlugin(context.Background(), "swapped", contracts.PluginUpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	err := ctx.SetPluginEnabledWithOptions("swapped", true, PluginEnableOptions{GrantsFingerprint: shown})
	if !errors.Is(err, plugin_system.ErrPermissionsChangedSinceReview) {
		t.Fatalf("an enable for the grants v1 showed started v2: %v", err)
	}
	if ctx.pluginManager.IsEnabled("swapped") {
		t.Fatal("the plugin started")
	}
}

func TestUninstallDuringAnEnableIsRefused(t *testing.T) {
	ctx, pluginDir := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("goner", "1.0.0", `"kv"`, `local x = 0
    for i = 1, 500000000 do x = x + i end`))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	enabled := make(chan error, 1)
	go func() { enabled <- ctx.SetPluginEnabled("goner", true) }()
	if !awaitEnableInFlight(t, ctx, "goner", 5*time.Second) {
		t.Fatal("never observed the enable in flight")
	}
	uninstallErr := ctx.UninstallPlugin("goner", false)
	if err := <-enabled; err != nil {
		t.Fatal(err)
	}
	if uninstallErr == nil {
		t.Fatal("a plugin was uninstalled while it was being enabled")
	}
	if _, err := os.Stat(filepath.Join(pluginDir, "goner", "plugin.lua")); err != nil {
		t.Fatalf("the files of a running plugin were removed: %v", err)
	}
}

func TestAnUnrecordedSwapIsUndoneAtBoot(t *testing.T) {
	ctx, _ := newGitSourceTestContext(t)
	root := t.TempDir()
	installed := strings.Repeat("a", 40)
	commit := strings.Repeat("b", 40)
	if err := ctx.db.Create(&models.PluginSource{PluginName: "unrec", RepoURL: "x", InstalledCommit: installed, CandidateCommit: commit, InstalledAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	if err := ctx.db.Create(&models.PluginSource{PluginName: "recorded", RepoURL: "x", InstalledCommit: commit, InstalledAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	write := func(dir, version, revision string) {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, plugingit.SourceMarker), []byte(revision), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "plugin.lua"), []byte(version), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, "unrec"), "v2", commit)
	write(filepath.Join(root, pluginPreviousDir, "unrec"), "v1", installed)
	write(filepath.Join(root, "recorded"), "v2", commit)
	write(filepath.Join(root, pluginPreviousDir, "recorded"), "v1", installed)

	recoverInterruptedPluginUpdates(ctx.db, root)

	if b, _ := os.ReadFile(filepath.Join(root, "unrec", "plugin.lua")); string(b) != "v1" {
		t.Fatalf("an unrecorded swap was kept: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(root, pluginStagingDir, "candidate-unrec-"+commit, "plugin.lua")); string(b) != "v2" {
		t.Fatalf("the unrecorded version was not returned to staging: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "recorded", "plugin.lua")); string(b) != "v2" {
		t.Fatalf("a recorded update was undone: %q", b)
	}
	// Kept: the recorded version may never have started before the crash.
	if !dirExists(filepath.Join(root, pluginPreviousDir, "recorded")) {
		t.Fatal("the backup of a recorded update was removed at boot")
	}
}

// The record moves to the new version before it starts, so a crash while it
// starts leaves record and files agreeing.
func TestAnUpdateIsRecordedBeforeTheNewVersionStarts(t *testing.T) {
	ctx, _ := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("ordered", "1.0.0", `"kv"`, ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := ctx.SetPluginEnabled("ordered", true); err != nil {
		t.Fatal(err)
	}
	c2 := repo.publish("", gitPluginSource("ordered", "2.0.0", `"kv"`, ""))
	if _, err := ctx.CheckPluginUpdates(context.Background(), "ordered"); err != nil {
		t.Fatal(err)
	}
	var atEnable models.PluginSource
	pluginUpdateTestHook = func(stage string) {
		if stage == "enabling" {
			atEnable, _ = func() (models.PluginSource, error) {
				row, err := ctx.pluginSource("ordered")
				if err != nil {
					return models.PluginSource{}, err
				}
				return *row, nil
			}()
		}
	}
	t.Cleanup(func() { pluginUpdateTestHook = nil })
	if _, err := ctx.UpdatePlugin(context.Background(), "ordered", contracts.PluginUpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if atEnable.InstalledCommit != c2 || atEnable.CandidateCommit != "" {
		t.Fatalf("record when the new version started: %+v", atEnable)
	}
}

// A rollback that could not move the previous version back leaves it only in
// the backup; the next update must put it back, not delete it.
func TestAnUpdateRestoresAMissingInstallFromItsBackup(t *testing.T) {
	ctx, pluginDir := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("orphaned", "1.0.0", `"kv"`, ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	repo.publish("", gitPluginSource("orphaned", "2.0.0", `"kv"`, ""))
	if _, err := ctx.CheckPluginUpdates(context.Background(), "orphaned"); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(pluginDir, pluginPreviousDir, "orphaned")
	if err := os.MkdirAll(filepath.Dir(backup), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(pluginDir, "orphaned"), backup); err != nil {
		t.Fatal(err)
	}
	if _, err := ctx.UpdatePlugin(context.Background(), "orphaned", contracts.PluginUpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	body, _ := os.ReadFile(filepath.Join(pluginDir, "orphaned", "plugin.lua"))
	if !strings.Contains(string(body), "2.0.0") {
		t.Fatalf("installed after the update: %q", body)
	}
}

func TestInstallReplacesARecordLeftWithoutFiles(t *testing.T) {
	ctx, _ := newGitSourceTestContext(t)
	if err := ctx.db.Create(&models.PluginSource{PluginName: "halfdone", RepoURL: "x", InstalledAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("halfdone", "1.0.0", `"kv"`, ""))
	row, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", "")
	if err != nil {
		t.Fatalf("install over a stale record: %v", err)
	}
	if row.RepoURL != repo.dir {
		t.Fatalf("row: %+v", row)
	}
}

func TestANewRequiredSettingWithADefaultDoesNotDisableTheUpdate(t *testing.T) {
	ctx, _ := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("defaulted", "1.0.0", `"kv"`, ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := ctx.SetPluginEnabled("defaulted", true); err != nil {
		t.Fatal(err)
	}
	repo.publish("", `plugin = { name = "defaulted", version = "2.0.0", api_version = 1, capabilities = {"kv"},
  settings = {{ name = "mode", type = "string", label = "Mode", required = true, default = "fast" }} }
function init() end
`)
	if _, err := ctx.CheckPluginUpdates(context.Background(), "defaulted"); err != nil {
		t.Fatal(err)
	}
	res, err := ctx.UpdatePlugin(context.Background(), "defaulted", contracts.PluginUpdateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Enabled || res.Warning != "" {
		t.Fatalf("result: %+v", res)
	}
}

// A setting the old version defaulted and the new one requires without a
// default is missing: the update installs and leaves the plugin disabled
// rather than failing to start and rolling back.
func TestARequiredSettingTheOldVersionDefaultedIsMissing(t *testing.T) {
	ctx, _ := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("", `plugin = { name = "olddefault", version = "1.0.0", api_version = 1, capabilities = {"kv"},
  settings = {{ name = "mode", type = "string", label = "Mode", default = "fast" }} }
function init() end
`)
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := ctx.SetPluginEnabled("olddefault", true); err != nil {
		t.Fatal(err)
	}
	repo.publish("", `plugin = { name = "olddefault", version = "2.0.0", api_version = 1, capabilities = {"kv"},
  settings = {{ name = "mode", type = "string", label = "Mode", required = true }} }
function init() end
`)
	if _, err := ctx.CheckPluginUpdates(context.Background(), "olddefault"); err != nil {
		t.Fatal(err)
	}
	res, err := ctx.UpdatePlugin(context.Background(), "olddefault", contracts.PluginUpdateOptions{})
	if err != nil {
		t.Fatalf("the update failed instead of installing disabled: %v", err)
	}
	if res.Enabled || !strings.Contains(res.Warning, "Mode") || res.Version != "2.0.0" {
		t.Fatalf("result: %+v", res)
	}
}

func TestUninstallRemovesALeftoverBackup(t *testing.T) {
	ctx, pluginDir := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("leftover", "1.0.0", `"kv"`, ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(pluginDir, pluginPreviousDir, "leftover")
	if err := os.MkdirAll(backup, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ctx.UninstallPlugin("leftover", false); err != nil {
		t.Fatal(err)
	}
	if dirExists(backup) {
		t.Fatal("a backup survived uninstall; boot recovery would bring the plugin back")
	}
}

func TestRetainedPluginBackupCannotUndoALaterCheck(t *testing.T) {
	ctx, root := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("stayer", "1.0.0", "", ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	// Keep the v1 tree as if the process stopped just before backup cleanup.
	saved := filepath.Join(root, ".saved")
	if err := os.CopyFS(saved, os.DirFS(filepath.Join(root, "stayer"))); err != nil {
		t.Fatal(err)
	}
	repo.publish("", gitPluginSource("stayer", "2.0.0", "", ""))
	if _, err := ctx.CheckPluginUpdates(context.Background(), "stayer"); err != nil {
		t.Fatal(err)
	}
	if _, err := ctx.UpdatePlugin(context.Background(), "stayer", contracts.PluginUpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(saved, filepath.Join(root, pluginPreviousDir, "stayer")); err != nil {
		t.Fatal(err)
	}
	recoverInterruptedPluginUpdates(ctx.db, root)
	v3 := repo.publish("", gitPluginSource("stayer", "3.0.0", "", ""))
	if _, err := ctx.CheckPluginUpdates(context.Background(), "stayer"); err != nil {
		t.Fatal(err)
	}
	recoverInterruptedPluginUpdates(ctx.db, root)
	for dir, version := range map[string]string{
		filepath.Join(root, "stayer"):                "2.0.0",
		ctx.pluginSources.candidateDir("stayer", v3): "3.0.0",
	} {
		dp, err := ctx.pluginManager.InspectPluginDir(dir)
		if err != nil || dp.Version != version {
			t.Errorf("%s holds %q, want %q (err %v)", dir, dp.Version, version, err)
		}
	}
}

func TestStaleGitSourceCannotReplaceHandInstalledFiles(t *testing.T) {
	for _, folder := range []string{"manual", "shared"} {
		t.Run(folder, func(t *testing.T) {
			ctx, root := newGitSourceTestContext(t)
			repo := newGitPluginRepo(t)
			repo.publish("", gitPluginSource("shared", "1.0.0", "", ""))
			if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
				t.Fatal(err)
			}
			repo.publish("", gitPluginSource("shared", "2.0.0", "", ""))
			if _, err := ctx.CheckPluginUpdates(context.Background(), "shared"); err != nil {
				t.Fatal(err)
			}
			if err := os.RemoveAll(filepath.Join(root, "shared")); err != nil {
				t.Fatal(err)
			}
			manual := gitPluginSource("shared", "1.0.0", "", "")
			writeConsentTestPlugin(t, root, folder, manual)
			pm, err := plugin_system.NewPluginManager(root)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(pm.Close)
			ctx.pluginManager = pm
			sources, err := ctx.PluginSources()
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := sources["shared"]; ok {
				t.Error("hand-installed plugin is listed as a git install")
			}
			if _, err := ctx.UpdatePlugin(context.Background(), "shared", contracts.PluginUpdateOptions{}); err == nil {
				t.Error("updated hand-installed plugin")
			}
			if err := ctx.UninstallPlugin("shared", true); err == nil {
				t.Error("uninstalled hand-installed plugin")
			}
			body, err := os.ReadFile(filepath.Join(root, folder, "plugin.lua"))
			if err != nil || string(body) != manual {
				t.Fatalf("manual files changed or removed: %v", err)
			}
		})
	}
}

func TestUninstallRequiresAReadablePluginState(t *testing.T) {
	ctx, root := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("intact", "1.0.0", "", ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := ctx.db.Migrator().DropTable(&models.PluginState{}); err != nil {
		t.Fatal(err)
	}
	if err := ctx.UninstallPlugin("intact", false); err == nil {
		t.Fatal("uninstalled without reading state")
	}
	if !dirExists(filepath.Join(root, "intact")) || ctx.pluginManager.GetDiscoveredPlugin("intact") == nil {
		t.Fatal("failed uninstall changed the installed plugin")
	}
}

func TestManualChecksKeepThePluginUpdateBadgeAfterRestart(t *testing.T) {
	ctx, root := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("manualcheck", "1.0.0", "", ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	repo.publish("", gitPluginSource("manualcheck", "2.0.0", "", ""))
	if _, err := ctx.CheckPluginUpdates(context.Background(), "manualcheck"); err != nil {
		t.Fatal(err)
	}
	ctx.pluginSources = newPluginSourceService(root, []string{"file"}, nil)
	stop := ctx.StartPluginUpdateChecker(0)
	defer stop()
	if got := ctx.PluginUpdateCount(); got != 1 {
		t.Fatalf("badge after restart with automatic checking off = %d, want 1", got)
	}
}

func TestChangedPluginCommandNeedsSeparateUpdateApproval(t *testing.T) {
	ctx, _ := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	source := `plugin = { name = "commander", version = "1.0", api_version = 1,
    capabilities = {"commands"}, commands = {{name = "convert", argv = {"tool", "--old"}}} }
function init() end
`
	repo.publish("", source)
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := ctx.SetPluginEnabledWithOptions("commander", true, PluginEnableOptions{ConfirmCommands: true}); err != nil {
		t.Fatal(err)
	}
	commit := repo.publish("", strings.NewReplacer("1.0", "2.0", "--old", "--new").Replace(source))
	if _, err := ctx.CheckPluginUpdates(context.Background(), "commander"); err != nil {
		t.Fatal(err)
	}
	preview := ctx.PluginUpdatePreview("commander")
	if preview == nil || !preview.NeedsCommands || preview.NeedsPermissions || len(preview.Commands) != 1 || !strings.Contains(preview.Commands[0].DisplayArgv, "--new") {
		t.Fatalf("changed command preview: %+v", preview)
	}
	opts := contracts.PluginUpdateOptions{Commit: commit, Approval: preview.Approval, ConfirmPermissions: true}
	_, err := ctx.UpdatePlugin(context.Background(), "commander", opts)
	var consent *PluginUpdateConsentError
	if !errors.As(err, &consent) || !consent.NeedsCommands || runningVersion(ctx, "commander") != "1.0" {
		t.Fatalf("permission approval alone: %v", err)
	}
	opts.ConfirmCommands, opts.ConfirmPermissions = true, false
	if _, err := ctx.UpdatePlugin(context.Background(), "commander", opts); err != nil {
		t.Fatal(err)
	}
	if got := runningVersion(ctx, "commander"); got != "2.0" {
		t.Fatalf("after command approval: running %q", got)
	}
}

func TestPluginStagingUsesTheFetchedCommit(t *testing.T) {
	ctx, _ := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("staged", "1.0", "", ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	commit := repo.publish("", gitPluginSource("staged", "2.0", "", ""))
	if _, err := ctx.CheckPluginUpdates(context.Background(), "staged"); err != nil {
		t.Fatal(err)
	}
	// A stale tree under the candidate's path must be fetched again, even
	// when its header asks for the same permissions.
	dir := ctx.pluginSources.candidateDir("staged", commit)
	if err := os.Remove(filepath.Join(dir, plugingit.SourceMarker)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.lua"), []byte(gitPluginSource("staged", "1.0", "", "")), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := ctx.UpdatePlugin(context.Background(), "staged", contracts.PluginUpdateOptions{Commit: commit})
	if err != nil || result.Version != "2.0" {
		t.Fatalf("re-fetched candidate: %+v, %v", result, err)
	}
}

func TestPluginInstallerReservesItsCommitMarker(t *testing.T) {
	ctx, _ := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	if err := os.WriteFile(filepath.Join(repo.dir, plugingit.SourceMarker), []byte("existing file"), 0o644); err != nil {
		t.Fatal(err)
	}
	repo.publish("", gitPluginSource("reserved", "1.0", "", ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err == nil || !strings.Contains(err.Error(), plugingit.SourceMarker) {
		t.Fatalf("install over an existing commit marker: %v", err)
	}
}

func TestPluginCheckReturnsPersistenceFailures(t *testing.T) {
	ctx, _ := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("unsaved", "1.0", "", ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	v2 := repo.publish("", gitPluginSource("unsaved", "2.0", "", ""))
	if _, err := ctx.CheckPluginUpdates(context.Background(), "unsaved"); err != nil {
		t.Fatal(err)
	}
	repo.publish("", gitPluginSource("unsaved", "3.0", "", ""))
	if err := ctx.db.Exec(`CREATE TRIGGER refuse_plugin_check BEFORE UPDATE ON plugin_sources
		BEGIN SELECT RAISE(ABORT, 'check failed to save'); END`).Error; err != nil {
		t.Fatal(err)
	}
	rows, err := ctx.CheckPluginUpdates(context.Background(), "unsaved")
	if err == nil || !strings.Contains(err.Error(), "check failed to save") || len(rows) != 0 {
		t.Fatalf("returned an unsaved check: %+v, %v", rows, err)
	}
	preview := ctx.PluginUpdatePreview("unsaved")
	if ctx.PluginUpdateCount() != 1 || preview == nil || preview.Commit != v2 || preview.Error != "" {
		t.Fatalf("the previous candidate was lost: %+v", preview)
	}
}

func TestPluginUninstallCanRetryAfterPartialRemoval(t *testing.T) {
	ctx, root := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("retry", "1.0", "", ""))
	if _, err := ctx.InstallPluginFromGit(context.Background(), repo.dir, "", ""); err != nil {
		t.Fatal(err)
	}
	repo.publish("", gitPluginSource("retry", "2.0", "", ""))
	if _, err := ctx.CheckPluginUpdates(context.Background(), "retry"); err != nil || ctx.PluginUpdateCount() != 1 {
		t.Fatalf("expected an update before uninstall: %v", err)
	}
	locked := filepath.Join(root, "retry", "locked")
	if err := os.Mkdir(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(locked, "file"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	if err := ctx.UninstallPlugin("retry", false); err == nil {
		t.Skip("this account can remove files in read-only directories")
	}
	if ctx.PluginUpdateCount() != 0 {
		t.Error("the badge still counts the removed plugin")
	}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err == nil && d.Name() == "locked" {
			return os.Chmod(path, 0o755)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := ctx.UninstallPlugin("retry", false); err != nil {
		t.Fatalf("retry after fixing the directory permissions: %v", err)
	}
	if dirExists(filepath.Join(root, "retry")) {
		t.Fatal("live directory survived uninstall")
	}
	if entries, err := os.ReadDir(ctx.pluginSources.stagingRoot()); err != nil || len(entries) != 0 {
		t.Fatalf("uninstall left debris: %v, %v", entries, err)
	}
}

func TestPluginUpdateCannotLeaveADependencyDisabled(t *testing.T) {
	ctx, _ := newGitSourceTestContext(t)
	repo := newGitPluginRepo(t)
	repo.publish("", gitPluginSource("provider", "1.0", "", ""))
	dependent := newGitPluginRepo(t)
	dependent.publish("", `plugin = { name = "consumer", api_version = 1, capabilities = {}, dependencies = {"provider"} }`)
	for _, r := range []*gitPluginRepo{repo, dependent} {
		row, err := ctx.InstallPluginFromGit(context.Background(), r.dir, "", "")
		if err != nil {
			t.Fatal(err)
		}
		if err := ctx.SetPluginEnabled(row.PluginName, true); err != nil {
			t.Fatal(err)
		}
	}
	repo.publish("", `plugin = { name = "provider", version = "2.0", api_version = 1, capabilities = {},
		settings = {{ name = "mode", type = "string", required = true, label = "Mode" }} }`)
	if _, err := ctx.CheckPluginUpdates(context.Background(), "provider"); err != nil {
		t.Fatal(err)
	}
	if _, err := ctx.UpdatePlugin(context.Background(), "provider", contracts.PluginUpdateOptions{}); !errors.Is(err, plugin_system.ErrDependencyInUse) {
		t.Fatalf("update leaving an enabled dependent without its provider: %v", err)
	}
	if runningVersion(ctx, "provider") != "1.0" || !ctx.pluginManager.IsEnabled("consumer") {
		t.Fatal("the refused update changed the running plugins")
	}
}
