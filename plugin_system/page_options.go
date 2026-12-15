package plugin_system

import (
	"fmt"
	"log"
	"math"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	lua "github.com/yuin/gopher-lua"
)

// pageOptions is the validated third argument of mah.page.
type pageOptions struct {
	title       string
	description string
	parent      string
	order       int
	menuSet     bool
	menu        bool // resolved: explicit value, or true when a title is set
	hideSidebar bool
}

const (
	pageTitleMaxRunes       = 80
	pageDescriptionMaxRunes = 280
	pageOrderLimit          = 1000
	pluginLabelMaxRunes     = 60
)

func hasControlRune(s string, allowNewline bool) bool {
	for _, r := range s {
		if allowNewline && r == '\n' {
			continue
		}
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

// validPluginLabel validates plugin.label. It returns the trimmed label, or
// "" and a warning text when the value is unusable.
func validPluginLabel(v lua.LValue) (string, string) {
	str, ok := v.(lua.LString)
	if !ok {
		return "", `ignoring plugin.label: it must be a string`
	}
	label := strings.TrimSpace(string(str))
	if n := utf8.RuneCountInString(label); n < 1 || n > pluginLabelMaxRunes {
		return "", fmt.Sprintf("ignoring plugin.label: it must be 1 to %d characters", pluginLabelMaxRunes)
	}
	if hasControlRune(label, false) {
		return "", "ignoring plugin.label: it must not contain control characters"
	}
	return label, ""
}

// parsePageOptions validates the options table of mah.page. It returns a
// non-empty message for the first violation, worded for L.ArgError(3, ...).
// Unknown keys are logged and ignored so existing plugins keep loading.
func parsePageOptions(tbl *lua.LTable, plugin, path string) (pageOptions, string) {
	var o pageOptions
	var unknown []string

	tbl.ForEach(func(k, _ lua.LValue) {
		key, ok := k.(lua.LString)
		if !ok {
			unknown = append(unknown, k.String())
			return
		}
		switch string(key) {
		case "title", "description", "order", "menu", "parent", "hide_sidebar":
		default:
			unknown = append(unknown, string(key))
		}
	})
	sort.Strings(unknown)
	for _, key := range unknown {
		log.Printf("[plugin] warning: %s: mah.page(%q): unknown option %q", plugin, path, key)
	}

	if v := tbl.RawGetString("title"); v != lua.LNil {
		str, ok := v.(lua.LString)
		if !ok {
			return o, `page option "title" must be a string`
		}
		title := strings.TrimSpace(string(str))
		if n := utf8.RuneCountInString(title); n < 1 || n > pageTitleMaxRunes {
			return o, fmt.Sprintf(`page option "title" must be 1 to %d characters`, pageTitleMaxRunes)
		}
		if hasControlRune(title, false) {
			return o, `page option "title" must not contain control characters`
		}
		o.title = title
	}

	if v := tbl.RawGetString("description"); v != lua.LNil {
		str, ok := v.(lua.LString)
		if !ok {
			return o, `page option "description" must be a string`
		}
		desc := strings.TrimSpace(string(str))
		if utf8.RuneCountInString(desc) > pageDescriptionMaxRunes {
			return o, fmt.Sprintf(`page option "description" must be at most %d characters`, pageDescriptionMaxRunes)
		}
		if hasControlRune(desc, true) {
			return o, `page option "description" must not contain control characters other than newlines`
		}
		o.description = strings.ReplaceAll(desc, "\n", " ")
	}

	if v := tbl.RawGetString("order"); v != lua.LNil {
		num, ok := v.(lua.LNumber)
		f := float64(num)
		if !ok || math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) || f < -pageOrderLimit || f > pageOrderLimit {
			return o, fmt.Sprintf(`page option "order" must be an integer between -%d and %d`, pageOrderLimit, pageOrderLimit)
		}
		o.order = int(f)
	}

	if v := tbl.RawGetString("menu"); v != lua.LNil {
		flag, ok := v.(lua.LBool)
		if !ok {
			return o, `page option "menu" must be a boolean`
		}
		o.menuSet = true
		o.menu = bool(flag)
	}

	if v := tbl.RawGetString("parent"); v != lua.LNil {
		str, ok := v.(lua.LString)
		if !ok {
			return o, `page option "parent" must be a string`
		}
		if !validPagePath.MatchString(string(str)) {
			return o, `page option "parent" must be a page path: letters, digits, hyphens, underscores and slashes`
		}
		o.parent = string(str)
	}

	if v := tbl.RawGetString("hide_sidebar"); v != lua.LNil {
		flag, ok := v.(lua.LBool)
		if !ok {
			return o, "hide_sidebar must be a boolean"
		}
		o.hideSidebar = bool(flag)
	}

	if o.menuSet && o.menu && o.title == "" {
		return o, `page option "menu" needs a "title"`
	}
	if !o.menuSet {
		o.menu = o.title != ""
	}
	if o.menu && o.parent != "" {
		return o, `a listed page cannot have a "parent"`
	}
	return o, ""
}
