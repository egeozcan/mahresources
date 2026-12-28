package plugin_system

import (
	"fmt"
	"math"
	"path"
	"regexp"
	"strconv"
	"strings"

	lua "github.com/yuin/gopher-lua"
)

const (
	maxMetaEditorPatternCount = 32
	maxMetaEditorPatternLen   = 128
	maxMetaEditorRegexLen     = 256
	maxMetaEditorAssetCount   = 16
	minMetaEditorPriority     = -1000
	maxMetaEditorPriority     = 1000
)

// PluginMetaEditorMatch describes automatic activation rules for a plugin
// metadata editor. All non-empty criteria are AND-joined; within list fields
// (except ObjectKeys, which requires all listed keys), any matching item passes.
// An empty match struct means the editor activates only via explicit x-editor.
type PluginMetaEditorMatch struct {
	Paths         []string `json:"paths,omitempty"`
	PathRegex     string   `json:"path_regex,omitempty"`
	EntityTypes   []string `json:"entity_types,omitempty"`
	CategoryIDs   []uint   `json:"category_ids,omitempty"`
	SchemaTypes   []string `json:"schema_types,omitempty"`
	SchemaFormats []string `json:"schema_formats,omitempty"`
	ObjectKeys    []string `json:"object_keys,omitempty"`
	ValueTypes    []string `json:"value_types,omitempty"`
}

// PluginMetaEditorUI controls how the host presents a custom metadata editor.
type PluginMetaEditorUI struct {
	Layout          string `json:"layout"`
	HideLabel       bool   `json:"hide_label,omitempty"`
	HideDescription bool   `json:"hide_description,omitempty"`
	AllowRawToggle  bool   `json:"allow_raw_toggle"`
	AccentColor     string `json:"accent_color,omitempty"`
	MinHeight       string `json:"min_height,omitempty"`
}

// PluginMetaEditor holds a plugin-defined custom metadata editor registration.
type PluginMetaEditor struct {
	PluginName  string
	EditorName  string // short name (e.g. "star-rating")
	TypeName    string // full namespaced: plugin:<pluginName>:<editorName>
	Label       string
	Description string
	Priority    int
	Match       PluginMetaEditorMatch
	UI          PluginMetaEditorUI
	Scripts     []string // validated /plugins/<pluginName>/public/... .js URLs
	Styles      []string // validated /plugins/<pluginName>/public/... .css URLs
	Render      *lua.LFunction
	State       *lua.LState
}

var (
	validMetaEditorTypeName    = regexp.MustCompile(`^[a-z][a-z0-9-]{0,49}$`)
	validMetaEditorScriptPath  = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_./-]*\.js$`)
	validMetaEditorStylePath   = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_./-]*\.css$`)
	validMetaEditorAccentColor = regexp.MustCompile(`^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)
	validMetaEditorMinHeight   = regexp.MustCompile(`^([1-9][0-9]{0,2})(px|rem|em)$`)
)

var allowedMetaEditorEntityTypes = map[string]bool{
	"resource": true,
	"note":     true,
	"group":    true,
}

var allowedMetaEditorSchemaTypes = map[string]bool{
	"string":  true,
	"number":  true,
	"integer": true,
	"boolean": true,
	"object":  true,
	"array":   true,
	"null":    true,
}

var allowedMetaEditorLayouts = map[string]bool{
	"":         true,
	"inline":   true,
	"full":     true,
	"card":     true,
	"seamless": true,
}

func defaultMetaEditorUI() PluginMetaEditorUI {
	return PluginMetaEditorUI{
		Layout:         "inline",
		AllowRawToggle: true,
	}
}

// parseMetaEditorTable parses a Lua table from mah.meta_editor({...}) into a PluginMetaEditor.
func parseMetaEditorTable(L *lua.LState, tbl *lua.LTable, pluginName string) (*PluginMetaEditor, error) {
	me := &PluginMetaEditor{
		PluginName: pluginName,
		UI:         defaultMetaEditorUI(),
	}

	// Required: type
	if v := tbl.RawGetString("type"); v == lua.LNil {
		return nil, fmt.Errorf("missing required field 'type'")
	} else if str, ok := v.(lua.LString); !ok {
		return nil, fmt.Errorf("'type' must be a string, got %s", v.Type())
	} else {
		raw := string(str)
		if !validMetaEditorTypeName.MatchString(raw) {
			return nil, fmt.Errorf("invalid type name %q: must match [a-z][a-z0-9-]{0,49}", raw)
		}
		me.EditorName = raw
		me.TypeName = "plugin:" + pluginName + ":" + raw
	}

	// Required: label
	if v := tbl.RawGetString("label"); v == lua.LNil {
		return nil, fmt.Errorf("missing required field 'label'")
	} else if str, ok := v.(lua.LString); !ok {
		return nil, fmt.Errorf("'label' must be a string, got %s", v.Type())
	} else {
		label := strings.TrimSpace(string(str))
		if label == "" {
			return nil, fmt.Errorf("'label' must not be empty")
		}
		me.Label = label
	}

	// Required: render
	if v := tbl.RawGetString("render"); v == lua.LNil {
		return nil, fmt.Errorf("missing required field 'render'")
	} else if fn, ok := v.(*lua.LFunction); !ok {
		return nil, fmt.Errorf("'render' must be a function")
	} else {
		me.Render = fn
	}

	// Optional: description
	if v := tbl.RawGetString("description"); v != lua.LNil {
		str, ok := v.(lua.LString)
		if !ok {
			return nil, fmt.Errorf("'description' must be a string, got %s", v.Type())
		}
		me.Description = string(str)
	}

	// Optional: priority
	if v := tbl.RawGetString("priority"); v != lua.LNil {
		num, ok := v.(lua.LNumber)
		if !ok {
			return nil, fmt.Errorf("'priority' must be an integer, got %s", v.Type())
		}
		f := float64(num)
		if math.IsNaN(f) || math.IsInf(f, 0) || math.Trunc(f) != f {
			return nil, fmt.Errorf("'priority' must be a finite integer")
		}
		if f < minMetaEditorPriority || f > maxMetaEditorPriority {
			return nil, fmt.Errorf("'priority' must be between %d and %d", minMetaEditorPriority, maxMetaEditorPriority)
		}
		me.Priority = int(f)
	}

	// Optional: match
	if v := tbl.RawGetString("match"); v != lua.LNil {
		matchTbl, ok := v.(*lua.LTable)
		if !ok {
			return nil, fmt.Errorf("'match' must be a table, got %s", v.Type())
		}
		m, err := parseMetaEditorMatch(matchTbl)
		if err != nil {
			return nil, err
		}
		me.Match = m
	}

	// Optional: ui
	if v := tbl.RawGetString("ui"); v != lua.LNil {
		uiTbl, ok := v.(*lua.LTable)
		if !ok {
			return nil, fmt.Errorf("'ui' must be a table, got %s", v.Type())
		}
		ui, err := parseMetaEditorUI(uiTbl, me.UI)
		if err != nil {
			return nil, err
		}
		me.UI = ui
	}

	// Optional: scripts
	if v := tbl.RawGetString("scripts"); v != lua.LNil {
		scripts, err := parseMetaEditorAssets(v, pluginName, "scripts", ".js", validMetaEditorScriptPath)
		if err != nil {
			return nil, err
		}
		me.Scripts = scripts
	}

	// Optional: styles
	if v := tbl.RawGetString("styles"); v != lua.LNil {
		styles, err := parseMetaEditorAssets(v, pluginName, "styles", ".css", validMetaEditorStylePath)
		if err != nil {
			return nil, err
		}
		me.Styles = styles
	}

	return me, nil
}

func parseMetaEditorMatch(tbl *lua.LTable) (PluginMetaEditorMatch, error) {
	var m PluginMetaEditorMatch
	var err error

	if v := tbl.RawGetString("paths"); v != lua.LNil {
		m.Paths, err = parseStringList(v, "match.paths", maxMetaEditorPatternCount, maxMetaEditorPatternLen, nil)
		if err != nil {
			return m, err
		}
	}

	if v := tbl.RawGetString("path_regex"); v != lua.LNil {
		str, ok := v.(lua.LString)
		if !ok {
			return m, fmt.Errorf("match.path_regex must be a string, got %s", v.Type())
		}
		raw := string(str)
		if raw != "" {
			if err := validatePortablePathRegex(raw); err != nil {
				return m, fmt.Errorf("invalid match.path_regex: %w", err)
			}
			m.PathRegex = raw
		}
	}

	if v := tbl.RawGetString("entity_types"); v != lua.LNil {
		m.EntityTypes, err = parseStringList(v, "match.entity_types", 8, 32, allowedMetaEditorEntityTypes)
		if err != nil {
			return m, err
		}
	}

	if v := tbl.RawGetString("category_ids"); v != lua.LNil {
		idTbl, ok := v.(*lua.LTable)
		if !ok {
			return m, fmt.Errorf("match.category_ids must be an array of ids, got %s", v.Type())
		}
		ids, err := collectFilterIDs(nil, idTbl, "match.category_ids")
		if err != nil {
			return m, err
		}
		m.CategoryIDs = ids
	}

	if v := tbl.RawGetString("schema_types"); v != lua.LNil {
		m.SchemaTypes, err = parseStringList(v, "match.schema_types", 16, 32, allowedMetaEditorSchemaTypes)
		if err != nil {
			return m, err
		}
	}

	if v := tbl.RawGetString("schema_formats"); v != lua.LNil {
		m.SchemaFormats, err = parseStringList(v, "match.schema_formats", maxMetaEditorPatternCount, 64, nil)
		if err != nil {
			return m, err
		}
	}

	if v := tbl.RawGetString("object_keys"); v != lua.LNil {
		m.ObjectKeys, err = parseStringList(v, "match.object_keys", maxMetaEditorPatternCount, 128, nil)
		if err != nil {
			return m, err
		}
	}

	if v := tbl.RawGetString("value_types"); v != lua.LNil {
		m.ValueTypes, err = parseStringList(v, "match.value_types", 16, 32, allowedMetaEditorSchemaTypes)
		if err != nil {
			return m, err
		}
	}

	return m, nil
}

func parseMetaEditorUI(tbl *lua.LTable, defaults PluginMetaEditorUI) (PluginMetaEditorUI, error) {
	ui := defaults

	if v := tbl.RawGetString("layout"); v != lua.LNil {
		str, ok := v.(lua.LString)
		if !ok {
			return ui, fmt.Errorf("ui.layout must be a string, got %s", v.Type())
		}
		layout := string(str)
		if !allowedMetaEditorLayouts[layout] {
			return ui, fmt.Errorf("invalid ui.layout %q: must be one of inline, full, card, seamless", layout)
		}
		if layout == "" {
			layout = "inline"
		}
		ui.Layout = layout
	}

	if v := tbl.RawGetString("hide_label"); v != lua.LNil {
		b, ok := v.(lua.LBool)
		if !ok {
			return ui, fmt.Errorf("ui.hide_label must be a boolean, got %s", v.Type())
		}
		ui.HideLabel = bool(b)
	}

	if v := tbl.RawGetString("hide_description"); v != lua.LNil {
		b, ok := v.(lua.LBool)
		if !ok {
			return ui, fmt.Errorf("ui.hide_description must be a boolean, got %s", v.Type())
		}
		ui.HideDescription = bool(b)
	}

	if v := tbl.RawGetString("allow_raw_toggle"); v != lua.LNil {
		b, ok := v.(lua.LBool)
		if !ok {
			return ui, fmt.Errorf("ui.allow_raw_toggle must be a boolean, got %s", v.Type())
		}
		ui.AllowRawToggle = bool(b)
	}

	if v := tbl.RawGetString("accent_color"); v != lua.LNil {
		str, ok := v.(lua.LString)
		if !ok {
			return ui, fmt.Errorf("ui.accent_color must be a string, got %s", v.Type())
		}
		color := strings.TrimSpace(string(str))
		if color != "" && !validMetaEditorAccentColor.MatchString(color) {
			return ui, fmt.Errorf("invalid ui.accent_color %q: expected #RGB or #RRGGBB hex", color)
		}
		ui.AccentColor = color
	}

	if v := tbl.RawGetString("min_height"); v != lua.LNil {
		str, ok := v.(lua.LString)
		if !ok {
			return ui, fmt.Errorf("ui.min_height must be a string, got %s", v.Type())
		}
		mh := strings.TrimSpace(string(str))
		if mh != "" {
			if err := validateMetaEditorMinHeight(mh); err != nil {
				return ui, err
			}
		}
		ui.MinHeight = mh
	}

	if ui.Layout == "" {
		ui.Layout = "inline"
	}

	return ui, nil
}

func validateMetaEditorMinHeight(mh string) error {
	m := validMetaEditorMinHeight.FindStringSubmatch(mh)
	if m == nil {
		return fmt.Errorf("invalid ui.min_height %q: expected bounded px, rem, or em length", mh)
	}
	val, err := strconv.Atoi(m[1])
	if err != nil {
		return fmt.Errorf("invalid ui.min_height %q", mh)
	}
	unit := m[2]
	if unit == "px" && val > 600 {
		return fmt.Errorf("invalid ui.min_height %q: px value must be <= 600", mh)
	}
	if (unit == "rem" || unit == "em") && val > 40 {
		return fmt.Errorf("invalid ui.min_height %q: %s value must be <= 40", mh, unit)
	}
	return nil
}

func parseMetaEditorAssets(v lua.LValue, pluginName, field, ext string, pattern *regexp.Regexp) ([]string, error) {
	list, ok := v.(*lua.LTable)
	if !ok {
		return nil, fmt.Errorf("'%s' must be an array of relative %s paths", field, ext)
	}
	var out []string
	var parseErr error
	list.ForEach(func(key, value lua.LValue) {
		if parseErr != nil {
			return
		}
		index, indexed := key.(lua.LNumber)
		asset, isString := value.(lua.LString)
		if !indexed || index != lua.LNumber(len(out)+1) || !isString {
			parseErr = fmt.Errorf("'%s' must be an array of relative %s paths", field, ext)
			return
		}
		if len(out) >= maxMetaEditorAssetCount {
			parseErr = fmt.Errorf("'%s' may declare at most %d files", field, maxMetaEditorAssetCount)
			return
		}
		raw := string(asset)
		if !pattern.MatchString(raw) || path.Clean(raw) != raw || strings.HasPrefix(raw, "/") || strings.Contains(raw, "../") || strings.Contains(raw, "\\") {
			parseErr = fmt.Errorf("invalid %s entry %q: expected a relative %s path within the plugin public directory", field, raw, ext)
			return
		}
		out = append(out, "/plugins/"+pluginName+"/public/"+raw)
	})
	if parseErr != nil {
		return nil, parseErr
	}
	return out, nil
}

func parseStringList(v lua.LValue, field string, maxItems, maxLen int, allowed map[string]bool) ([]string, error) {
	list, ok := v.(*lua.LTable)
	if !ok {
		return nil, fmt.Errorf("%s must be an array of strings, got %s", field, v.Type())
	}
	var out []string
	var parseErr error
	list.ForEach(func(key, value lua.LValue) {
		if parseErr != nil {
			return
		}
		index, indexed := key.(lua.LNumber)
		str, isString := value.(lua.LString)
		if !indexed || index != lua.LNumber(len(out)+1) || !isString {
			parseErr = fmt.Errorf("%s must be an array of strings", field)
			return
		}
		if len(out) >= maxItems {
			parseErr = fmt.Errorf("%s may contain at most %d entries", field, maxItems)
			return
		}
		raw := string(str)
		if raw == "" || len(raw) > maxLen {
			parseErr = fmt.Errorf("%s entries must be non-empty and at most %d bytes", field, maxLen)
			return
		}
		if allowed != nil && !allowed[raw] {
			parseErr = fmt.Errorf("%s contains unsupported value %q", field, raw)
			return
		}
		out = append(out, raw)
	})
	if parseErr != nil {
		return nil, parseErr
	}
	return out, nil
}

// validatePortablePathRegex checks that pattern compiles in Go RE2 AND uses only
// the portable subset that the browser's compilePattern (ECMAScript RegExp + an
// optional single leading (?i)) can execute with identical semantics.
func validatePortablePathRegex(pattern string) error {
	if len(pattern) > maxMetaEditorRegexLen {
		return fmt.Errorf("pattern exceeds %d bytes", maxMetaEditorRegexLen)
	}
	if _, err := regexp.Compile(pattern); err != nil {
		return err
	}

	rest := strings.TrimPrefix(pattern, "(?i)")
	inClass := false
	escaped := false
	for i := 0; i < len(rest); i++ {
		ch := rest[i]
		if escaped {
			if ch == 'A' || ch == 'z' {
				return fmt.Errorf("Go-only anchor \\%c is not supported in browser regexes", ch)
			}
			escaped = false
			continue
		}
		if ch == '\\' {
			escaped = true
			continue
		}
		if inClass {
			if ch == '[' && i+1 < len(rest) && rest[i+1] == ':' {
				return fmt.Errorf("POSIX character classes [[:...:]] are not supported in browser regexes")
			}
			if ch == ']' {
				inClass = false
			}
			continue
		}
		if ch == '[' {
			inClass = true
			continue
		}
		if ch == '(' && i+1 < len(rest) && rest[i+1] == '?' {
			// Only plain non-capturing groups (?:...) are portable here; Go-only
			// inline flags (?m), (?s), (?U), mid-pattern (?i), (?i:...), and
			// Go named captures (?P<...>) are rejected.
			if i+2 >= len(rest) || rest[i+2] != ':' {
				return fmt.Errorf("unsupported group syntax near position %d; only optional leading (?i) and (?:...) are portable", i)
			}
		}
	}
	return nil
}
