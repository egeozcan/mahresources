package plugin_system

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiscoverySkipsDotDirectories(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "visible", manifestPlugin("visible", `capabilities = {}`))
	writePlugin(t, dir, ".mah-staging", manifestPlugin("staged", `capabilities = {}`))

	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pm.Close)
	if pm.GetDiscoveredPlugin("staged") != nil {
		t.Fatal("a plugin in a dot directory was discovered")
	}
	if pm.GetDiscoveredPlugin("visible") == nil {
		t.Fatal("the ordinary plugin was not discovered")
	}
}

func TestAddDiscoveredPluginEnablesAndRefusesTakenName(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "existing", manifestPlugin("existing", `capabilities = {}`))
	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pm.Close)

	writePlugin(t, dir, "fresh", manifestPlugin("fresh", `capabilities = {}`))
	dp, err := pm.InspectPluginDir(filepath.Join(dir, "fresh"))
	if err != nil {
		t.Fatal(err)
	}
	if err := pm.AddDiscoveredPlugin(dp); err != nil {
		t.Fatal(err)
	}
	if err := pm.EnablePlugin("fresh"); err != nil {
		t.Fatalf("an added plugin could not be enabled: %v", err)
	}

	writePlugin(t, dir, "impostor", manifestPlugin("existing", `capabilities = {}`))
	impostor, err := pm.InspectPluginDir(filepath.Join(dir, "impostor"))
	if err != nil {
		t.Fatal(err)
	}
	if err := pm.AddDiscoveredPlugin(impostor); !errors.Is(err, ErrPluginNameTaken) {
		t.Fatalf("a second plugin claiming a taken name was added: %v", err)
	}
}

func TestAddDiscoveredPluginRefusesACycle(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "a", manifestPlugin("a", `capabilities = {}, dependencies = {"b"}`))
	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pm.Close)
	writePlugin(t, dir, "b", manifestPlugin("b", `capabilities = {}, dependencies = {"a"}`))
	dp, err := pm.InspectPluginDir(filepath.Join(dir, "b"))
	if err != nil {
		t.Fatal(err)
	}
	if err := pm.AddDiscoveredPlugin(dp); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("a plugin closing a dependency cycle was added: %v", err)
	}
}

func TestReplaceDiscoveredPluginRequiresTheSameName(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "p", manifestPlugin("p", `capabilities = {}`))
	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pm.Close)
	if err := pm.ReplaceDiscoveredPlugin(DiscoveredPlugin{Name: "other"}); err == nil {
		t.Fatal("replacing a plugin that is not discovered succeeded")
	}
	dp := *pm.GetDiscoveredPlugin("p")
	dp.Version = "2.0"
	if err := pm.ReplaceDiscoveredPlugin(dp); err != nil {
		t.Fatal(err)
	}
	if got := pm.GetDiscoveredPlugin("p").Version; got != "2.0" {
		t.Fatalf("version after replace = %q", got)
	}
}

func TestRemoveDiscoveredPluginRefusesAnEnabledPlugin(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "p", manifestPlugin("p", `capabilities = {}`))
	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pm.Close)
	if err := pm.EnablePlugin("p"); err != nil {
		t.Fatal(err)
	}
	if err := pm.RemoveDiscoveredPlugin("p"); !errors.Is(err, ErrPluginStillEnabled) {
		t.Fatalf("an enabled plugin was removed: %v", err)
	}
	if err := pm.DisablePlugin("p"); err != nil {
		t.Fatal(err)
	}
	if err := pm.RemoveDiscoveredPlugin("p"); err != nil {
		t.Fatal(err)
	}
	if pm.GetDiscoveredPlugin("p") != nil {
		t.Fatal("the removed plugin is still discovered")
	}
}

// A new version of a dependency loads while its dependent stays enabled:
// dependencies are only checked at load time.
func TestReloadOfADependencyKeepsTheDependentEnabled(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "base", manifestPlugin("base", `capabilities = {}`))
	writePlugin(t, dir, "dependent", manifestPlugin("dependent", `capabilities = {}, dependencies = {"base"}`))
	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pm.Close)
	for _, n := range []string{"base", "dependent"} {
		if err := pm.EnablePlugin(n); err != nil {
			t.Fatal(err)
		}
	}
	if err := pm.DisablePlugin("base"); !errors.Is(err, ErrDependencyInUse) {
		t.Fatalf("plain disable should still refuse: %v", err)
	}

	newSource := strings.Replace(manifestPlugin("base", `capabilities = {}`), `version = "1.0"`, `version = "2.0"`, 1)
	if err := os.WriteFile(filepath.Join(dir, "base", "plugin.lua"), []byte(newSource), 0o644); err != nil {
		t.Fatal(err)
	}
	dp, err := pm.InspectPluginDir(filepath.Join(dir, "base"))
	if err != nil {
		t.Fatal(err)
	}
	if err := pm.ReplaceDiscoveredPlugin(dp); err != nil {
		t.Fatal(err)
	}
	if err := pm.DisablePluginForReload("base"); err != nil {
		t.Fatal(err)
	}
	if err := pm.EnablePlugin("base"); err != nil {
		t.Fatal(err)
	}
	if !pm.IsEnabled("dependent") {
		t.Fatal("the dependent was disabled by its dependency's reload")
	}
	for _, p := range pm.Plugins() {
		if p.Name == "base" && p.Version != "2.0" {
			t.Fatalf("running version = %q", p.Version)
		}
	}
}
