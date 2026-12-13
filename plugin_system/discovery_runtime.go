package plugin_system

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// ErrPluginNameTaken is returned when a plugin being installed calls itself
// by a name another discovered plugin already has. A plugin's name is what its
// settings, stored data, consent and enabled state belong to, so a second
// claimant is refused rather than allowed to inherit them.
var ErrPluginNameTaken = errors.New("a plugin with this name is already installed")

// ErrPluginStillEnabled is returned when a plugin must be disabled before the
// operation can run.
var ErrPluginStillEnabled = errors.New("plugin is enabled")

// InspectPluginDir reads a plugin directory's header the way discovery does,
// without running init() and without adding it to the discovered set.
func (pm *PluginManager) InspectPluginDir(dir string) (DiscoveredPlugin, error) {
	return pm.discoverPlugin(dir, filepath.Join(dir, "plugin.lua"))
}

// AddDiscoveredPlugin adds a newly installed plugin. It is refused when the
// name is taken or when it would close a dependency cycle, the same two
// conditions discovery drops a plugin for at boot.
func (pm *PluginManager) AddDiscoveredPlugin(dp DiscoveredPlugin) error {
	pm.discoveredMu.Lock()
	defer pm.discoveredMu.Unlock()
	for _, existing := range pm.discovered {
		if existing.Name == dp.Name {
			return fmt.Errorf("%w: %q", ErrPluginNameTaken, dp.Name)
		}
	}
	next := append(append([]DiscoveredPlugin(nil), pm.discovered...), dp)
	if err := cycleError(next, dp.Name); err != nil {
		return err
	}
	pm.discovered = next
	return nil
}

// ReplaceDiscoveredPlugin swaps the discovered entry of an updated plugin. The
// replacement must keep its name: a different name is a different plugin, and
// would inherit this one's settings, data and consent.
func (pm *PluginManager) ReplaceDiscoveredPlugin(dp DiscoveredPlugin) error {
	pm.discoveredMu.Lock()
	defer pm.discoveredMu.Unlock()
	for i := range pm.discovered {
		if pm.discovered[i].Name != dp.Name {
			continue
		}
		next := append([]DiscoveredPlugin(nil), pm.discovered...)
		next[i] = dp
		if err := cycleError(next, dp.Name); err != nil {
			return err
		}
		pm.discovered = next
		return nil
	}
	return fmt.Errorf("plugin %q not found", dp.Name)
}

// RemoveDiscoveredPlugin drops an uninstalled plugin. It is refused while the
// plugin is loaded or loading.
func (pm *PluginManager) RemoveDiscoveredPlugin(name string) error {
	if pm.IsEnabled(name) || pm.EnableInFlight(name) {
		return fmt.Errorf("%w: disable %q first", ErrPluginStillEnabled, name)
	}
	pm.discoveredMu.Lock()
	defer pm.discoveredMu.Unlock()
	for i := range pm.discovered {
		if pm.discovered[i].Name == name {
			next := append([]DiscoveredPlugin(nil), pm.discovered[:i]...)
			pm.discovered = append(next, pm.discovered[i+1:]...)
			return nil
		}
	}
	return fmt.Errorf("plugin %q not found", name)
}

// DisablePluginForReload tears down a running plugin so a new version can be
// loaded in its place. It is DisablePlugin without the dependents refusal: a
// dependency is only checked when a plugin loads, nothing calls across plugins
// afterwards, so an enabled dependent is unaffected by its dependency being
// replaced. The caller loads the new version straight after.
func (pm *PluginManager) DisablePluginForReload(name string) error {
	if !pm.awaitEnableVisible(name, enableHandoffWait) {
		return fmt.Errorf("%w: plugin %q has been claimed by an enable that has not "+
			"started loading yet", ErrLoadInProgress, name)
	}
	return pm.disablePlugin(name, false)
}

func cycleError(set []DiscoveredPlugin, name string) error {
	if !pluginsOnADependencyCycle(set)[name] {
		return nil
	}
	for _, dp := range set {
		if dp.Name == name {
			return fmt.Errorf("plugin %q: its dependencies form a cycle (%s), so it could never load",
				name, strings.Join(dp.Manifest.Dependencies, ", "))
		}
	}
	return fmt.Errorf("plugin %q: its dependencies form a cycle", name)
}
