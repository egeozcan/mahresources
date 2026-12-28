package plugin_system

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"log"
	"sort"
	"strings"

	"mahresources/shortcodes"
)

// PluginShortcodeInfo is a documentation snapshot of one shortcode registered
// by an enabled plugin. It is a plain-data copy (no Lua handles) safe to hand
// to HTTP handlers that build the /v1/shortcodes/docs response.
type PluginShortcodeInfo struct {
	FullName    string // full type, e.g. "plugin:foo:badge"
	Name        string // short name, e.g. "badge"
	PluginName  string
	Label       string
	Description string
	Attrs       []ShortcodeDocAttr
	Examples    []ShortcodeDocExample
	Notes       []string
}

// AuthoringSnapshot is one internally consistent view of the enabled plugin
// capabilities that an authoring client can present together. Its values are
// plain data: it deliberately omits Lua functions and VM handles, which may be
// retired as soon as the manager releases its registry lock.
//
// Shortcodes and note blocks must be captured with their owning plugin list in
// one lock hold. Taking those views independently lets a concurrent
// enable/disable produce a catalogue that never existed at one instant.
type AuthoringSnapshot struct {
	Plugins    []AuthoringPluginInfo
	Shortcodes []PluginShortcodeInfo
	Blocks     []PluginBlockInfo
	// DisplayTypes are the x-display values (plugin:<plugin>:<type>) of the
	// active plugins' display renderers, sorted.
	DisplayTypes []string
	// MetaEditors are the x-editor values (plugin:<plugin>:<type>) of the
	// active plugins' metadata editors, sorted.
	MetaEditors []string
}

// AuthoringPluginInfo is the plugin metadata needed by authoring clients. It
// intentionally excludes Manifest and its nested collections so a returned
// snapshot cannot retain references to manager-owned state.
type AuthoringPluginInfo struct {
	Name        string
	Version     string
	Description string
}

// PluginBlockInfo is the authoring-facing, data-only description of a
// plugin-defined note block. The schema, defaults, and filters let callers
// explain how the block is used without retaining the block renderer or VM.
type PluginBlockInfo struct {
	PluginName     string
	TypeName       string
	Label          string
	Description    string
	ContentSchema  json.RawMessage
	StateSchema    json.RawMessage
	DefaultContent json.RawMessage
	DefaultState   json.RawMessage
	Filters        BlockTypeFilter
}

// AuthoringSnapshot returns the active plugin list, shortcode documentation,
// and registered note-block contracts captured under a single registry lock.
func (pm *PluginManager) AuthoringSnapshot() AuthoringSnapshot {
	pm.mu.RLock()
	defer pm.mu.RUnlock()

	snapshot := AuthoringSnapshot{
		Plugins: make([]AuthoringPluginInfo, 0, len(pm.plugins)),
	}
	active := make(map[string]bool, len(pm.plugins))
	for _, plugin := range pm.plugins {
		active[plugin.Name] = true
		snapshot.Plugins = append(snapshot.Plugins, AuthoringPluginInfo{
			Name:        plugin.Name,
			Version:     plugin.Version,
			Description: plugin.Description,
		})
	}
	for _, shortcode := range pm.allShortcodeDocsLocked() {
		if active[shortcode.PluginName] {
			snapshot.Shortcodes = append(snapshot.Shortcodes, shortcode)
		}
	}
	for pluginName, blocks := range pm.blockTypes {
		if !active[pluginName] {
			continue
		}
		for _, block := range blocks {
			snapshot.Blocks = append(snapshot.Blocks, PluginBlockInfo{
				PluginName:     block.PluginName,
				TypeName:       block.TypeName,
				Label:          block.Label,
				Description:    block.Description,
				ContentSchema:  cloneRawMessage(block.ContentSchema),
				StateSchema:    cloneRawMessage(block.StateSchema),
				DefaultContent: cloneRawMessage(block.DefContent),
				DefaultState:   cloneRawMessage(block.DefState),
				Filters: BlockTypeFilter{
					NoteTypeIDs: append([]uint(nil), block.Filters.NoteTypeIDs...),
					CategoryIDs: append([]uint(nil), block.Filters.CategoryIDs...),
				},
			})
		}
	}
	sort.Slice(snapshot.Blocks, func(i, j int) bool {
		return snapshot.Blocks[i].TypeName < snapshot.Blocks[j].TypeName
	})
	for pluginName, types := range pm.displayTypes {
		if !active[pluginName] {
			continue
		}
		for _, dt := range types {
			snapshot.DisplayTypes = append(snapshot.DisplayTypes, dt.TypeName)
		}
	}
	sort.Strings(snapshot.DisplayTypes)
	for pluginName, editors := range pm.metaEditors {
		if !active[pluginName] {
			continue
		}
		for _, me := range editors {
			snapshot.MetaEditors = append(snapshot.MetaEditors, me.TypeName)
		}
	}
	sort.Strings(snapshot.MetaEditors)
	return snapshot
}

func cloneRawMessage(raw json.RawMessage) json.RawMessage {
	return append(json.RawMessage(nil), raw...)
}

// AllShortcodeDocs returns a snapshot of every shortcode registered by an
// enabled plugin (documented or not), sorted by full type name for stable
// output. Only enabled plugins have entries in pm.shortcodes, so disabled
// plugins are naturally excluded.
func (pm *PluginManager) AllShortcodeDocs() []PluginShortcodeInfo {
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	return pm.allShortcodeDocsLocked()
}

// allShortcodeDocsLocked is the documentation slice shared by
// AllShortcodeDocs and AuthoringSnapshot. Caller must hold pm.mu.RLock.
func (pm *PluginManager) allShortcodeDocsLocked() []PluginShortcodeInfo {
	var out []PluginShortcodeInfo
	for _, scs := range pm.shortcodes {
		for _, sc := range scs {
			out = append(out, clonePluginShortcodeInfo(sc))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].FullName < out[j].FullName })
	return out
}

func clonePluginShortcodeInfo(sc *PluginShortcode) PluginShortcodeInfo {
	info := PluginShortcodeInfo{
		FullName:    sc.TypeName,
		Name:        shortcodeName(sc),
		PluginName:  sc.PluginName,
		Label:       sc.Label,
		Description: sc.Description,
		Attrs:       append([]ShortcodeDocAttr(nil), sc.Attrs...),
		Notes:       append([]string(nil), sc.Notes...),
	}
	if len(sc.Examples) > 0 {
		info.Examples = make([]ShortcodeDocExample, len(sc.Examples))
		for i, example := range sc.Examples {
			info.Examples[i] = ShortcodeDocExample{
				Title:       example.Title,
				Code:        example.Code,
				Notes:       example.Notes,
				ExampleData: cloneExampleData(example.ExampleData),
			}
		}
	}
	return info
}

func cloneExampleData(data map[string]any) map[string]any {
	if data == nil {
		return nil
	}
	clone := make(map[string]any, len(data))
	for key, value := range data {
		clone[key] = cloneExampleValue(value)
	}
	return clone
}

func cloneExampleValue(value any) any {
	switch value := value.(type) {
	case map[string]any:
		return cloneExampleData(value)
	case []any:
		clone := make([]any, len(value))
		for i, item := range value {
			clone[i] = cloneExampleValue(item)
		}
		return clone
	default:
		return value
	}
}

// docItem is the unified representation used by the docs renderer.
// Both PluginShortcode and PluginDoc convert to this before rendering.
type docItem struct {
	Name        string // Relative URL path below /plugins/<plugin>/docs
	Label       string
	Description string
	Category    string // "Shortcode", "Action", etc. Empty = no badge.
	PluginName  string // owning plugin, used for shortcode syntax
	Attrs       []ShortcodeDocAttr
	Examples    []ShortcodeDocExample
	Notes       []string
	Block       *PluginBlockType // non-nil for auto-documented plugin block types
}

func shortcodeToDocItem(sc *PluginShortcode) docItem {
	return docItem{
		Name:        shortcodeName(sc),
		Label:       sc.Label,
		Description: sc.Description,
		Category:    "Shortcode",
		PluginName:  sc.PluginName,
		Attrs:       sc.Attrs,
		Examples:    sc.Examples,
		Notes:       sc.Notes,
	}
}

func pluginDocToDocItem(d *PluginDoc) docItem {
	return docItem{
		Name:        d.Name,
		Label:       d.Label,
		Description: d.Description,
		Category:    d.Category,
		PluginName:  d.PluginName,
		Attrs:       d.Attrs,
		Examples:    d.Examples,
		Notes:       d.Notes,
	}
}

func blockTypeToDocItem(bt *PluginBlockType) docItem {
	return docItem{
		// Keep block pages in their own namespace. A plugin may reasonably have
		// both a shortcode and a block named "card"; neither should hide the
		// other's documentation.
		Name:        "blocks/" + blockTypeName(bt),
		Label:       bt.Label,
		Description: bt.Description,
		Category:    "Block",
		PluginName:  bt.PluginName,
		Block:       bt,
	}
}

// collectDocItems merges documented shortcodes and general docs into a single list.
// Caller must hold pm.mu.RLock.
func (pm *PluginManager) collectDocItems(pluginName string) []docItem {
	var items []docItem
	for _, sc := range pm.shortcodes[pluginName] {
		if sc.Description != "" {
			items = append(items, shortcodeToDocItem(sc))
		}
	}
	for _, d := range pm.docs[pluginName] {
		if d.Description != "" {
			items = append(items, pluginDocToDocItem(d))
		}
	}
	for _, bt := range pm.blockTypes[pluginName] {
		// Match the existing shortcode contract: a description opts a feature
		// into the generated reference. This keeps private/experimental blocks
		// out of user-facing documentation while making documented blocks
		// discoverable without duplicating their registration in mah.doc().
		if bt.Description != "" {
			items = append(items, blockTypeToDocItem(bt))
		}
	}
	return items
}

// shortcodeName extracts the short name from a TypeName like "plugin:foo:badge".
func shortcodeName(sc *PluginShortcode) string {
	return registeredTypeName(sc.TypeName)
}

func blockTypeName(bt *PluginBlockType) string {
	return registeredTypeName(bt.TypeName)
}

func registeredTypeName(fullTypeName string) string {
	parts := strings.SplitN(fullTypeName, ":", 3)
	if len(parts) == 3 {
		return parts[2]
	}
	return fullTypeName
}

// PluginHasDocs returns true if the named plugin has any documented items.
func (pm *PluginManager) PluginHasDocs(pluginName string) bool {
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	return len(pm.collectDocItems(pluginName)) > 0
}

// HasDocsPage returns true if the given path is a valid auto-generated docs page.
func (pm *PluginManager) HasDocsPage(pluginName, path string) bool {
	pm.mu.RLock()
	defer pm.mu.RUnlock()

	items := pm.collectDocItems(pluginName)
	if len(items) == 0 {
		return false
	}

	if path == "docs" {
		return true
	}

	if strings.HasPrefix(path, "docs/") {
		name := strings.TrimPrefix(path, "docs/")
		for _, item := range items {
			if item.Name == name {
				return true
			}
		}
	}

	return false
}

// HandleDocsPage generates the HTML for a docs index or detail page.
func (pm *PluginManager) HandleDocsPage(reqCtx context.Context, pluginName, path string) (string, error) {
	pm.mu.RLock()
	items := pm.collectDocItems(pluginName)
	pm.mu.RUnlock()

	if len(items) == 0 {
		return "", fmt.Errorf("no documentation for plugin %q", pluginName)
	}

	if path == "docs" {
		return renderDocsIndex(pluginName, items), nil
	}

	if strings.HasPrefix(path, "docs/") {
		name := strings.TrimPrefix(path, "docs/")
		for i, item := range items {
			if item.Name == name {
				var prev, next *docItem
				if i > 0 {
					prev = &items[i-1]
				}
				if i < len(items)-1 {
					next = &items[i+1]
				}
				return renderDocsDetail(reqCtx, pm, pluginName, item, prev, next), nil
			}
		}
	}

	return "", fmt.Errorf("docs page %q not found for plugin %q", path, pluginName)
}

// ---------------------------------------------------------------------------
// HTML generation
// ---------------------------------------------------------------------------

// renderExamplePreview attempts to render a shortcode example with its example data.
// Returns the rendered HTML or empty string if rendering fails or the code doesn't match.
func renderExamplePreview(reqCtx context.Context, pm *PluginManager, pluginName, fullTypeName string, ex ShortcodeDocExample) string {
	// Parse the shortcode from the example code to extract attrs (use ParseWithBlocks to support block shortcodes)
	parsed := shortcodes.ParseWithBlocks(ex.Code)
	if len(parsed) != 1 || parsed[0].Name != fullTypeName {
		return ""
	}

	metaJSON, err := json.Marshal(ex.ExampleData)
	if err != nil {
		log.Printf("[plugin] docs preview: failed to marshal example data for %s: %v", fullTypeName, err)
		return ""
	}

	result, err := pm.renderShortcodeForDocs(reqCtx, pluginName, fullTypeName, metaJSON, parsed[0].Attrs, parsed[0].InnerContent, parsed[0].IsBlock)
	if err != nil {
		log.Printf("[plugin] docs preview: render failed for %s: %v", fullTypeName, err)
		return ""
	}

	return result
}

// renderBlockPreview renders a block's registered default content in a
// read-only, synthetic note. It intentionally returns no preview when a block
// needs live data: documentation remains useful without giving the preview a
// database record, write permission, or a misleading error panel.
func renderBlockPreview(reqCtx context.Context, pm *PluginManager, bt *PluginBlockType) string {
	content := defaultBlockMap(bt.DefContent)
	state := defaultBlockMap(bt.DefState)
	previewCtx := newDocsPreviewContext(reqCtx)

	result, err := pm.RenderBlock(previewCtx, bt.PluginName, bt.TypeName, "view", BlockRenderContext{
		Block: BlockRenderData{
			Content: content,
			State:   state,
		},
		Note:     NoteRenderData{Name: "Documentation preview"},
		Settings: map[string]any{},
	})
	if err != nil || docsPreviewRequestedHostData(previewCtx) {
		return ""
	}
	return result
}

func defaultBlockMap(raw json.RawMessage) map[string]any {
	value := map[string]any{}
	if len(raw) == 0 {
		return value
	}
	if err := json.Unmarshal(raw, &value); err != nil || value == nil {
		return map[string]any{}
	}
	return value
}

func formatDefaultBlockJSON(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "{}"
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, raw, "", "  "); err != nil {
		return string(raw)
	}
	return pretty.String()
}

func renderDocsIndex(pluginName string, items []docItem) string {
	var b strings.Builder

	b.WriteString(`<div class="max-w-4xl mx-auto px-4 py-8">`)

	// The host page renders the h1 ("Documentation") and the breadcrumb, so
	// this body starts at h2.
	b.WriteString(`<p class="text-stone-600 mb-6">`)
	fmt.Fprintf(&b, "%d items", len(items))
	b.WriteString(`</p>`)

	// Quick reference for shortcodes only. Blocks have no template syntax, so
	// their individual pages show their registered type, defaults, filters, and
	// (when it can run without application data) a rendered view preview.
	var shortcodeItems []docItem
	for _, item := range items {
		if item.Category == "Shortcode" {
			shortcodeItems = append(shortcodeItems, item)
		}
	}
	if len(shortcodeItems) > 0 {
		b.WriteString(`<div class="bg-stone-100 rounded-lg p-4 mb-8">`)
		b.WriteString(`<h2 class="text-sm font-semibold text-stone-600 uppercase tracking-wider mb-3">Shortcode Reference</h2>`)
		b.WriteString(`<div class="space-y-1 font-mono text-xs text-stone-600">`)
		for _, sc := range shortcodeItems {
			b.WriteString(`<div>`)
			fmt.Fprintf(&b, `<span class="text-amber-800">[plugin:%s:%s]</span>`, html.EscapeString(pluginName), html.EscapeString(sc.Name))
			b.WriteString(` — `)
			desc := sc.Description
			if idx := strings.Index(desc, "."); idx > 0 && idx < len(desc)-1 {
				desc = desc[:idx+1]
			}
			b.WriteString(html.EscapeString(desc))
			b.WriteString(`</div>`)
		}
		b.WriteString(`</div></div>`)
	}

	// Item cards, under their own h2 so the h3 card titles never follow the
	// host h1 directly.
	b.WriteString(`<h2 class="text-sm font-semibold text-stone-600 uppercase tracking-wider mb-3">All items</h2>`)
	b.WriteString(`<div class="grid gap-3">`)
	for _, item := range items {
		b.WriteString(`<a href="/plugins/`)
		b.WriteString(html.EscapeString(pluginName))
		b.WriteString(`/docs/`)
		b.WriteString(html.EscapeString(item.Name))
		b.WriteString(`" class="block p-4 border border-stone-200 rounded-lg hover:border-amber-300 hover:bg-amber-50/30 transition-colors">`)

		b.WriteString(`<div class="flex items-center justify-between">`)
		b.WriteString(`<div class="flex items-center gap-2">`)
		b.WriteString(`<h3 class="font-semibold text-stone-800">`)
		b.WriteString(html.EscapeString(item.Label))
		b.WriteString(`</h3>`)
		if item.Category != "" {
			b.WriteString(`<span class="text-[10px] font-medium px-1.5 py-0.5 rounded bg-stone-100 text-stone-600 uppercase tracking-wider">`)
			b.WriteString(html.EscapeString(item.Category))
			b.WriteString(`</span>`)
		}
		b.WriteString(`</div>`)
		b.WriteString(`<span class="text-xs text-stone-400 font-mono">`)
		if item.Block != nil {
			b.WriteString(html.EscapeString(item.Block.TypeName))
		} else {
			b.WriteString(html.EscapeString(item.Name))
		}
		b.WriteString(`</span>`)
		b.WriteString(`</div>`)

		b.WriteString(`<p class="text-sm text-stone-500 mt-1">`)
		b.WriteString(html.EscapeString(item.Description))
		b.WriteString(`</p>`)

		b.WriteString(`<div class="flex gap-3 mt-2 text-xs text-stone-400">`)
		if len(item.Attrs) > 0 {
			fmt.Fprintf(&b, `<span>%d attributes</span>`, len(item.Attrs))
		}
		if len(item.Examples) > 0 {
			fmt.Fprintf(&b, `<span>%d examples</span>`, len(item.Examples))
		}
		b.WriteString(`</div>`)

		b.WriteString(`</a>`)
	}
	b.WriteString(`</div>`)

	b.WriteString(`</div>`)
	return b.String()
}

func renderDocsDetail(reqCtx context.Context, pm *PluginManager, pluginName string, item docItem, prev, next *docItem) string {
	var b strings.Builder

	b.WriteString(`<div class="max-w-4xl mx-auto px-4 py-8">`)

	// The host page renders the item's h1 and the breadcrumb back to the
	// docs index (Plugins, plugin, Documentation, item), so neither repeats here.
	if item.Category != "" {
		b.WriteString(`<span class="text-[10px] font-medium px-1.5 py-0.5 rounded bg-stone-100 text-stone-600 uppercase tracking-wider">`)
		b.WriteString(html.EscapeString(item.Category))
		b.WriteString(`</span> `)
	}
	b.WriteString(`<p class="text-stone-500 mb-3 mt-2">`)
	b.WriteString(html.EscapeString(item.Description))
	b.WriteString(`</p>`)

	// Syntax snippet — only for shortcodes. Block types are added from the note
	// editor rather than pasted into a template, so show the full registered
	// type instead.
	if item.Category == "Shortcode" {
		b.WriteString(`<code class="text-xs bg-stone-100 px-2 py-1 rounded font-mono text-stone-600">`)
		fmt.Fprintf(&b, `[plugin:%s:%s`, html.EscapeString(pluginName), html.EscapeString(item.Name))
		for _, attr := range item.Attrs {
			if attr.Required {
				fmt.Fprintf(&b, ` %s="…"`, html.EscapeString(attr.Name))
			}
		}
		b.WriteString(`]</code>`)
	} else if item.Block != nil {
		b.WriteString(`<code class="text-xs bg-stone-100 px-2 py-1 rounded font-mono text-stone-600">`)
		b.WriteString(html.EscapeString(item.Block.TypeName))
		b.WriteString(`</code>`)
	}

	if item.Block != nil {
		renderBlockDocs(&b, reqCtx, pm, item.Block)
	}

	// Attributes table
	if len(item.Attrs) > 0 {
		attrLabel := "Attributes"
		if item.Category != "Shortcode" && item.Category != "" {
			attrLabel = "Parameters"
		}
		b.WriteString(`<div class="mt-8"><h2 class="text-lg font-semibold text-stone-800 mb-3">`)
		b.WriteString(attrLabel)
		b.WriteString(`</h2>`)
		b.WriteString(`<div class="overflow-x-auto"><table class="w-full text-sm border-collapse">`)
		b.WriteString(`<thead><tr class="border-b-2 border-stone-200">`)
		b.WriteString(`<th class="text-left py-2 px-3 text-stone-600 font-semibold">Name</th>`)
		b.WriteString(`<th class="text-left py-2 px-3 text-stone-600 font-semibold">Type</th>`)
		b.WriteString(`<th class="text-left py-2 px-3 text-stone-600 font-semibold">Default</th>`)
		b.WriteString(`<th class="text-left py-2 px-3 text-stone-600 font-semibold">Description</th>`)
		b.WriteString(`</tr></thead><tbody>`)

		for _, attr := range item.Attrs {
			b.WriteString(`<tr class="border-b border-stone-100">`)

			b.WriteString(`<td class="py-2 px-3 font-mono text-xs whitespace-nowrap">`)
			if attr.Required {
				b.WriteString(`<span class="text-amber-800 font-semibold">`)
			} else {
				b.WriteString(`<span class="text-stone-700">`)
			}
			b.WriteString(html.EscapeString(attr.Name))
			b.WriteString(`</span>`)
			if attr.Required {
				b.WriteString(`<span class="text-amber-600 ml-1" title="Required">*</span>`)
			}
			b.WriteString(`</td>`)

			b.WriteString(`<td class="py-2 px-3 text-stone-500 text-xs">`)
			b.WriteString(html.EscapeString(attr.Type))
			b.WriteString(`</td>`)

			b.WriteString(`<td class="py-2 px-3 font-mono text-xs text-stone-400">`)
			if attr.Default != "" {
				b.WriteString(html.EscapeString(attr.Default))
			} else {
				b.WriteString(`—`)
			}
			b.WriteString(`</td>`)

			b.WriteString(`<td class="py-2 px-3 text-stone-600">`)
			b.WriteString(html.EscapeString(attr.Description))
			b.WriteString(`</td>`)

			b.WriteString(`</tr>`)
		}

		b.WriteString(`</tbody></table></div></div>`)
	}

	// Examples
	if len(item.Examples) > 0 {
		fullTypeName := "plugin:" + pluginName + ":" + item.Name

		b.WriteString(`<div class="mt-8"><h2 class="text-lg font-semibold text-stone-800 mb-3">Examples</h2>`)
		b.WriteString(`<div class="space-y-4">`)

		for _, ex := range item.Examples {
			b.WriteString(`<div class="border border-stone-200 rounded-lg overflow-hidden">`)

			if ex.Title != "" {
				b.WriteString(`<div class="bg-stone-50 px-4 py-2 border-b border-stone-200">`)
				b.WriteString(`<h3 class="text-sm font-medium text-stone-700">`)
				b.WriteString(html.EscapeString(ex.Title))
				b.WriteString(`</h3></div>`)
			}

			// Render live preview if example_data is provided and this is a shortcode
			if item.Category == "Shortcode" && ex.ExampleData != nil && pm != nil {
				if preview := renderExamplePreview(reqCtx, pm, pluginName, fullTypeName, ex); preview != "" {
					b.WriteString(`<div class="px-4 py-3 border-b border-stone-200 bg-stone-50/50">`)
					b.WriteString(`<div class="text-[10px] font-medium text-stone-400 uppercase tracking-wider mb-2">Preview</div>`)
					b.WriteString(`<div>`)
					b.WriteString(preview)
					b.WriteString(`</div></div>`)
				}
			}

			b.WriteString(`<pre class="p-4 text-xs font-mono text-stone-700 bg-white overflow-x-auto whitespace-pre-wrap">`)
			b.WriteString(html.EscapeString(ex.Code))
			b.WriteString(`</pre>`)

			if ex.Notes != "" {
				b.WriteString(`<div class="px-4 py-2 bg-amber-50 border-t border-amber-100 text-xs text-amber-800">`)
				b.WriteString(html.EscapeString(ex.Notes))
				b.WriteString(`</div>`)
			}

			b.WriteString(`</div>`)
		}

		b.WriteString(`</div></div>`)
	}

	// Notes
	if len(item.Notes) > 0 {
		b.WriteString(`<div class="mt-8"><h2 class="text-lg font-semibold text-stone-800 mb-3">Notes</h2>`)
		b.WriteString(`<ul class="list-disc list-inside space-y-1 text-sm text-stone-600">`)
		for _, note := range item.Notes {
			b.WriteString(`<li>`)
			b.WriteString(html.EscapeString(note))
			b.WriteString(`</li>`)
		}
		b.WriteString(`</ul></div>`)
	}

	// Prev / Next navigation
	if prev != nil || next != nil {
		b.WriteString(`<div class="flex justify-between mt-12 pt-4 border-t border-stone-200 text-sm">`)
		if prev != nil {
			fmt.Fprintf(&b, `<a href="/plugins/%s/docs/%s" class="text-amber-700 hover:underline">&larr; %s</a>`,
				html.EscapeString(pluginName), html.EscapeString(prev.Name), html.EscapeString(prev.Label))
		} else {
			b.WriteString(`<span></span>`)
		}
		if next != nil {
			fmt.Fprintf(&b, `<a href="/plugins/%s/docs/%s" class="text-amber-700 hover:underline">%s &rarr;</a>`,
				html.EscapeString(pluginName), html.EscapeString(next.Name), html.EscapeString(next.Label))
		} else {
			b.WriteString(`<span></span>`)
		}
		b.WriteString(`</div>`)
	}

	b.WriteString(`</div>`)
	return b.String()
}

func renderBlockDocs(b *strings.Builder, reqCtx context.Context, pm *PluginManager, bt *PluginBlockType) {
	// The preview is deliberately view-mode only. It has no persisted block or
	// note backing it, and is wrapped to prevent an author-supplied control from
	// attempting a state write against the synthetic block id.
	if pm != nil {
		if preview := renderBlockPreview(reqCtx, pm, bt); preview != "" {
			b.WriteString(`<div class="mt-8"><h2 class="text-lg font-semibold text-stone-800 mb-3">Preview</h2>`)
			b.WriteString(`<div class="border border-stone-200 rounded-lg overflow-hidden">`)
			b.WriteString(`<div class="px-4 py-2 bg-stone-50 border-b border-stone-200 text-xs text-stone-500">`)
			b.WriteString(`View mode with the registered defaults; interactive controls are disabled.</div>`)
			b.WriteString(`<div class="px-4 py-3 pointer-events-none" inert aria-disabled="true">`)
			b.WriteString(preview)
			b.WriteString(`</div></div></div>`)
		}
	}

	b.WriteString(`<div class="mt-8"><h2 class="text-lg font-semibold text-stone-800 mb-3">Defaults</h2>`)
	renderBlockDefaultJSON(b, "Content", bt.DefContent)
	renderBlockDefaultJSON(b, "State", bt.DefState)
	b.WriteString(`</div>`)
	renderBlockValidationDocs(b, bt)

	if len(bt.Filters.NoteTypeIDs) == 0 && len(bt.Filters.CategoryIDs) == 0 {
		return
	}
	b.WriteString(`<div class="mt-8"><h2 class="text-lg font-semibold text-stone-800 mb-3">Availability</h2>`)
	b.WriteString(`<p class="text-sm text-stone-600">This block is available only when all of its filters match the parent note.</p>`)
	b.WriteString(`<ul class="list-disc list-inside mt-2 space-y-1 text-sm text-stone-600">`)
	if len(bt.Filters.NoteTypeIDs) > 0 {
		b.WriteString(`<li>Note type IDs: <code class="font-mono text-xs">`)
		b.WriteString(html.EscapeString(formatBlockFilterIDs(bt.Filters.NoteTypeIDs)))
		b.WriteString(`</code></li>`)
	}
	if len(bt.Filters.CategoryIDs) > 0 {
		b.WriteString(`<li>Owning-group category IDs: <code class="font-mono text-xs">`)
		b.WriteString(html.EscapeString(formatBlockFilterIDs(bt.Filters.CategoryIDs)))
		b.WriteString(`</code></li>`)
	}
	b.WriteString(`</ul></div>`)
}

func renderBlockDefaultJSON(b *strings.Builder, label string, value json.RawMessage) {
	b.WriteString(`<h3 class="text-sm font-medium text-stone-700 mb-2">`)
	b.WriteString(html.EscapeString(label))
	b.WriteString(`</h3><pre class="mb-4 p-3 rounded bg-stone-100 text-xs font-mono text-stone-700 overflow-x-auto">`)
	b.WriteString(html.EscapeString(formatDefaultBlockJSON(value)))
	b.WriteString(`</pre>`)
}

func renderBlockValidationDocs(b *strings.Builder, bt *PluginBlockType) {
	if len(bt.ContentSchema) == 0 && len(bt.StateSchema) == 0 {
		return
	}
	b.WriteString(`<div class="mt-8"><h2 class="text-lg font-semibold text-stone-800 mb-3">Validation</h2>`)
	b.WriteString(`<p class="text-sm text-stone-600 mb-3">Content and state are validated against the registered JSON Schema. The schema records required fields, limits, patterns, and allowed shapes.</p>`)
	if len(bt.ContentSchema) > 0 {
		renderBlockDefaultJSON(b, "Content schema", bt.ContentSchema)
	}
	if len(bt.StateSchema) > 0 {
		renderBlockDefaultJSON(b, "State schema", bt.StateSchema)
	}
	b.WriteString(`</div>`)
}

func formatBlockFilterIDs(ids []uint) string {
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		parts = append(parts, fmt.Sprintf("%d", id))
	}
	return strings.Join(parts, ", ")
}
