package plugin_system

import (
	"fmt"
	"log"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// NavEntry is one destination in a plugin's navigation: a listed page or a
// mah.menu link, or the generated Documentation entry.
type NavEntry struct {
	Title       string
	Description string
	URL         string
	// Path is the page path relative to the plugin ("reports/monthly").
	Path   string
	IsDocs bool
	// MenuListed marks a Documentation entry that a mah.menu link to "docs"
	// listed: the author put it in navigation, so the Plugins menu keeps it.
	MenuListed bool

	order int
	seq   uint64
}

// PluginNav is everything the navigation surfaces know about one plugin.
type PluginNav struct {
	Name        string
	Label       string
	Description string
	Version     string
	HomeURL     string
	Entries     []NavEntry
	// HasDocs is true when the generated documentation index is reachable at
	// docs, which is the case when the plugin documents something and has not
	// registered its own docs page.
	HasDocs      bool
	HasIndexPage bool
}

// PageKind says what a path under /plugins/<name> resolves to.
type PageKind int

const (
	PageKindPage     PageKind = iota // a registered, listed page
	PageKindContext                  // a registered page that is not listed
	PageKindIndex                    // the registered "index" page, at "" or "index"
	PageKindDocs                     // the generated docs index
	PageKindDocsItem                 // a generated docs detail page
	PageKindHome                     // the generated plugin home
)

// ResolvedPage is a consistent snapshot of how one request path resolves,
// taken under a single read lock.
type ResolvedPage struct {
	Kind        PageKind
	Path        string
	Title       string
	Description string
	HideSidebar bool
	// Parent is the entry a context page hangs under (its breadcrumb crumb),
	// or the Documentation entry for a docs detail page. Nil when none.
	Parent *NavEntry
	Nav    PluginNav
	// Current indexes Nav.Entries, or is -1 when no entry is current.
	Current int
}

// DisplayName is the label when the plugin declares one, else its name.
func (p PluginInfo) DisplayName() string {
	if p.Label != "" {
		return p.Label
	}
	return p.Name
}

// derivedPageTitle builds a title from a path when the author gave none:
// "reports/monthly-sales" becomes "Reports / monthly sales". Spaces left at
// the ends of a segment ("_internal") are trimmed; a segment made only of
// "-" and "_" stays as written.
func derivedPageTitle(path string) string {
	segments := strings.Split(path, "/")
	for i, raw := range segments {
		seg := strings.TrimSpace(strings.NewReplacer("-", " ", "_", " ").Replace(raw))
		if seg == "" {
			seg = raw
		}
		if i == 0 {
			r, size := utf8.DecodeRuneInString(seg)
			seg = string(unicode.ToUpper(r)) + seg[size:]
		}
		segments[i] = seg
	}
	return strings.Join(segments, " / ")
}

// menuLabel collapses whitespace and drops control characters in a mah.menu
// label, falling back to the derived title when nothing is left.
func menuLabel(label, path string) string {
	cleaned := strings.Join(strings.FieldsFunc(label, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}), " ")
	if cleaned == "" {
		return derivedPageTitle(path)
	}
	return cleaned
}

func pluginPageURL(name, path string) string {
	if path == "index" {
		return "/plugins/" + name
	}
	return "/plugins/" + name + "/" + path
}

// hasGeneratedDocsLocked reports whether the plugin documents anything. It is
// collectDocItems without building the items. pm.mu must be held.
func (pm *PluginManager) hasGeneratedDocsLocked(name string) bool {
	for _, sc := range pm.shortcodes[name] {
		if sc.Description != "" {
			return true
		}
	}
	for _, d := range pm.docs[name] {
		if d.Description != "" {
			return true
		}
	}
	for _, bt := range pm.blockTypes[name] {
		if bt.Description != "" {
			return true
		}
	}
	return false
}

// navLocked computes a plugin's navigation from the in-memory registrations.
// There is no cache, so it cannot be stale. pm.mu must be held for reading.
func (pm *PluginManager) navLocked(info PluginInfo) PluginNav {
	name := info.Name
	pages := pm.pages[name]
	nav := PluginNav{
		Name:         name,
		Label:        info.DisplayName(),
		Description:  info.Description,
		Version:      info.Version,
		HomeURL:      "/plugins/" + name,
		HasIndexPage: pages != nil && pageExists(pages, "index"),
	}

	// mah.menu calls, merged by path: the last label wins and the lowest
	// sequence number is kept.
	type menuMerge struct {
		label string
		seq   uint64
	}
	var menus map[string]menuMerge
	prefix := "/plugins/" + name + "/"
	for _, m := range pm.menuItems {
		if m.PluginName != name || !strings.HasPrefix(m.FullPath, prefix) {
			continue
		}
		if menus == nil {
			menus = make(map[string]menuMerge)
		}
		path := m.FullPath[len(prefix):]
		cur, ok := menus[path]
		if !ok || m.seq < cur.seq {
			cur.seq = m.seq
		}
		cur.label = menuLabel(m.Label, path)
		menus[path] = cur
	}

	entries := make([]NavEntry, 0, len(pages)+len(menus)+1)
	for path, p := range pages {
		m, menued := menus[path]
		if !p.menu && !menued {
			continue
		}
		e := NavEntry{Title: p.title, Description: p.description, URL: pluginPageURL(name, path), Path: path, order: p.order, seq: p.seq}
		if e.Title == "" {
			if menued {
				e.Title = m.label
			} else {
				e.Title = derivedPageTitle(path)
			}
		}
		if menued && m.seq < e.seq {
			e.seq = m.seq
		}
		entries = append(entries, e)
	}
	for path, m := range menus {
		if _, isPage := pages[path]; isPage {
			continue
		}
		entries = append(entries, NavEntry{Title: m.label, URL: prefix + path, Path: path, seq: m.seq})
	}
	slices.SortFunc(entries, func(a, b NavEntry) int {
		if a.order != b.order {
			return a.order - b.order
		}
		switch {
		case a.seq < b.seq:
			return -1
		case a.seq > b.seq:
			return 1
		}
		return 0
	})

	if !pageExists(pages, "docs") && pm.hasGeneratedDocsLocked(name) {
		nav.HasDocs = true
		// A mah.menu link to "docs" is the Documentation entry: it keeps the
		// link's label and position instead of adding a second entry.
		linked := false
		for i := range entries {
			if entries[i].Path == "docs" {
				entries[i].IsDocs = true
				entries[i].MenuListed = true
				linked = true
			}
		}
		if !linked {
			entries = append(entries, NavEntry{Title: "Documentation", URL: "/plugins/" + name + "/docs", Path: "docs", IsDocs: true})
		}
	}
	nav.Entries = entries
	return nav
}

// HasHome reports whether /plugins/<name> answers: the plugin registered an
// index page, or it has entries for the generated home to list.
func (n PluginNav) HasHome() bool {
	return n.HasIndexPage || len(n.Entries) > 0
}

func pageExists(pages map[string]pageEntry, path string) bool {
	_, ok := pages[path]
	return ok
}

// PluginNav returns the navigation of one enabled plugin. The bool is false
// when the plugin is not enabled.
func (pm *PluginManager) PluginNav(name string) (PluginNav, bool) {
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	for _, info := range pm.plugins {
		if info.Name == name {
			return pm.navLocked(info), true
		}
	}
	return PluginNav{}, false
}

// AllPluginNav returns the navigation of every enabled plugin that has at
// least one entry or generated docs, sorted by label (case-insensitive), then
// name.
func (pm *PluginManager) AllPluginNav() []PluginNav {
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	result := make([]PluginNav, 0, len(pm.plugins))
	for _, info := range pm.plugins {
		nav := pm.navLocked(info)
		if len(nav.Entries) > 0 {
			result = append(result, nav)
		}
	}
	sort.SliceStable(result, func(i, j int) bool {
		a, b := strings.ToLower(result[i].Label), strings.ToLower(result[j].Label)
		if a != b {
			return a < b
		}
		return result[i].Name < result[j].Name
	})
	return result
}

// ResolvePluginPage resolves a path under /plugins/<name> against one
// consistent snapshot. The bool is false when the plugin is not enabled or the
// path is nothing the plugin serves.
func (pm *PluginManager) ResolvePluginPage(name, path string) (ResolvedPage, bool) {
	pm.mu.RLock()
	defer pm.mu.RUnlock()

	var info PluginInfo
	found := false
	for _, p := range pm.plugins {
		if p.Name == name {
			info, found = p, true
			break
		}
	}
	if !found {
		return ResolvedPage{}, false
	}
	nav := pm.navLocked(info)
	pages := pm.pages[name]
	res := ResolvedPage{Path: path, Nav: nav, Current: -1}

	entryIndex := func(p string) int {
		for i, e := range nav.Entries {
			if e.Path == p {
				return i
			}
		}
		return -1
	}
	docsIndex := func() int {
		for i, e := range nav.Entries {
			if e.IsDocs {
				return i
			}
		}
		return entryIndex("docs")
	}

	if path == "" && !nav.HasIndexPage {
		if len(nav.Entries) == 0 {
			return ResolvedPage{}, false
		}
		res.Kind = PageKindHome
		res.Title = nav.Label
		res.Description = nav.Description
		return res, true
	}
	if path == "" {
		path = "index"
	}

	if p, ok := pages[path]; ok {
		res.HideSidebar = p.hideSidebar
		res.Description = p.description
		res.Title = p.title
		idx := entryIndex(path)
		if res.Title == "" {
			if idx >= 0 {
				res.Title = nav.Entries[idx].Title
			} else {
				res.Title = derivedPageTitle(path)
			}
		}
		switch {
		case path == "index":
			res.Kind = PageKindIndex
			res.Current = idx
		case idx >= 0:
			res.Kind = PageKindPage
			res.Current = idx
		default:
			res.Kind = PageKindContext
			if pi := contextParent(nav.Entries, path, p.parent); pi >= 0 {
				parent := nav.Entries[pi]
				res.Parent = &parent
				res.Current = pi
			}
		}
		return res, true
	}

	if path == "docs" && nav.HasDocs {
		res.Kind = PageKindDocs
		res.Title = "Documentation"
		res.Current = docsIndex()
		if res.Current >= 0 {
			res.Title = nav.Entries[res.Current].Title
		}
		return res, true
	}
	if strings.HasPrefix(path, "docs/") {
		item := strings.TrimPrefix(path, "docs/")
		for _, d := range pm.collectDocItems(name) {
			if d.Name != item {
				continue
			}
			res.Kind = PageKindDocsItem
			res.Title = d.Label
			if res.Title == "" {
				res.Title = d.Name
			}
			res.Current = docsIndex()
			if res.Current >= 0 {
				parent := nav.Entries[res.Current]
				res.Parent = &parent
			}
			return res, true
		}
	}
	return ResolvedPage{}, false
}

// contextParent picks the entry a context page hangs under: its declared
// parent when that names a listed entry, else the longest listed path that is
// a "/"-prefix of the page's path. It returns -1 when neither exists.
func contextParent(entries []NavEntry, path, declared string) int {
	best, bestLen := -1, -1
	for i, e := range entries {
		if e.IsDocs || e.Path == path {
			continue
		}
		if declared != "" && e.Path == declared {
			return i
		}
		if strings.HasPrefix(path, e.Path+"/") && len(e.Path) > bestLen {
			best, bestLen = i, len(e.Path)
		}
	}
	return best
}

// logPageNotices writes the advisory notices about a plugin's pages after its
// init() returned. They are not authoritative: parents and titles are resolved
// at render time, so a page registered after init is simply not mentioned.
func (pm *PluginManager) logPageNotices(name string) {
	for _, line := range pm.pageNotices(name) {
		log.Print(line)
	}
}

func (pm *PluginManager) pageNotices(name string) []string {
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	pages := pm.pages[name]
	if len(pages) == 0 {
		return nil
	}
	nav := pm.navLocked(PluginInfo{Name: name})
	var notices []string

	paths := make([]string, 0, len(pages))
	for p := range pages {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	var hidden []string
	for _, p := range paths {
		e := pages[p]
		listed := false
		for _, ne := range nav.Entries {
			if ne.Path == p {
				listed = true
				break
			}
		}
		// An untitled index page is the plugin's home, reached at
		// /plugins/<name>, so it is not an unoffered page.
		if !listed && e.title == "" && p != "index" {
			hidden = append(hidden, p)
		}
		if !listed && e.parent != "" {
			if pi := contextParent(nav.Entries, p, e.parent); pi < 0 || nav.Entries[pi].Path != e.parent {
				fallback := "none"
				if pi >= 0 {
					fallback = nav.Entries[pi].Path
				}
				notices = append(notices, fmt.Sprintf(
					"[plugin] warning: %s: page %q names parent %q, which is not a listed page; using %q",
					name, p, e.parent, fallback))
			}
		}
	}
	if len(hidden) > 0 {
		notices = append(notices, fmt.Sprintf(
			"[plugin] %s: pages not offered in navigation (no title and no mah.menu): %s",
			name, strings.Join(hidden, ", ")))
	}
	listedCount := 0
	for _, ne := range nav.Entries {
		if !ne.IsDocs || ne.MenuListed {
			listedCount++
		}
	}
	if listedCount == 0 {
		notices = append(notices, fmt.Sprintf(
			"[plugin] %s: no page is listed in navigation; its pages are reachable only by link", name))
	}
	return notices
}
