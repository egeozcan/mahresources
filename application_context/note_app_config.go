package application_context

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Grant configuration for note apps (docs/plans/2026-12-14-note-apps.md,
// "Grant configuration"). The types here are the *effective* form of a grant's
// config: every default is materialized, sets are in canonical order, and what
// is stored in note_app_grants.config is exactly this form. isNarrowing
// therefore compares what visitors are served, never what the author typed.

// Grant kinds (the strings stored in note_app_grants.kind).
const (
	AppKindCollection = "collection"
	AppKindQuery      = "query"
)

// Field types of a collection grant.
const (
	AppFieldString  = "string"
	AppFieldText    = "text"
	AppFieldNumber  = "number"
	AppFieldBoolean = "boolean"
	AppFieldEnum    = "enum"
	AppFieldDate    = "date"
)

// Permissions of a collection grant.
const (
	AppPermList   = "list"
	AppPermCreate = "create"
	AppPermUpdate = "update"
	AppPermDelete = "delete"
)

// appPermissionOrder is the canonical order permissions are stored in.
var appPermissionOrder = []string{AppPermList, AppPermCreate, AppPermUpdate, AppPermDelete}

// Scopes.
const (
	AppScopeOwn = "own"
	AppScopeAll = "all"
	// AppScopeEverything is a query grant's opt-out of scopeGroupId.
	AppScopeEverything = "everything"
)

// Limits. They are part of the contract the guide and the summaries quote.
const (
	AppMaxGrantsPerBlock = 20
	AppMaxFields         = 30
	AppMaxEnumOptions    = 50
	AppMaxEnumOptionLen  = 100
	AppMaxEntriesCeiling = 10000
	AppMaxStringLen      = 500
	AppDefaultStringLen  = 200
	AppMaxTextLen        = 5000
	AppDefaultTextLen    = 2000
	AppMaxLabelChars     = 200
	AppMaxQueryLimit     = 200
	AppMaxQueryPages     = 50
	AppMaxQueryFields    = 30
	// AppMaxQueryMRQLBytes caps a query grant's MRQL, so the text a person
	// approves, and the confirmation that shows it, stay reviewable.
	AppMaxQueryMRQLBytes = 4096
	AppMaxQueryParams    = 10
	AppMaxParamNameLen   = 40
	AppMaxEntryMetaBytes = 16 << 10
)

var (
	appGrantNameRE = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
	appFieldNameRE = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]{0,39}$`)
	appParamNameRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,39}$`)
	appMetaKeyRE   = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)
)

// AppField is one declared field of a collection grant.
type AppField struct {
	Name       string   `json:"name"`
	Type       string   `json:"type"`
	Required   bool     `json:"required"`
	Private    bool     `json:"private"`
	Searchable bool     `json:"searchable"`
	MaxLength  *int     `json:"maxLength,omitempty"` // string and text: always set after defaults
	Min        *float64 `json:"min,omitempty"`       // number: nil is unbounded
	Max        *float64 `json:"max,omitempty"`
	Integer    bool     `json:"integer,omitempty"`
	Format     string   `json:"format,omitempty"` // "email" on a string
	Options    []string `json:"options,omitempty"`
}

// AppCollectionConfig is the effective config of a collection grant.
type AppCollectionConfig struct {
	GroupID     uint       `json:"groupId"`
	NoteTypeID  uint       `json:"noteTypeId,omitempty"`
	Tags        []uint     `json:"tags,omitempty"` // sorted, distinct
	TitleField  string     `json:"titleField"`
	Permissions []string   `json:"permissions"` // canonical order
	ListScope   string     `json:"listScope"`
	EditScope   string     `json:"editScope"`
	Fields      []AppField `json:"fields"`
	MaxEntries  int        `json:"maxEntries"`
}

// AppQueryParam is a typed $param a visitor may supply to a query grant.
type AppQueryParam struct {
	Name      string   `json:"name"`
	Type      string   `json:"type"` // string, number or enum
	MaxLength *int     `json:"maxLength,omitempty"`
	Min       *float64 `json:"min,omitempty"`
	Max       *float64 `json:"max,omitempty"`
	Options   []string `json:"options,omitempty"`
	// Default is a string (string and enum) or a float64 (number).
	Default any `json:"default"`
}

// AppQueryConfig is the effective config of a query grant.
type AppQueryConfig struct {
	MRQL         string          `json:"mrql"`
	Params       []AppQueryParam `json:"params"`
	Fields       []string        `json:"fields"`
	ScopeGroupID uint            `json:"scopeGroupId,omitempty"`
	Scope        string          `json:"scope,omitempty"` // "everything" instead of ScopeGroupID
	Limit        int             `json:"limit"`
	Total        bool            `json:"total"`
}

// AppGrant is a validated grant: exactly one of Collection and Query is set,
// matching Kind. NewGroup records that the author asked for "groupId": "new";
// the caller creates the group and fills Collection.GroupID before saving.
type AppGrant struct {
	Name       string
	Kind       string
	Label      string
	Collection *AppCollectionConfig
	Query      *AppQueryConfig
	NewGroup   bool
}

// ConfigJSON is the canonical stored form of the effective config.
func (g AppGrant) ConfigJSON() (json.RawMessage, error) {
	switch g.Kind {
	case AppKindCollection:
		if g.Collection == nil {
			return nil, fmt.Errorf("collection grant %q has no config", g.Name)
		}
		return json.Marshal(g.Collection)
	case AppKindQuery:
		if g.Query == nil {
			return nil, fmt.Errorf("query grant %q has no config", g.Name)
		}
		return json.Marshal(g.Query)
	}
	return nil, fmt.Errorf("unknown grant kind %q", g.Kind)
}

// AppGrantFromStored rebuilds an AppGrant from a stored row's columns. Stored
// configs are the effective form this package wrote, so a plain decode is
// exact; a row that no longer decodes is an error the caller reports as a
// problem on that grant.
func AppGrantFromStored(name, kind, label string, config json.RawMessage) (AppGrant, error) {
	g := AppGrant{Name: name, Kind: kind, Label: label}
	switch kind {
	case AppKindCollection:
		var c AppCollectionConfig
		if err := json.Unmarshal(config, &c); err != nil {
			return g, fmt.Errorf("grant %q: %w", name, err)
		}
		g.Collection = &c
	case AppKindQuery:
		var q AppQueryConfig
		if err := json.Unmarshal(config, &q); err != nil {
			return g, fmt.Errorf("grant %q: %w", name, err)
		}
		g.Query = &q
	default:
		return g, fmt.Errorf("grant %q has unknown kind %q", name, kind)
	}
	return g, nil
}

// Permits reports whether a collection grant allows the permission.
func (c *AppCollectionConfig) Permits(p string) bool {
	for _, have := range c.Permissions {
		if have == p {
			return true
		}
	}
	return false
}

// PrivateFieldNames returns the names of the collection's private fields.
func (c *AppCollectionConfig) PrivateFieldNames() []string {
	var out []string
	for _, f := range c.Fields {
		if f.Private {
			out = append(out, f.Name)
		}
	}
	return out
}

// Field returns the declared field with the name, or nil.
func (c *AppCollectionConfig) Field(name string) *AppField {
	for i := range c.Fields {
		if c.Fields[i].Name == name {
			return &c.Fields[i]
		}
	}
	return nil
}

// QueryProjectsMeta returns the meta keys of keys that the query projects
// ("meta.<key>" in its fields), sorted. It backs the check that runs when a
// collection grant makes a field private.
func (q *AppQueryConfig) QueryProjectsMeta(keys map[string]bool) []string {
	var hit []string
	for _, f := range q.Fields {
		if k, ok := strings.CutPrefix(f, "meta."); ok && keys[k] {
			hit = append(hit, k)
		}
	}
	sort.Strings(hit)
	return hit
}

// AppForceStringParam wraps s so mrql.BindParams reads it as a string literal.
// BindParams interprets a bare string that lexes to one number, date or
// function token as that value, so "5" would compare as a number; a quoted
// string is its force-string escape hatch. A param typed string or enum is
// bound through this, at save time (the dry bind) and when a visitor calls.
func AppForceStringParam(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		if s[i] == '"' || s[i] == '\\' {
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	b.WriteByte('"')
	return b.String()
}

// AppGrantKeyTable lists the keys each object of a grant accepts, in the order
// the guide documents them. The validator reads its allow-lists from here, and
// the MCP tool description and the guide are checked against it.
var AppGrantKeyTable = map[string][]string{
	"grant":      {"name", "kind", "label", "config"},
	"collection": {"groupId", "noteTypeId", "tags", "titleField", "permissions", "listScope", "editScope", "fields", "maxEntries"},
	"field":      {"name", "type", "required", "private", "searchable", "maxLength", "min", "max", "integer", "format", "options"},
	"query":      {"mrql", "params", "fields", "scopeGroupId", "scope", "limit", "total"},
	"param":      {"name", "type", "maxLength", "min", "max", "options", "default"},
}
