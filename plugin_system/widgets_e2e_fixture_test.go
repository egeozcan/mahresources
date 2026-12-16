package plugin_system

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// The e2e server loads plugins from e2e/test-plugins, so the widgets suite there
// tests a copy. The copy had drifted into a legacy, every-capability plugin
// without the bundled one's bracket escaping or shortcode docs (#189); this keeps
// it the plugin that ships.
func TestWidgetsE2EFixtureMatchesTheBundledPlugin(t *testing.T) {
	assertE2EFixtureMirrorsBundledPlugin(t, "widgets")
}

// assertE2EFixtureMirrorsBundledPlugin fails unless e2e/test-plugins/<name> holds
// exactly the files of plugins/<name>, byte for byte.
func assertE2EFixtureMirrorsBundledPlugin(t *testing.T, name string) {
	t.Helper()
	bundledRoot := filepath.Join("..", "plugins", name)
	fixtureRoot := filepath.Join("..", "e2e", "test-plugins", name)
	seen := map[string]bool{}
	err := filepath.WalkDir(bundledRoot, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		relative, _ := filepath.Rel(bundledRoot, path)
		seen[relative] = true
		bundled, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		fixture, err := os.ReadFile(filepath.Join(fixtureRoot, relative))
		if err != nil {
			t.Errorf("e2e fixture is missing %s", relative)
			return nil
		}
		if !bytes.Equal(bundled, fixture) {
			t.Errorf("e2e fixture differs from the bundled plugin: %s", relative)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	err = filepath.WalkDir(fixtureRoot, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		relative, _ := filepath.Rel(fixtureRoot, path)
		if !seen[relative] {
			t.Errorf("e2e fixture has a file the bundled plugin does not: %s", relative)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
