package shortcodes

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"strconv"
	"strings"
)

// The two [relations] directions. For typed relations out lists the edges
// whose from_group_id is the carrier and in those whose to_group_id is; for a
// group's related groups out lists the groups it links to and in the groups
// that link to it. Every other link is undirected and ignores direction.
const (
	RelationsDirectionOut = "out"
	RelationsDirectionIn  = "in"
)

// The [relations] kinds. Typed is a group's GroupRelation edges; the other
// three are the many-to-many links every entity type has some of. Links is not
// a kind of its own but every link kind the carrier's type has, one run each.
const (
	RelationsKindTyped     = "typed"
	RelationsKindGroups    = "groups"
	RelationsKindResources = "resources"
	RelationsKindNotes     = "notes"
	relationsKindLinks     = "links"
)

// relationsLinkKinds are the link kinds each carrier type has, in run order.
var relationsLinkKinds = map[string][]string{
	"group":    {RelationsKindGroups, RelationsKindResources, RelationsKindNotes},
	"resource": {RelationsKindGroups, RelationsKindNotes},
	"note":     {RelationsKindGroups, RelationsKindResources},
}

// relationsKindEntity is the entity type at the far end of each kind.
var relationsKindEntity = map[string]string{
	RelationsKindTyped:     "group",
	RelationsKindGroups:    "group",
	RelationsKindResources: "resource",
	RelationsKindNotes:     "note",
}

// relationsKindLabel labels a link run. A typed run is labelled by its type.
var relationsKindLabel = map[string]string{
	RelationsKindGroups:    "Groups",
	RelationsKindResources: "Resources",
	RelationsKindNotes:     "Notes",
}

// MaxRelationsLimit caps limit=; defaultRelationsLimit is the unset value.
const (
	MaxRelationsLimit     = 100
	defaultRelationsLimit = 20
)

// RelationsRequest asks for one kind of one entity's relations.
type RelationsRequest struct {
	EntityType string // the carrier: "group", "resource" or "note"
	EntityID   uint
	Kind       string // RelationsKindTyped, ...Groups, ...Resources or ...Notes
	Type       string // typed only: exact GroupRelationType name; "" is every type
	Direction  string // RelationsDirectionOut or RelationsDirectionIn
	Limit      int    // 1..MaxRelationsLimit
	// Details asks for the far entity's Description and Meta too. Only a block
	// body with an item path into those fields needs them. For typed relations
	// they cost a statement of their own.
	Details bool
}

// RelationEntry is one relation as the carrier sees it: the edge (for typed
// relations its name, description and type) and the entity at the far end.
// The lister fills the edge and the far entity; the handler adds Kind,
// EntityType and, on a link, Type.
type RelationEntry struct {
	Kind           string
	Direction      string
	Type           string
	Name           string
	Description    string
	EntityType     string
	EntityID       uint
	EntityName     string
	EntityCategory string
	// Set only when the request asked for Details.
	EntityDescription string
	EntityMeta        json.RawMessage
}

// RelationLister lists one kind of an entity's relations as the request's
// principal sees them: typed relations ordered by type name and then edge id,
// links in the order they were made. It is injected per render with
// WithRelationLister, like PartialResolver, so this package stays free of DB
// imports. A surface that installs none renders [relations] as an
// "unavailable" comment.
type RelationLister func(ctx context.Context, req RelationsRequest) ([]RelationEntry, error)

// ErrRelationsBudget is returned, wrapped with a message naming the limit, by
// a lister whose page query budget refused a statement.
var ErrRelationsBudget = errors.New("relations: budget")

// ErrRelationsUnavailable is returned by a lister whose handle cannot confine
// the viewer, such as a subtree-limited principal bound for MRQL only. It
// renders the same comment as a surface with no lister at all.
var ErrRelationsUnavailable = errors.New("relations: unavailable for this principal binding")

type relationListerKey struct{}

// WithRelationLister returns a context carrying l for [relations]. A nil l
// makes [relations] render its "unavailable" comment.
func WithRelationLister(ctx context.Context, l RelationLister) context.Context {
	return context.WithValue(ctx, relationListerKey{}, l)
}

func relationListerFrom(ctx context.Context) RelationLister {
	if ctx == nil {
		return nil
	}
	l, _ := ctx.Value(relationListerKey{}).(RelationLister)
	return l
}

const relationsUnavailable = "relations unavailable in this context"

// RenderRelationsShortcode renders [relations]: the carrier's relations of the
// requested kinds as nested lists, one run per relation type or link kind,
// each entry a link to the entity at the far end. With a block body each entry
// renders the body instead, against the carrier's context, with the entry's
// values spliced in at its [item] tokens as [each] does. No visible relation
// renders the [else] branch, or nothing.
func RenderRelationsShortcode(reqCtx context.Context, sc Shortcode, ctx MetaShortcodeContext, renderer PluginRenderer, executor QueryExecutor, depth int) string {
	list := relationListerFrom(reqCtx)
	if list == nil {
		return shortcodeComment(relationsUnavailable)
	}
	// A <button> takes phrasing content only; nested lists are not.
	if withinReloadFace(reqCtx) {
		return shortcodeErrorMarker("relations", "[relations] cannot be used inside a [reload] button face")
	}
	direction := RelationsDirectionOut
	if raw, ok := sc.Attrs["direction"]; ok {
		direction = strings.TrimSpace(raw)
		if direction != RelationsDirectionOut && direction != RelationsDirectionIn {
			return shortcodeErrorMarker("relations", `direction must be "out" or "in"`)
		}
	}
	kind, problem := relationsKindAttr(sc.Attrs)
	if problem != "" {
		return shortcodeErrorMarker("relations", problem)
	}
	typeName := strings.TrimSpace(sc.Attrs["type"])
	linkKinds, carrierOK := relationsLinkKinds[ctx.EntityType]
	if !carrierOK || ctx.EntityID == 0 {
		return shortcodeComment("relations: only groups, resources and notes have relations")
	}
	if kind == "" {
		kind = relationsKindLinks
		if ctx.EntityType == "group" {
			kind = RelationsKindTyped
		}
	}
	if typeName != "" && kind != RelationsKindTyped {
		return shortcodeErrorMarker("relations", `type applies only to kind="typed"`)
	}
	kinds := []string{kind}
	switch {
	case kind == relationsKindLinks:
		kinds = linkKinds
	case kind == RelationsKindTyped && ctx.EntityType != "group":
		return shortcodeComment("relations: only groups have typed relations")
	case kind != RelationsKindTyped && !containsString(linkKinds, kind):
		return shortcodeComment("relations: a " + ctx.EntityType + " has no linked " + kind)
	}

	limit := min(parseIntAttr(sc.Attrs["limit"], defaultRelationsLimit), MaxRelationsLimit)

	m := meterFrom(reqCtx)
	var marked, elseBranch string
	var items []Shortcode
	details := false
	// A block whose item branch is empty renders entries as the inline form
	// does, keeping its [else]. That is the only way to nest the default list
	// inside another [relations] body: a closer pairs with the nearest opener
	// of its name, so an inline [relations] there would take the outer block's
	// closer.
	block := false
	if sc.IsBlock {
		var itemBranch string
		itemBranch, elseBranch = splitElseM(m, sc.InnerContent)
		if m.Err() != nil {
			return ""
		}
		if strings.TrimSpace(itemBranch) != "" {
			block = true
			marked, items = markItems(m, itemBranch)
			if m.Err() != nil {
				return ""
			}
			details = readsFarEntityDetails(items)
		}
	}

	var entries []RelationEntry
	for _, k := range kinds {
		req := RelationsRequest{
			EntityType: ctx.EntityType,
			EntityID:   ctx.EntityID,
			Kind:       k,
			Direction:  direction,
			Limit:      limit - len(entries),
			Details:    details,
		}
		if k == RelationsKindTyped {
			req.Type = typeName
		}
		got, err := list(reqCtx, req)
		if err != nil {
			return listerErrorHTML("relations", "relations", err)
		}
		if !m.alive() {
			return ""
		}
		// The lister may share got with other renders of the page: copy, never
		// write through it.
		for _, e := range got[:min(len(got), limit-len(entries))] {
			entries = append(entries, annotateRelationEntry(e, k, ctx.EntityType, direction))
		}
		if len(entries) >= limit {
			break
		}
	}
	if len(entries) == 0 {
		if strings.TrimSpace(elseBranch) == "" {
			return ""
		}
		return processWithDepth(reqCtx, elseBranch, ctx, renderer, executor, depth+1)
	}

	tooltip := withinTooltip(reqCtx)
	var b strings.Builder
	b.WriteString(`<div class="relations-shortcode" data-direction="`)
	b.WriteString(direction)
	b.WriteString(`"><ul class="relations-shortcode__types" role="list">`)
	for i, e := range entries {
		if i == 0 || e.Kind != entries[i-1].Kind || e.Direction != entries[i-1].Direction || e.Type != entries[i-1].Type {
			if i > 0 {
				b.WriteString(`</ul></li>`)
			}
			b.WriteString(`<li class="relations-shortcode__type"><span class="relations-shortcode__label">`)
			b.WriteString(html.EscapeString(relationsLabel(e)))
			b.WriteString(`</span><ul class="relations-shortcode__list" role="list">`)
		}
		b.WriteString(`<li class="relations-shortcode__entry">`)
		if block {
			if !m.alive() {
				return ""
			}
			rendered := processWithDepth(reqCtx, marked, ctx, renderer, executor, depth+1)
			if m.Err() != nil {
				return ""
			}
			elem := relationElement(e, details)
			spliced, ok := spliceLazy(m, rendered, len(items), func(idx int) string {
				switch items[idx].Name {
				case "calc":
					return stripNUL(renderCalc(ctx, items[idx], elem, true))
				case "inspect":
					if i != 0 {
						return ""
					}
					return renderInspectGated(reqCtx, items[idx], ctx, elem, true)
				case "using":
					return renderUsingForElement(reqCtx, items[idx], ctx, elem, renderer, executor, depth)
				}
				return stripNUL(renderItemValueFor(ctx, items[idx], elem, i+1, true))
			})
			if !ok {
				return ""
			}
			b.WriteString(spliced)
		} else {
			name := html.EscapeString(relationsEntityName(e))
			if tooltip {
				// A hover card is a tooltip the keyboard cannot enter, so a link
				// there could never be reached by it.
				b.WriteString(name)
			} else {
				b.WriteString(`<a href="`)
				b.WriteString(relationsEntityURL(e))
				b.WriteString(`">`)
				b.WriteString(name)
				b.WriteString(`</a>`)
			}
			if e.EntityCategory != "" {
				b.WriteString(` <span class="relations-shortcode__category">(`)
				b.WriteString(html.EscapeString(e.EntityCategory))
				b.WriteString(`)</span>`)
			}
		}
		b.WriteString(`</li>`)
	}
	b.WriteString(`</ul></li></ul></div>`)
	return b.String()
}

// listerErrorHTML renders a lister's error for the shortcode called name, which
// was loading what. A lookup that failed never reads as an empty one.
func listerErrorHTML(name, what string, err error) string {
	switch {
	case errors.Is(err, ErrRelationsUnavailable):
		return shortcodeComment(name + " unavailable in this context")
	case errors.Is(err, ErrRelationsBudget):
		return shortcodeErrorMarker(name, strings.TrimPrefix(err.Error(), ErrRelationsBudget.Error()+": "))
	case errors.Is(err, context.DeadlineExceeded):
		return shortcodeErrorMarker(name, "lookup timed out")
	}
	// The lister logged the full error; SQL text stays off the page.
	return shortcodeErrorMarker(name, "could not load "+what)
}

// relationsKindAttr reads kind=. An empty result means unset: the carrier's
// default applies.
func relationsKindAttr(attrs map[string]string) (string, string) {
	raw, ok := attrs["kind"]
	if !ok {
		return "", ""
	}
	switch k := strings.TrimSpace(raw); k {
	case RelationsKindTyped, RelationsKindGroups, RelationsKindResources, RelationsKindNotes, relationsKindLinks:
		return k, ""
	}
	return "", `kind must be "typed", "links", "groups", "resources" or "notes"`
}

// relationsDirected reports whether a kind on this carrier has a direction:
// typed relations, and a group's links to other groups.
func relationsDirected(kind, carrierType string) bool {
	return kind == RelationsKindTyped || kind == RelationsKindGroups && carrierType == "group"
}

// annotateRelationEntry fills the fields the handler knows better than the
// lister: the kind, the far entity's type, a link run's label, and the
// direction, which an undirected link does not have.
func annotateRelationEntry(e RelationEntry, kind, carrierType, direction string) RelationEntry {
	e.Kind = kind
	e.EntityType = relationsKindEntity[kind]
	if kind != RelationsKindTyped {
		e.Type = relationsKindLabel[kind]
	}
	e.Direction = ""
	if relationsDirected(kind, carrierType) {
		e.Direction = direction
	}
	return e
}

// relationsLabel is the visible label of a run. Direction is spelled out
// rather than left to styling.
func relationsLabel(e RelationEntry) string {
	label := e.Type
	if strings.TrimSpace(label) == "" {
		label = "Relation"
	}
	if e.Direction == RelationsDirectionIn {
		return "Incoming: " + label
	}
	return label
}

// relationsEntityName keeps a link to a blank-named entity from having no
// accessible name.
func relationsEntityName(e RelationEntry) string {
	if strings.TrimSpace(e.EntityName) == "" {
		label := "Entity"
		switch e.EntityType {
		case "group":
			label = "Group"
		case "resource":
			label = "Resource"
		case "note":
			label = "Note"
		}
		return label + " " + strconv.FormatUint(uint64(e.EntityID), 10)
	}
	return e.EntityName
}

// relationsEntityURL is the far entity's detail page. EntityType is one of the
// three relationsKindEntity values, never data.
func relationsEntityURL(e RelationEntry) string {
	return "/" + e.EntityType + "?id=" + strconv.FormatUint(uint64(e.EntityID), 10)
}

// relationElement is the value [item] reads for one relation. IDs are float64
// because the [item] formatter expects JSON-decoded scalars. An entry whose far
// end is a group also carries the Group* names [relations] had before it
// listed other entities, so templates written against them keep working.
func relationElement(e RelationEntry, details bool) map[string]any {
	url := relationsEntityURL(e)
	elem := map[string]any{
		"Kind":           e.Kind,
		"Name":           e.Name,
		"Description":    e.Description,
		"Type":           e.Type,
		"Direction":      e.Direction,
		"EntityType":     e.EntityType,
		"EntityID":       float64(e.EntityID),
		"EntityName":     e.EntityName,
		"EntityCategory": e.EntityCategory,
		"EntityURL":      url,
	}
	var meta any
	hasMeta := details && len(e.EntityMeta) > 0 && json.Unmarshal(e.EntityMeta, &meta) == nil
	if details {
		elem["EntityDescription"] = e.EntityDescription
		if hasMeta {
			elem["EntityMeta"] = meta
		}
	}
	if e.EntityType == "group" {
		elem["GroupID"] = float64(e.EntityID)
		elem["GroupName"] = e.EntityName
		elem["GroupCategory"] = e.EntityCategory
		elem["GroupURL"] = url
		if details {
			elem["GroupDescription"] = e.EntityDescription
			if hasMeta {
				elem["GroupMeta"] = meta
			}
		}
	}
	return elem
}

func readsFarEntityDetails(items []Shortcode) bool {
	for _, sc := range items {
		switch sc.Name {
		case "item":
			if sc.Attrs["index"] != "true" && isFarEntityDetailPath(sc.Attrs["path"]) {
				return true
			}
		case "calc":
			prog, err := parseCalcExpr(sc.Attrs["expr"])
			if err != nil {
				continue
			}
			for _, ref := range prog.refs {
				if ref.root == "item" && isFarEntityDetailPath(ref.path) {
					return true
				}
			}
		}
	}
	return false
}

func isFarEntityDetailPath(path string) bool {
	field, _, _ := strings.Cut(path, ".")
	switch field {
	case "GroupDescription", "GroupMeta", "EntityDescription", "EntityMeta":
		return true
	}
	return false
}
