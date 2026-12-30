package plugin_system

import (
	"fmt"
	"math"
	"slices"
	"strings"

	lua "github.com/yuin/gopher-lua"
)

// ActionOptionGroup groups related select options under a labeled <optgroup>.
type ActionOptionGroup struct {
	Label   string   `json:"label"`
	Options []string `json:"options"`
}

// ActionParam describes a single parameter for a plugin action.
//
// ShowWhen, when set, gates the param's visibility: the param applies only if
// every key in the map equals the submitted value for that key (AND-joined
// equality; an array-valued expectation means "one of"). Hidden params are
// skipped during required-field validation and their submitted values are
// dropped. The map is plumbed verbatim to the frontend, which interprets it
// identically — see isParamVisible in src/components/pluginActionModal.js.
type ActionParam struct {
	Name     string `json:"name"`
	Type     string `json:"type"` // text, textarea, number, select, boolean, hidden, info, entity_ref
	Label    string `json:"label"`
	Required bool   `json:"required"`
	// Default is the parameter's default value. For most types any matching
	// value is accepted; for Type=="entity_ref" it must be one of
	// "trigger" | "selection" | "both" | "" (omitting the field defaults to "trigger").
	Default      any                 `json:"default,omitempty"`
	Options      []string            `json:"options,omitempty"`
	OptionLabels map[string]string   `json:"option_labels,omitempty"`
	OptionGroups []ActionOptionGroup `json:"option_groups,omitempty"`
	Min          *float64            `json:"min,omitempty"`
	Max          *float64            `json:"max,omitempty"`
	Step         *float64            `json:"step,omitempty"`
	ShowWhen     map[string]any      `json:"show_when,omitempty"`
	Description  string              `json:"description,omitempty"`
	Entity       string              `json:"entity,omitempty"`  // "resource" | "note" | "group" — required when Type=="entity_ref"
	Multi        bool                `json:"multi,omitempty"`   // false → single ID; true → array of IDs
	Filters      *ActionFilter       `json:"filters,omitempty"` // nil = inherit action.Filters
}

// isComparableShowWhenValue reports whether a show_when expectation is a shape
// paramValuesEqual can actually compare: a scalar, or an array of scalars
// meaning "one of". Anything else (a nested table) would silently never match,
// so it is rejected at load rather than at the first run.
func isComparableShowWhenValue(v any) bool {
	switch value := v.(type) {
	case string, bool, float64, float32, int, int64, uint, nil:
		return true
	case []any:
		for _, item := range value {
			switch item.(type) {
			case string, bool, float64, float32, int, int64, uint:
			default:
				return false
			}
		}
		return true
	default:
		return false
	}
}

// showWhenExpectationsEqual reports whether two show_when expectations state
// the same condition. Arrays are compared as sets, so {"a","b"} and {"b","a"}
// are the same "one of".
func showWhenExpectationsEqual(a, b any) bool {
	aList, aIsList := a.([]any)
	bList, bIsList := b.([]any)
	if aIsList != bIsList {
		return false
	}
	if !aIsList {
		return paramValuesEqual(a, b)
	}
	if len(aList) != len(bList) {
		return false
	}
	for _, want := range aList {
		found := false
		for _, got := range bList {
			if paramValuesEqual(want, got) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// ActionFilter restricts which entities an action applies to.
type ActionFilter struct {
	ContentTypes []string `json:"content_types,omitempty"`
	CategoryIDs  []uint   `json:"category_ids,omitempty"`
	NoteTypeIDs  []uint   `json:"note_type_ids,omitempty"`
}

// ActionRegistration represents a plugin-contributed action.
type ActionRegistration struct {
	PluginName  string        `json:"plugin_name"`
	ID          string        `json:"id"`
	Label       string        `json:"label"`
	Description string        `json:"description,omitempty"`
	Icon        string        `json:"icon,omitempty"`
	Entity      string        `json:"entity"` // resource, note, group
	Placement   []string      `json:"placement"`
	Filters     ActionFilter  `json:"filters,omitempty"` // omitempty works because nil slices keep ActionFilter at zero value; avoid initializing empty slices
	Params      []ActionParam `json:"params,omitempty"`
	Async       bool          `json:"async,omitempty"`
	Confirm     string        `json:"confirm,omitempty"`
	BulkMax     int           `json:"bulk_max,omitempty"`
	// Retryable is the author's explicit declaration that re-running this action
	// with the same entity and parameters is safe. It is off by default, and it is
	// deliberately a declaration rather than a guess: the host cannot know whether
	// arbitrary Lua is idempotent, so a Retry of an undeclared action would be a
	// second execution of side effects nobody said could be repeated. The host
	// enforces it by only ever advertising a Retry for an action that declares it.
	Retryable bool `json:"retryable,omitempty"`
	// Cancellable is the author's explicit declaration that stopping this
	// action's async handler partway is safe: the handler may end between any two
	// of its Lua instructions, and whatever it did before that is left as it is.
	// It is off by default for the reason Retryable is. A Job whose handler has
	// not started yet can always be cancelled, because nothing of it has run;
	// this is what lets a person cancel one that has.
	Cancellable bool `json:"cancellable,omitempty"`
	// Agent is the id of the mah.agent task the action starts, in place of a
	// Handler: the page opens the review window for it, and no route runs it.
	Agent   string         `json:"agent,omitempty"`
	Handler *lua.LFunction `json:"-"`

	// state is the VM that registered this action. Every registration carries
	// one so teardown can remove exactly what a dying generation registered:
	// deleting by plugin name alone would take a replacement generation's
	// registrations with it, and leave a dead generation's in place.
	state *lua.LState
}

// parseActionTable parses a Lua table into an ActionRegistration.
// Required fields: id, label, entity (must be resource/note/group), and handler (must be a function)
// or agent (the id of a mah.agent task).
// Defaults placement to ["detail"] if empty.
func parseActionTable(L *lua.LState, tbl *lua.LTable, pluginName string) (*ActionRegistration, error) {
	a := &ActionRegistration{
		PluginName: pluginName,
	}

	// Required: id (normalized to lowercase to avoid case-sensitive collisions)
	if v := tbl.RawGetString("id"); v == lua.LNil {
		return nil, fmt.Errorf("missing required field 'id'")
	} else {
		a.ID = strings.ToLower(v.String())
	}

	// Required: label
	if v := tbl.RawGetString("label"); v == lua.LNil {
		return nil, fmt.Errorf("missing required field 'label'")
	} else {
		a.Label = v.String()
	}

	// Required: entity
	if v := tbl.RawGetString("entity"); v == lua.LNil {
		return nil, fmt.Errorf("missing required field 'entity'")
	} else {
		entity := v.String()
		if entity != "resource" && entity != "note" && entity != "group" {
			return nil, fmt.Errorf("entity must be 'resource', 'note', or 'group', got %q", entity)
		}
		a.Entity = entity
	}

	// Required: agent, or handler (must be a function)
	if v := tbl.RawGetString("agent"); v != lua.LNil {
		task, ok := v.(lua.LString)
		if !ok || task == "" {
			return nil, fmt.Errorf("agent must be the id of a mah.agent task")
		}
		// One entity, one person, one window, which is the confirmation and has its
		// own Stop and Try again.
		for _, key := range []string{"handler", "async", "bulk_max", "confirm", "retry", "cancel"} {
			if tbl.RawGetString(key) != lua.LNil {
				return nil, fmt.Errorf("'%s' cannot stand beside 'agent': the review window takes its place", key)
			}
		}
		a.Agent = string(task)
	} else if v := tbl.RawGetString("handler"); v == lua.LNil {
		return nil, fmt.Errorf("missing required field 'handler'")
	} else if fn, ok := v.(*lua.LFunction); !ok {
		return nil, fmt.Errorf("'handler' must be a function")
	} else {
		a.Handler = fn
	}

	// Optional: description
	if v := tbl.RawGetString("description"); v != lua.LNil {
		a.Description = v.String()
	}

	// Optional: icon
	if v := tbl.RawGetString("icon"); v != lua.LNil {
		a.Icon = v.String()
	}

	// Optional: async
	if v, ok := tbl.RawGetString("async").(lua.LBool); ok {
		a.Async = bool(v)
	}

	// Optional: retry — the author's explicit "this handler is safe to run again
	// with the same input". A non-boolean value is refused by name rather than
	// read as false: `retry = "safe"` meaning "no" is exactly the silent
	// opposite the schedule parser's own rule exists to prevent.
	if retryVal := tbl.RawGetString("retry"); retryVal != lua.LNil {
		declared, ok := retryVal.(lua.LBool)
		if !ok {
			return nil, fmt.Errorf("retry must be a boolean, got %s", retryVal.Type())
		}
		a.Retryable = bool(declared)
	}

	// Optional: cancel — the author's explicit "this handler may be stopped
	// partway". Refused by name when it is not a boolean, as retry is.
	if cancelVal := tbl.RawGetString("cancel"); cancelVal != lua.LNil {
		declared, ok := cancelVal.(lua.LBool)
		if !ok {
			return nil, fmt.Errorf("cancel must be a boolean, got %s", cancelVal.Type())
		}
		a.Cancellable = bool(declared)
	}

	// Optional: confirm
	if v := tbl.RawGetString("confirm"); v != lua.LNil {
		a.Confirm = v.String()
	}

	// Optional: bulk_max
	if v, ok := tbl.RawGetString("bulk_max").(lua.LNumber); ok {
		a.BulkMax = int(v)
	}

	// Optional: placement (array of strings)
	if v := tbl.RawGetString("placement"); v != lua.LNil {
		if placeTbl, ok := v.(*lua.LTable); ok {
			placeTbl.ForEach(func(_, val lua.LValue) {
				if s, ok := val.(lua.LString); ok {
					a.Placement = append(a.Placement, string(s))
				}
			})
		}
	}
	if len(a.Placement) == 0 {
		a.Placement = []string{"detail"}
	}
	if a.Agent != "" && slices.Contains(a.Placement, "bulk") {
		return nil, fmt.Errorf("an action with 'agent' cannot be placed in 'bulk': it runs on one entity")
	}

	// Optional: filters
	//
	// A non-table here used to be skipped, which left the filters empty — and
	// empty filters mean "everywhere", so `filters = false` registered the
	// action globally instead of failing.
	if v := tbl.RawGetString("filters"); v != lua.LNil {
		filtersTbl, ok := v.(*lua.LTable)
		if !ok {
			return nil, fmt.Errorf("'filters' must be a table, got %s", v.Type())
		}
		filters, err := parseFiltersTable(filtersTbl)
		if err != nil {
			return nil, err
		}
		a.Filters = filters
	}

	// Optional: params (array of tables)
	// ForEach cannot return an error, so a per-param failure is captured and
	// raised once the walk is done.
	var parseErr error
	if v := tbl.RawGetString("params"); v != lua.LNil {
		paramsTbl, ok := v.(*lua.LTable)
		if !ok {
			return nil, fmt.Errorf("'params' must be an array of tables, got %s", v.Type())
		}
		{
			paramsTbl.ForEach(func(_, val lua.LValue) {
				if parseErr != nil {
					return
				}
				if pTbl, ok := val.(*lua.LTable); ok {
					p := ActionParam{}

					if n := pTbl.RawGetString("name"); n != lua.LNil {
						p.Name = n.String()
					}
					if t := pTbl.RawGetString("type"); t != lua.LNil {
						p.Type = t.String()
					}
					if l := pTbl.RawGetString("label"); l != lua.LNil {
						p.Label = l.String()
					}
					if r, ok := pTbl.RawGetString("required").(lua.LBool); ok {
						p.Required = bool(r)
					}
					if d := pTbl.RawGetString("default"); d != lua.LNil {
						p.Default = luaValueToGo(d)
					}
					if o := pTbl.RawGetString("options"); o != lua.LNil {
						if oTbl, ok := o.(*lua.LTable); ok {
							oTbl.ForEach(func(_, v lua.LValue) {
								if s, ok := v.(lua.LString); ok {
									p.Options = append(p.Options, string(s))
								}
							})
						}
					}
					if ol := pTbl.RawGetString("option_labels"); ol != lua.LNil {
						olTbl, ok := ol.(*lua.LTable)
						if !ok {
							parseErr = fmt.Errorf("param %q: option_labels must be a table, got %s", p.Name, ol.Type())
							return
						}
						labels := make(map[string]string)
						olTbl.ForEach(func(k, v lua.LValue) {
							if parseErr != nil {
								return
							}
							ks, okK := k.(lua.LString)
							vs, okV := v.(lua.LString)
							if !okK || !okV {
								parseErr = fmt.Errorf("param %q: option_labels must map strings to strings", p.Name)
								return
							}
							labels[string(ks)] = string(vs)
						})
						if parseErr != nil {
							return
						}
						if len(labels) > 0 {
							p.OptionLabels = labels
						}
					}
					if og := pTbl.RawGetString("option_groups"); og != lua.LNil {
						ogTbl, ok := og.(*lua.LTable)
						if !ok {
							parseErr = fmt.Errorf("param %q: option_groups must be an array of tables, got %s", p.Name, og.Type())
							return
						}
						if !isArrayLike(ogTbl) {
							parseErr = fmt.Errorf("param %q: option_groups must be an array of {label, options} tables", p.Name)
							return
						}
						ogTbl.ForEach(func(_, gv lua.LValue) {
							if parseErr != nil {
								return
							}
							gTbl, ok := gv.(*lua.LTable)
							if !ok {
								parseErr = fmt.Errorf("param %q: option_groups entry must be a table, got %s", p.Name, gv.Type())
								return
							}
							lbl, ok := gTbl.RawGetString("label").(lua.LString)
							if !ok || strings.TrimSpace(string(lbl)) == "" {
								parseErr = fmt.Errorf("param %q: option_groups entry requires a non-empty string 'label'", p.Name)
								return
							}
							optsVal := gTbl.RawGetString("options")
							optsTbl, ok := optsVal.(*lua.LTable)
							if !ok || !isArrayLike(optsTbl) {
								parseErr = fmt.Errorf("param %q: option_groups %q requires an array of option strings", p.Name, string(lbl))
								return
							}
							grp := ActionOptionGroup{Label: string(lbl)}
							optsTbl.ForEach(func(_, ov lua.LValue) {
								if parseErr != nil {
									return
								}
								os, ok := ov.(lua.LString)
								if !ok {
									parseErr = fmt.Errorf("param %q: option_groups %q options must be strings, got %s", p.Name, grp.Label, ov.Type())
									return
								}
								grp.Options = append(grp.Options, string(os))
							})
							if parseErr != nil {
								return
							}
							if len(grp.Options) == 0 {
								parseErr = fmt.Errorf("param %q: option_groups %q must contain at least one option", p.Name, grp.Label)
								return
							}
							p.OptionGroups = append(p.OptionGroups, grp)
						})
						if parseErr != nil {
							return
						}
					}
					if m, ok := pTbl.RawGetString("min").(lua.LNumber); ok {
						f := float64(m)
						p.Min = &f
					}
					if m, ok := pTbl.RawGetString("max").(lua.LNumber); ok {
						f := float64(m)
						p.Max = &f
					}
					if s, ok := pTbl.RawGetString("step").(lua.LNumber); ok {
						f := float64(s)
						p.Step = &f
					}
					if sw := pTbl.RawGetString("show_when"); sw != lua.LNil {
						swTbl, ok := sw.(*lua.LTable)
						if !ok {
							parseErr = fmt.Errorf("param %q: show_when must be a table, got %s", p.Name, sw.Type())
							return
						}
						p.ShowWhen = luaTableToGoMap(swTbl)
					}
					if d := pTbl.RawGetString("description"); d != lua.LNil {
						p.Description = d.String()
					}
					if e := pTbl.RawGetString("entity"); e != lua.LNil {
						p.Entity = e.String()
					}
					if m, ok := pTbl.RawGetString("multi").(lua.LBool); ok {
						p.Multi = bool(m)
					}
					if f := pTbl.RawGetString("filters"); f != lua.LNil {
						if fTbl, ok := f.(*lua.LTable); ok {
							af, ferr := parseFiltersTable(fTbl)
							if ferr != nil {
								parseErr = fmt.Errorf("param %q: %w", p.Name, ferr)
								return
							}
							p.Filters = &af
						}
					}

					a.Params = append(a.Params, p)
				}
			})
		}
	}

	if parseErr != nil {
		return nil, parseErr
	}

	// Params are addressed by name everywhere downstream — the submitted map,
	// the form model, show_when — so a duplicate name has no coherent meaning.
	// It also makes stripping ambiguous: one of the two can be hidden while the
	// other is visible, and there is only one value to keep or drop.
	seen := make(map[string]bool, len(a.Params))
	valueless := make(map[string]bool, len(a.Params))
	for _, p := range a.Params {
		if seen[p.Name] {
			return nil, fmt.Errorf("param %q: duplicate parameter name", p.Name)
		}
		seen[p.Name] = true
		if p.Type == "info" {
			valueless[p.Name] = true
		}
	}

	// The conditions of each gated param, for the chained-condition check below.
	gatedBy := make(map[string]map[string]any, len(a.Params))
	for _, p := range a.Params {
		if len(p.ShowWhen) > 0 {
			gatedBy[p.Name] = p.ShowWhen
		}
	}

	// Validate all params.
	for i, p := range a.Params {
		// required=true combined with show_when is allowed: ValidateActionParams
		// computes visibility from the submitted values before it checks
		// Required, so a mandatory field inside a branch is enforced exactly
		// when its branch is the one the user is in.
		for key, expected := range p.ShowWhen {
			// A misspelled controller is worse than it looks now that required
			// combines with show_when: the condition can never be satisfied, so
			// the field is permanently hidden — and a hidden field skips its
			// required check, silently turning a mandatory input optional.
			if !seen[key] {
				return nil, fmt.Errorf("param %q: show_when refers to %q, which is not a parameter of this action", p.Name, key)
			}
			// An info param renders static help text and has no value, so a
			// condition on one can never be satisfied — the field would be
			// permanently hidden, and a hidden field skips its required check.
			if valueless[key] {
				return nil, fmt.Errorf("param %q: show_when refers to %q, which is an 'info' param and has no value to compare", p.Name, key)
			}
			if key == p.Name {
				return nil, fmt.Errorf("param %q: show_when may not depend on itself", p.Name)
			}
			if !isComparableShowWhenValue(expected) {
				return nil, fmt.Errorf("param %q: show_when[%q] must be a string, number, boolean, or an array of those", p.Name, key)
			}
			// Chaining onto a gated param is fine — a sub-mode selector that is
			// itself gated on a model is an ordinary shape — but only while the
			// dependent cannot be visible when its controller is hidden.
			//
			// If it can, the two sides disagree and the user loses input: the
			// browser evaluates against its live form state, where a hidden
			// controller still holds a value, and shows the dependent; but it
			// strips the hidden controller from the request, so the server sees
			// no value for it, concludes the dependent is hidden too, and drops
			// what the user typed.
			//
			// Repeating the controller's own conditions rules that out, because
			// then the dependent being visible implies the controller is.
			for ctlKey, ctlExpected := range gatedBy[key] {
				own, present := p.ShowWhen[ctlKey]
				if !present || !showWhenExpectationsEqual(own, ctlExpected) {
					return nil, fmt.Errorf(
						"param %q: show_when depends on %q, which is itself shown only when %s=%v — repeat that condition here, or the field can be visible while the value it depends on is not submitted",
						p.Name, key, ctlKey, ctlExpected)
				}
			}
		}

		if len(p.OptionLabels) > 0 || len(p.OptionGroups) > 0 {
			if p.Type != "select" {
				return nil, fmt.Errorf("param %q: option_labels and option_groups are only valid on 'select' params", p.Name)
			}
			validOpts := make(map[string]bool, len(p.Options))
			for _, opt := range p.Options {
				validOpts[opt] = true
			}
			for opt := range p.OptionLabels {
				if !validOpts[opt] {
					return nil, fmt.Errorf("param %q: option_labels names %q, which is not in options", p.Name, opt)
				}
			}
			if len(p.OptionGroups) > 0 {
				grouped := make(map[string]bool, len(p.Options))
				for _, grp := range p.OptionGroups {
					for _, opt := range grp.Options {
						if !validOpts[opt] {
							return nil, fmt.Errorf("param %q: option_groups %q names %q, which is not in options", p.Name, grp.Label, opt)
						}
						if grouped[opt] {
							return nil, fmt.Errorf("param %q: option_groups lists %q more than once", p.Name, opt)
						}
						grouped[opt] = true
					}
				}
				for _, opt := range p.Options {
					if !grouped[opt] {
						return nil, fmt.Errorf("param %q: option %q is missing from option_groups", p.Name, opt)
					}
				}
			}
		}

		if p.Type == "entity_ref" {
			if p.Entity == "" {
				return nil, fmt.Errorf("param %q: type 'entity_ref' requires 'entity' field", p.Name)
			}
			if p.Entity != "resource" && p.Entity != "note" && p.Entity != "group" {
				return nil, fmt.Errorf("param %q: entity must be 'resource', 'note', or 'group', got %q", p.Name, p.Entity)
			}
			// Default for `default` field is "trigger" when omitted.
			if p.Default == nil {
				a.Params[i].Default = "trigger"
			}
			// Validate `default` value.
			if d, ok := a.Params[i].Default.(string); ok {
				if d != "trigger" && d != "selection" && d != "both" && d != "" {
					return nil, fmt.Errorf("param %q: default must be 'trigger', 'selection', 'both', or '', got %q", p.Name, d)
				}
				if d == "both" && !p.Multi {
					return nil, fmt.Errorf("param %q: default 'both' requires multi=true", p.Name)
				}
			} else {
				return nil, fmt.Errorf("param %q: default must be a string for entity_ref", p.Name)
			}
		}
	}

	return a, nil
}

// checkAgentActions refuses a plugin whose action names a task it does not have.
// It runs after init(), so a plugin may register the two in any order. Callers
// must not hold pm.mu.
func (pm *PluginManager) checkAgentActions(pluginName string, state *lua.LState) error {
	pm.mu.RLock()
	actions := slices.Clone(pm.actions[pluginName])
	pm.mu.RUnlock()
	for _, a := range actions {
		if a.state == state && a.Agent != "" && !pm.agentTaskRegistered(pluginName, a.Agent) {
			return fmt.Errorf("action %q names the agent task %q, which the plugin does not register", a.ID, a.Agent)
		}
	}
	return nil
}

// parseFiltersTable parses a Lua table into an ActionFilter struct.
// Used for both action-level and per-param filter parsing.
// collectFilterIDs appends every id in a Lua array to dst, returning an error
// for one that is not a positive whole number. A filter is a security-adjacent
// statement about where an action or block may be used, and uint(2.9) quietly
// naming category 2 exposes it somewhere the author did not choose.
func collectFilterIDs(dst []uint, tbl *lua.LTable, field string) ([]uint, error) {
	if !isArrayLike(tbl) {
		return dst, fmt.Errorf("%s must be an array, e.g. {1, 2}", field)
	}
	var err error
	tbl.ForEach(func(_, val lua.LValue) {
		if err != nil {
			return
		}
		n, ok := val.(lua.LNumber)
		if !ok {
			err = fmt.Errorf("%s must contain numbers, got %s", field, val.Type())
			return
		}
		f := float64(n)
		if f != math.Trunc(f) || f <= 0 || f > maxLuaExactInteger {
			err = fmt.Errorf("%s must contain positive whole numbers, got %v", field, f)
			return
		}
		dst = append(dst, uint(f))
	})
	return dst, err
}

func parseFiltersTable(tbl *lua.LTable) (ActionFilter, error) {
	var f ActionFilter
	// content_types
	if ct := tbl.RawGetString("content_types"); ct != lua.LNil {
		ctTbl, ok := ct.(*lua.LTable)
		if !ok {
			return f, fmt.Errorf("filters.content_types must be an array of strings, got %s", ct.Type())
		}
		if !isArrayLike(ctTbl) {
			return f, fmt.Errorf("filters.content_types must be an array, e.g. {\"image/png\"}")
		}
		var ctErr error
		ctTbl.ForEach(func(_, val lua.LValue) {
			if ctErr != nil {
				return
			}
			str, ok := val.(lua.LString)
			if !ok {
				ctErr = fmt.Errorf("filters.content_types must contain strings, got %s", val.Type())
				return
			}
			f.ContentTypes = append(f.ContentTypes, string(str))
		})
		if ctErr != nil {
			return f, ctErr
		}
	}
	// category_ids
	if ci := tbl.RawGetString("category_ids"); ci != lua.LNil {
		// A non-table here used to be skipped, leaving the filter empty — which
		// means "everywhere", the opposite of what the author wrote.
		ciTbl, ok := ci.(*lua.LTable)
		if !ok {
			return f, fmt.Errorf("filters.category_ids must be an array of ids, got %s", ci.Type())
		}
		ids, err := collectFilterIDs(f.CategoryIDs, ciTbl, "filters.category_ids")
		if err != nil {
			return f, err
		}
		f.CategoryIDs = ids
	}
	// note_type_ids
	if ni := tbl.RawGetString("note_type_ids"); ni != lua.LNil {
		niTbl, ok := ni.(*lua.LTable)
		if !ok {
			return f, fmt.Errorf("filters.note_type_ids must be an array of ids, got %s", ni.Type())
		}
		ids, err := collectFilterIDs(f.NoteTypeIDs, niTbl, "filters.note_type_ids")
		if err != nil {
			return f, err
		}
		f.NoteTypeIDs = ids
	}
	return f, nil
}

// GetActions returns all actions matching the given entity type.
// If entityData is non-nil, actions are further filtered by their filter criteria.
// An action that asks an AI is left out where it could not work (AgentActionOffered).
func (pm *PluginManager) GetActions(entity string, entityData map[string]any) []ActionRegistration {
	result := pm.registeredActions(entity, entityData)
	// Asked for once, only when needed, and without pm.mu: the answer reads settings.
	var status *AgentStatus
	return slices.DeleteFunc(result, func(a ActionRegistration) bool {
		if a.Agent == "" {
			return false
		}
		if status == nil {
			current := pm.AgentStatus()
			status = &current
		}
		return !agentActionOffered(*status, entityData)
	})
}

// AgentActionOffered reports whether an action that asks an AI could work on an
// entity: a provider is on offer, and where the entity is a picture or a PDF, one
// that reads it. entityData has the keys actionMatchesFilters reads; without a
// content type, as on a list whose cards share one menu, only the first is asked.
// Any other action is always offered.
func (pm *PluginManager) AgentActionOffered(a ActionRegistration, entityData map[string]any) bool {
	return a.Agent == "" || agentActionOffered(pm.AgentStatus(), entityData)
}

func agentActionOffered(status AgentStatus, entityData map[string]any) bool {
	if !status.Available {
		return false
	}
	contentType, _ := entityData["content_type"].(string)
	switch {
	case strings.HasPrefix(contentType, "image/"):
		return status.Images
	case contentType == "application/pdf":
		return status.PDF
	}
	return true
}

func (pm *PluginManager) registeredActions(entity string, entityData map[string]any) []ActionRegistration {
	pm.mu.RLock()
	defer pm.mu.RUnlock()

	var result []ActionRegistration
	for _, actions := range pm.actions {
		for _, a := range actions {
			if a.Entity != entity {
				continue
			}
			if entityData != nil && !actionMatchesFilters(a, entityData) {
				continue
			}
			result = append(result, a)
		}
	}
	return result
}

// GetActionsForPlacement returns actions matching entity, placement, and optional filters.
func (pm *PluginManager) GetActionsForPlacement(entity string, placement string, entityData map[string]any) []ActionRegistration {
	actions := pm.GetActions(entity, entityData)
	var result []ActionRegistration
	for _, a := range actions {
		for _, p := range a.Placement {
			if p == placement {
				result = append(result, a)
				break
			}
		}
	}
	return result
}

// ActionMatchesEntityData reports whether a's own filters match one entity's
// filter data (keys as for actionMatchesFilters). The [action] shortcode asks it
// before drawing a button, with the same predicate the action menus use.
func ActionMatchesEntityData(a ActionRegistration, entityData map[string]any) bool {
	return actionMatchesFilters(a, entityData)
}

// actionMatchesFilters checks whether an action's filters match the given entity data.
// Empty filter fields match everything. entityData keys:
//   - "content_type" (string) — matched against Filters.ContentTypes
//   - "category_id" (uint) — matched against Filters.CategoryIDs
//   - "note_type_id" (uint) — matched against Filters.NoteTypeIDs
func actionMatchesFilters(a ActionRegistration, entityData map[string]any) bool {
	// Check content_type filter
	if len(a.Filters.ContentTypes) > 0 {
		ct, ok := entityData["content_type"].(string)
		if !ok || ct == "" {
			return false
		}
		found := false
		for _, allowed := range a.Filters.ContentTypes {
			if ct == allowed {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}

	// Check category_id filter
	if len(a.Filters.CategoryIDs) > 0 {
		cid, ok := entityData["category_id"].(uint)
		if !ok {
			return false
		}
		found := false
		for _, allowed := range a.Filters.CategoryIDs {
			if cid == allowed {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}

	// Check note_type_id filter
	if len(a.Filters.NoteTypeIDs) > 0 {
		nid, ok := entityData["note_type_id"].(uint)
		if !ok {
			return false
		}
		found := false
		for _, allowed := range a.Filters.NoteTypeIDs {
			if nid == allowed {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}

	return true
}

// GetListActionsForPlacement narrows only dimensions known from the list filter.
// Missing dimensions are unknown, not a mismatch (e.g. a category-filtered
// resource list says nothing about the content type of each resource).
func (pm *PluginManager) GetListActionsForPlacement(entity, placement string, constraints map[string]any) []ActionRegistration {
	actions := pm.GetActionsForPlacement(entity, placement, nil)
	result := make([]ActionRegistration, 0, len(actions))
	for _, a := range actions {
		mismatch := false
		for key, allowed := range map[string][]uint{"category_id": a.Filters.CategoryIDs, "note_type_id": a.Filters.NoteTypeIDs} {
			id, known := constraints[key].(uint)
			if !known || len(allowed) == 0 {
				continue
			}
			match := false
			for _, candidate := range allowed {
				if id == candidate {
					match = true
					break
				}
			}
			if !match {
				mismatch = true
				break
			}
		}
		if !mismatch {
			result = append(result, a)
		}
	}
	return result
}
