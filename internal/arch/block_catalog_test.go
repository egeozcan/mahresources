package arch

// The block picker's client-side catalog (src/components/blocks/blockCatalog.json)
// gives each built-in block type its group, one-line description and icon. The
// list of types the picker offers comes from the server; the catalog only
// decorates it. A built-in type with no entry would show up with no
// description under no group, and an entry for a type the server no longer has
// would be dead data, so the two are compared here.
//
// Plugin block types register at runtime through the plugin manager, so in a
// unit test GetAllBlockTypes returns the built-ins only. A type whose name
// contains ":" (a plugin's "plugin:name") is skipped in case a test registers
// one.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"mahresources/models/block_types"
)

type blockCatalogEntry struct {
	Type        string `json:"type"`
	Group       string `json:"group"`
	Description string `json:"description"`
	Icon        string `json:"icon"`
}

// blockCatalogGroups are the group ids the picker knows how to title
// (src/components/blocks/blockPicker.js, PICKER_GROUPS).
var blockCatalogGroups = map[string]bool{"write": true, "media": true, "data": true, "build": true}

func loadBlockCatalog(t *testing.T) []blockCatalogEntry {
	t.Helper()
	path := filepath.Join(moduleRoot(t), "src", "components", "blocks", "blockCatalog.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read block catalog: %v", err)
	}
	var entries []blockCatalogEntry
	if err := json.Unmarshal(raw, &entries); err != nil {
		t.Fatalf("block catalog %s does not parse as an array of {type, group, description, icon}: %v", path, err)
	}
	if len(entries) == 0 {
		t.Fatalf("block catalog %s parsed to no entries", path)
	}
	return entries
}

func TestBlockCatalogMatchesBuiltInBlockTypes(t *testing.T) {
	entries := loadBlockCatalog(t)

	catalog := map[string]bool{}
	for _, e := range entries {
		if catalog[e.Type] {
			t.Errorf("block catalog lists %q twice", e.Type)
		}
		catalog[e.Type] = true
	}

	registry := map[string]bool{}
	for _, bt := range block_types.GetAllBlockTypes() {
		if strings.Contains(bt.Type(), ":") {
			continue
		}
		registry[bt.Type()] = true
	}
	if len(registry) == 0 {
		t.Fatal("the block type registry has no built-in types; the guard would pass vacuously")
	}

	var missing, extra []string
	for typ := range registry {
		if !catalog[typ] {
			missing = append(missing, typ)
		}
	}
	for typ := range catalog {
		if !registry[typ] {
			extra = append(extra, typ)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing) > 0 {
		t.Errorf("built-in block types with no entry in blockCatalog.json: %v", missing)
	}
	if len(extra) > 0 {
		t.Errorf("blockCatalog.json has types the registry lacks: %v", extra)
	}
}

func TestBlockCatalogEntriesAreComplete(t *testing.T) {
	for _, e := range loadBlockCatalog(t) {
		if !blockCatalogGroups[e.Group] {
			t.Errorf("%s: group %q is not one the picker titles (%v)", e.Type, e.Group, blockCatalogGroups)
		}
		if strings.TrimSpace(e.Description) == "" {
			t.Errorf("%s: empty description", e.Type)
		}
		if strings.TrimSpace(e.Icon) == "" {
			t.Errorf("%s: empty icon path", e.Type)
		}
	}
}
