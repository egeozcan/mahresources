package application_context

import (
	"encoding/json"
	"sort"
)

// Narrowing: the single source of what a saved change may do to an enabled
// grant without a new approval (docs/plans/2026-12-14-note-apps.md, "Agent
// proposes, human approves"). A change is narrowing only when every difference
// from the approved config is one of these, compared as EFFECTIVE values (after
// defaults, as sets where order does not matter):
//
//   - permissions lost entries
//   - update/delete scope (editScope) went from all to own
//   - a field was removed
//   - a field became private
//   - a field went from not required to required
//   - a field's maxLength or max went down, or its min went up
//   - a query grant's scopeGroupId moved to a descendant of the old group
//   - an integer: true or format: email was added
//   - an enum option was removed
//   - maxEntries or limit went down
//   - a query param's maxLength or range shrank
//   - listScope went from all to own
//   - total went from true to false
//   - a field's searchable was removed
//
// Every other difference is widening, including any change to kind,
// titleField, groupId, noteTypeId, tags, mrql, the set of params, an added
// field, and anything not on the list above (this is conservative: a query
// moving from "everything" to a group is widening). A change to label alone is
// neutral (see AppChangeNeutral).

// AppChange classifies a saved change to a grant.
type AppChange string

const (
	AppChangeUnchanged AppChange = "unchanged"
	// AppChangeNeutral is a label-only change: the state is kept, the version
	// still goes up.
	AppChangeNeutral  AppChange = "neutral"
	AppChangeNarrowed AppChange = "narrowed"
	AppChangeWidened  AppChange = "widened"
)

// AppSubtreeFunc reports whether child lies strictly inside ancestor's subtree.
// A nil func answers false, so a scope move is widening when it cannot be
// checked.
type AppSubtreeFunc func(child, ancestor uint) bool

// ClassifyAppGrantChange compares the stored (approved) grant with the proposed
// one.
func ClassifyAppGrantChange(old, new AppGrant, inSubtree AppSubtreeFunc) AppChange {
	if !isNarrowing(old, new, inSubtree) {
		return AppChangeWidened
	}
	if appConfigKey(old) == appConfigKey(new) {
		if old.Label == new.Label {
			return AppChangeUnchanged
		}
		return AppChangeNeutral
	}
	return AppChangeNarrowed
}

// isNarrowing reports that no difference between old and new is a widening:
// true for identical configs and for any combination of the narrowing changes
// listed above, false as soon as one difference is outside that list. A label
// is not part of the config and never widens.
func isNarrowing(old, new AppGrant, inSubtree AppSubtreeFunc) bool {
	if old.Kind != new.Kind {
		return false
	}
	switch old.Kind {
	case AppKindCollection:
		if old.Collection == nil || new.Collection == nil {
			return false
		}
		return collectionNarrows(old.Collection, new.Collection)
	case AppKindQuery:
		if old.Query == nil || new.Query == nil {
			return false
		}
		return queryNarrows(old.Query, new.Query, inSubtree)
	}
	return false
}

func collectionNarrows(o, n *AppCollectionConfig) bool {
	if o.GroupID != n.GroupID || o.NoteTypeID != n.NoteTypeID || o.TitleField != n.TitleField {
		return false
	}
	if !sameUintSet(o.Tags, n.Tags) {
		return false
	}
	if !subsetOf(n.Permissions, o.Permissions) {
		return false
	}
	if !scopeNarrows(o.ListScope, n.ListScope) || !scopeNarrows(o.EditScope, n.EditScope) {
		return false
	}
	if n.MaxEntries > o.MaxEntries {
		return false
	}
	oldFields := map[string]AppField{}
	for _, f := range o.Fields {
		oldFields[f.Name] = f
	}
	for _, nf := range n.Fields {
		of, existed := oldFields[nf.Name]
		if !existed {
			return false // a field was added
		}
		if !fieldNarrows(of, nf) {
			return false
		}
	}
	return true // removed fields only narrow
}

// scopeNarrows: all to own, or no change.
func scopeNarrows(old, new string) bool {
	return old == new || (old == AppScopeAll && new == AppScopeOwn)
}

func fieldNarrows(o, n AppField) bool {
	if o.Type != n.Type {
		return false
	}
	if o.Required && !n.Required {
		return false
	}
	if o.Private && !n.Private {
		return false
	}
	if n.Searchable && !o.Searchable {
		return false
	}
	if n.Integer != o.Integer && !n.Integer {
		return false // integer removed
	}
	if o.Format != n.Format && !(o.Format == "" && n.Format == "email") {
		return false // only adding the email format narrows
	}
	if !intPtrNotAbove(n.MaxLength, o.MaxLength) {
		return false
	}
	if !lowerBoundNotBelow(n.Min, o.Min) {
		return false
	}
	if !upperBoundNotAbove(n.Max, o.Max) {
		return false
	}
	return subsetOf(n.Options, o.Options)
}

func queryNarrows(o, n *AppQueryConfig, inSubtree AppSubtreeFunc) bool {
	if o.MRQL != n.MRQL {
		return false
	}
	if !subsetOf(n.Fields, o.Fields) {
		return false // a projected field was added
	}
	if n.Limit > o.Limit {
		return false
	}
	if n.Total && !o.Total {
		return false
	}
	if !queryScopeNarrows(o, n, inSubtree) {
		return false
	}
	// The set of params is part of the query's meaning; any change to it is
	// widening. A param's own limits may shrink.
	if len(o.Params) != len(n.Params) {
		return false
	}
	oldParams := map[string]AppQueryParam{}
	for _, p := range o.Params {
		oldParams[p.Name] = p
	}
	for _, np := range n.Params {
		op, ok := oldParams[np.Name]
		if !ok {
			return false
		}
		if !paramNarrows(op, np) {
			return false
		}
	}
	return true
}

func queryScopeNarrows(o, n *AppQueryConfig, inSubtree AppSubtreeFunc) bool {
	if o.Scope == n.Scope && o.ScopeGroupID == n.ScopeGroupID {
		return true
	}
	// Only a move to a descendant group narrows; "everything" never does.
	if o.Scope != "" || n.Scope != "" || o.ScopeGroupID == 0 || n.ScopeGroupID == 0 {
		return false
	}
	return inSubtree != nil && inSubtree(n.ScopeGroupID, o.ScopeGroupID)
}

func paramNarrows(o, n AppQueryParam) bool {
	if o.Type != n.Type {
		return false
	}
	if !jsonEqual(o.Default, n.Default) {
		return false
	}
	if !intPtrNotAbove(n.MaxLength, o.MaxLength) {
		return false
	}
	if !lowerBoundNotBelow(n.Min, o.Min) || !upperBoundNotAbove(n.Max, o.Max) {
		return false
	}
	return subsetOf(n.Options, o.Options)
}

// intPtrNotAbove: new is at most old, where nil means "no limit" (the effective
// default is already materialized for the fields that have one).
func intPtrNotAbove(n, o *int) bool {
	switch {
	case o == nil:
		return true // old was unbounded; any bound narrows
	case n == nil:
		return false // a bound was removed
	}
	return *n <= *o
}

// upperBoundNotAbove: new max is at most old max; nil is unbounded.
func upperBoundNotAbove(n, o *float64) bool {
	switch {
	case o == nil:
		return true
	case n == nil:
		return false
	}
	return *n <= *o
}

// lowerBoundNotBelow: new min is at least old min; nil is unbounded.
func lowerBoundNotBelow(n, o *float64) bool {
	switch {
	case o == nil:
		return true
	case n == nil:
		return false
	}
	return *n >= *o
}

// subsetOf reports whether every element of sub is in super (sets of strings).
func subsetOf(sub, super []string) bool {
	have := make(map[string]bool, len(super))
	for _, s := range super {
		have[s] = true
	}
	for _, s := range sub {
		if !have[s] {
			return false
		}
	}
	return true
}

func sameUintSet(a, b []uint) bool {
	x, y := sortedUnique(a), sortedUnique(b)
	if len(x) != len(y) {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}

func jsonEqual(a, b any) bool {
	aj, _ := json.Marshal(a)
	bj, _ := json.Marshal(b)
	return string(aj) == string(bj)
}

// appConfigKey is a canonical serialization of a grant's effective config in
// which order-insensitive parts (fields, permissions, tags, params, projected
// fields, options) are sorted, so equal configs compare equal.
func appConfigKey(g AppGrant) string {
	switch g.Kind {
	case AppKindCollection:
		if g.Collection == nil {
			return ""
		}
		c := *g.Collection
		c.Tags = sortedUnique(c.Tags)
		c.Permissions = append([]string(nil), c.Permissions...)
		sort.Strings(c.Permissions)
		c.Fields = append([]AppField(nil), c.Fields...)
		for i := range c.Fields {
			c.Fields[i].Options = append([]string(nil), c.Fields[i].Options...)
			sort.Strings(c.Fields[i].Options)
		}
		sort.Slice(c.Fields, func(i, j int) bool { return c.Fields[i].Name < c.Fields[j].Name })
		b, _ := json.Marshal(c)
		return string(b)
	case AppKindQuery:
		if g.Query == nil {
			return ""
		}
		q := *g.Query
		q.Fields = append([]string(nil), q.Fields...)
		sort.Strings(q.Fields)
		q.Params = append([]AppQueryParam(nil), q.Params...)
		for i := range q.Params {
			q.Params[i].Options = append([]string(nil), q.Params[i].Options...)
			sort.Strings(q.Params[i].Options)
		}
		sort.Slice(q.Params, func(i, j int) bool { return q.Params[i].Name < q.Params[j].Name })
		b, _ := json.Marshal(q)
		return string(b)
	}
	return ""
}
