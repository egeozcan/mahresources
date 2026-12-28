package plugin_system

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"time"

	lua "github.com/yuin/gopher-lua"
)

const luaMetaEditorRenderTimeout = 5 * time.Second

// ErrMetaEditorNotFound is returned when the requested metadata editor is not
// registered or does not belong to the named plugin.
var ErrMetaEditorNotFound = errors.New("meta editor not found")

// MetaEditorRenderContext holds all context passed to a metadata editor's Lua
// render function. Like DisplayRenderContext, entity and value fields arrive
// from the browser and must not be treated as proof of write authorization.
type MetaEditorRenderContext struct {
	Value         any            `json:"value"`
	Schema        map[string]any `json:"schema"`
	FieldPath     string         `json:"field_path"`
	FieldLabel    string         `json:"field_label"`
	Required      bool           `json:"required"`
	Concrete      bool           `json:"concrete"`
	EntityType    string         `json:"entity_type"`
	EntityID      uint           `json:"entity_id"`
	CategoryID    uint           `json:"category_id"`
	Meta          map[string]any `json:"meta"`
	Mode          string         `json:"mode"`
	EditorID      string         `json:"editor_id"`
	FieldID       string         `json:"field_id"`
	LabelID       string         `json:"label_id"`
	DescriptionID string         `json:"description_id"`
	ErrorID       string         `json:"error_id"`
	Settings      map[string]any `json:"settings"`
}

// MetaEditorRenderResult is returned by RenderMetaEditor after an authorized
// plugin render succeeds.
type MetaEditorRenderResult struct {
	HTML     string             `json:"html"`
	Scripts  []string           `json:"scripts,omitempty"`
	Styles   []string           `json:"styles,omitempty"`
	UI       PluginMetaEditorUI `json:"ui"`
	ReadOnly bool               `json:"read_only,omitempty"`
}

// RenderMetaEditor executes the Lua render function for a plugin metadata
// editor and returns its rendered HTML, ordered asset URLs, and effective UI.
func (pm *PluginManager) RenderMetaEditor(reqCtx context.Context, pluginName, fullTypeName string, ctx MetaEditorRenderContext) (*MetaEditorRenderResult, error) {
	if pm.closed.Load() {
		return nil, fmt.Errorf("plugin manager is closed")
	}

	me := pm.GetPluginMetaEditor(fullTypeName)
	if me == nil || me.PluginName != pluginName || me.Render == nil {
		return nil, fmt.Errorf("%w: %q", ErrMetaEditorNotFound, fullTypeName)
	}

	L := me.State
	mu, err := pm.lockVMForRequest(reqCtx, L, pluginName)
	if err != nil {
		return nil, err
	}
	defer mu.Unlock()

	canWrite := shortcodeCanWrite(reqCtx)
	mode := ctx.Mode
	if mode == "" {
		mode = "schema"
	}

	schemaMap := ctx.Schema
	if schemaMap == nil {
		schemaMap = map[string]any{}
	}
	metaMap := ctx.Meta
	if metaMap == nil {
		metaMap = map[string]any{}
	}
	settingsMap := ctx.Settings
	if settingsMap == nil {
		settingsMap = map[string]any{}
	}

	ctxData := map[string]any{
		"value":          ctx.Value,
		"schema":         schemaMap,
		"field_path":     ctx.FieldPath,
		"field_label":    ctx.FieldLabel,
		"required":       ctx.Required,
		"concrete":       ctx.Concrete,
		"entity_type":    ctx.EntityType,
		"entity_id":      float64(ctx.EntityID),
		"category_id":    float64(ctx.CategoryID),
		"meta":           metaMap,
		"mode":           mode,
		"editor_id":      ctx.EditorID,
		"field_id":       ctx.FieldID,
		"label_id":       ctx.LabelID,
		"description_id": ctx.DescriptionID,
		"error_id":       ctx.ErrorID,
		"can_write":      canWrite,
		"read_only":      !canWrite,
		"settings":       settingsMap,
	}

	tbl := goToLuaTable(L, ctxData)

	timeoutCtx, cancel := context.WithTimeout(vmParentContext(reqCtx), luaMetaEditorRenderTimeout)
	L.SetContext(timeoutCtx)

	err = L.CallByParam(lua.P{
		Fn:      me.Render,
		NRet:    1,
		Protect: true,
	}, tbl)

	L.RemoveContext()
	cancel()

	if err != nil {
		err = pm.pluginCallError(pluginName, "meta editor render error", err)
		log.Printf("[plugin] warning: meta editor render %q/%q returned error: %v", pluginName, fullTypeName, err)
		return nil, err
	}

	ret := L.Get(-1)
	L.Pop(1)

	effectiveUI := me.UI
	var htmlStr string

	switch v := ret.(type) {
	case lua.LString:
		htmlStr = string(v)
	case *lua.LTable:
		rawHTML := v.RawGetString("html")
		str, ok := rawHTML.(lua.LString)
		if !ok {
			return nil, fmt.Errorf("meta editor %q render table must include string field 'html'", fullTypeName)
		}
		htmlStr = string(str)
		if rawUI := v.RawGetString("ui"); rawUI != lua.LNil {
			uiTbl, ok := rawUI.(*lua.LTable)
			if !ok {
				return nil, fmt.Errorf("meta editor %q render table 'ui' must be a table, got %s", fullTypeName, rawUI.Type())
			}
			overrideUI, uiErr := parseMetaEditorUI(uiTbl, effectiveUI)
			if uiErr != nil {
				return nil, fmt.Errorf("meta editor %q invalid dynamic ui override: %w", fullTypeName, uiErr)
			}
			effectiveUI = overrideUI
		}
	default:
		return nil, fmt.Errorf("meta editor %q render function must return a string or table, got %s", fullTypeName, ret.Type())
	}

	return &MetaEditorRenderResult{
		HTML:     htmlStr,
		Scripts:  append([]string(nil), me.Scripts...),
		Styles:   append([]string(nil), me.Styles...),
		UI:       effectiveUI,
		ReadOnly: !canWrite,
	}, nil
}

// GetMetaEditors returns all plugin-registered metadata editors in
// deterministic TypeName order.
func (pm *PluginManager) GetMetaEditors() []*PluginMetaEditor {
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	var result []*PluginMetaEditor
	for _, editors := range pm.metaEditors {
		result = append(result, editors...)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].TypeName < result[j].TypeName
	})
	return result
}

// GetPluginMetaEditor returns a specific plugin metadata editor by full name, or nil.
func (pm *PluginManager) GetPluginMetaEditor(fullTypeName string) *PluginMetaEditor {
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	for _, editors := range pm.metaEditors {
		for _, me := range editors {
			if me.TypeName == fullTypeName {
				return me
			}
		}
	}
	return nil
}
