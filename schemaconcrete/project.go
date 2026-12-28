package schemaconcrete

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

const (
	// KeywordConcrete is the JSON Schema extension marking a subschema as
	// concretely enforced (true) or explicitly opted out to advisory (false).
	KeywordConcrete = "x-concrete"

	maxTraversalDepth = 64
	maxTraversalNodes = 200_000
)

var (
	// ErrInvalidAnnotation is returned when x-concrete is malformed or placed
	// in a semantically unsound position (e.g., non-boolean value, inside an
	// advisory oneOf/anyOf/not, opting out inside a concrete not/oneOf/if, or
	// inside an if branch without concrete then/else).
	ErrInvalidAnnotation = errors.New("invalid x-concrete annotation")

	// ErrUnsupportedConcreteConstruct is returned when a concrete subschema uses
	// dynamic/anchor references or nested $id bases that local JSON Pointer
	// projection cannot safely rewrite.
	ErrUnsupportedConcreteConstruct = errors.New("unsupported construct in concrete schema")

	// ErrSchemaBudgetExceeded is returned when a schema exceeds traversal limits.
	ErrSchemaBudgetExceeded = errors.New("meta JSON schema exceeds concrete projection limits")
)

// Projection is the result of extracting the concrete subset of a JSON Schema.
type Projection struct {
	// ProjectedJSON is the canonical JSON Schema enforcing only the concrete
	// subset of the original schema. Empty when HasConcrete is false.
	ProjectedJSON []byte
	// Hash is the SHA-256 hex digest of ProjectedJSON (plus RootDeclaresBackups
	// bit), or "" when HasConcrete is false.
	Hash string
	// HasConcrete reports whether the schema contains any concrete enforcement.
	HasConcrete bool
	// RootDeclaresBackups reports whether the original root schema explicitly
	// declares a "backups" property. When false, system-managed top-level
	// "backups" written by MergeGroups/MergeResources is ignored during validation.
	RootDeclaresBackups bool
}

// decodeJSONStrict decodes rawJSON preserving exact numeric literals via json.Number.
func decodeJSONStrict(rawJSON string) (any, error) {
	dec := json.NewDecoder(strings.NewReader(rawJSON))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("meta JSON schema is not valid JSON: %w", err)
	}
	// Reject trailing garbage.
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("meta JSON schema contains trailing content")
	}
	return doc, nil
}

type walkBudget struct {
	nodes int
}

func (b *walkBudget) step(depth int) error {
	if depth > maxTraversalDepth {
		return fmt.Errorf("%w: nested more than %d levels", ErrSchemaBudgetExceeded, maxTraversalDepth)
	}
	b.nodes++
	if b.nodes > maxTraversalNodes {
		return fmt.Errorf("%w: more than %d schema nodes", ErrSchemaBudgetExceeded, maxTraversalNodes)
	}
	return nil
}

// isDraft07OrOlder reports whether the root $schema URI identifies Draft-04,
// Draft-06, or Draft-07 (where $ref ignores sibling keywords and definitions
// live under "definitions").
func isDraft07OrOlder(root map[string]any) bool {
	s, _ := root["$schema"].(string)
	return strings.Contains(s, "draft-04") || strings.Contains(s, "draft-06") || strings.Contains(s, "draft-07")
}

func defsKeyForRoot(root map[string]any) string {
	if isDraft07OrOlder(root) {
		return "definitions"
	}
	if _, hasDefs := root["$defs"]; hasDefs {
		return "$defs"
	}
	if _, hasDefinitions := root["definitions"]; hasDefinitions {
		return "definitions"
	}
	return "$defs"
}

// ValidateConcreteAnnotations checks every x-concrete annotation in rawJSON for
// type correctness and semantic soundness without descending into JSON instance
// data keywords (const, enum, default, examples).
func ValidateConcreteAnnotations(rawJSON string) error {
	if strings.TrimSpace(rawJSON) == "" {
		return nil
	}
	doc, err := decodeJSONStrict(rawJSON)
	if err != nil {
		return err
	}
	m, ok := doc.(map[string]any)
	if !ok {
		// Boolean root schema (true/false) carries no x-concrete keywords.
		return nil
	}
	budget := &walkBudget{}
	return validateAnnotationsNode(m, m, "", false, "", "", budget)
}

// validateAnnotationsNode walks a schema object.
//   - root: the document root for resolving local $ref targets in if/then/else checks.
//   - inheritedConcrete: effective concreteness inherited from ancestors.
//   - advisoryComb: non-empty ("oneOf"/"anyOf"/"not") if inside an advisory combinator.
//   - atomicConcreteComb: non-empty ("not"/"oneOf"/"anyOf"/"if") if inside a concrete atomic combinator
//     where opting out with x-concrete: false would invert/break semantics.
func validateAnnotationsNode(
	root map[string]any,
	node map[string]any,
	pointer string,
	inheritedConcrete bool,
	advisoryComb string,
	atomicConcreteComb string,
	budget *walkBudget,
) error {
	if err := budget.step(strings.Count(pointer, "/")); err != nil {
		return err
	}

	effective := inheritedConcrete
	if raw, exists := node[KeywordConcrete]; exists {
		b, ok := raw.(bool)
		if !ok {
			return fmt.Errorf("%w at %s: %s must be a boolean", ErrInvalidAnnotation, displayPointer(pointer), KeywordConcrete)
		}
		if b && advisoryComb != "" {
			return fmt.Errorf("%w at %s: x-concrete: true inside an advisory %s has no sound partial enforcement; mark the enclosing %s concrete instead",
				ErrInvalidAnnotation, displayPointer(pointer), advisoryComb, advisoryComb)
		}
		if !b && atomicConcreteComb != "" {
			return fmt.Errorf("%w at %s: x-concrete: false inside a concrete %s is not allowed because weakening a %s predicate inverts validation semantics",
				ErrInvalidAnnotation, displayPointer(pointer), atomicConcreteComb, atomicConcreteComb)
		}
		effective = b
	}

	// Definitions ($defs / definitions) are standalone subschemas whose
	// inheritance depends on their callers, not on the enclosing document's root.
	for _, defKey := range []string{"$defs", "definitions"} {
		if defs, ok := node[defKey].(map[string]any); ok {
			for _, k := range sortedKeys(defs) {
				if sub, ok := defs[k].(map[string]any); ok {
					childPtr := pointer + "/" + defKey + "/" + escapePointer(k)
					if err := validateAnnotationsNode(root, sub, childPtr, false, "", "", budget); err != nil {
						return err
					}
				}
			}
		}
	}

	// Standard object subschema maps.
	for _, mapKey := range []string{"properties", "patternProperties", "dependentSchemas"} {
		if m, ok := node[mapKey].(map[string]any); ok {
			for _, k := range sortedKeys(m) {
				if sub, ok := m[k].(map[string]any); ok {
					childPtr := pointer + "/" + mapKey + "/" + escapePointer(k)
					if err := validateAnnotationsNode(root, sub, childPtr, effective, advisoryComb, atomicConcreteComb, budget); err != nil {
						return err
					}
				}
			}
		}
	}

	// Draft-07 dependencies: values may be string arrays OR subschema objects.
	if deps, ok := node["dependencies"].(map[string]any); ok {
		for _, k := range sortedKeys(deps) {
			if sub, ok := deps[k].(map[string]any); ok {
				childPtr := pointer + "/dependencies/" + escapePointer(k)
				if err := validateAnnotationsNode(root, sub, childPtr, effective, advisoryComb, atomicConcreteComb, budget); err != nil {
					return err
				}
			}
		}
	}

	// Single-subschema keywords.
	for _, singleKey := range []string{"additionalProperties", "unevaluatedProperties", "additionalItems", "unevaluatedItems", "contains", "propertyNames"} {
		if sub, ok := node[singleKey].(map[string]any); ok {
			childPtr := pointer + "/" + singleKey
			if err := validateAnnotationsNode(root, sub, childPtr, effective, advisoryComb, atomicConcreteComb, budget); err != nil {
				return err
			}
		}
	}

	// items may be a single schema OR an array of schemas (draft-07).
	if items, ok := node["items"]; ok {
		switch iv := items.(type) {
		case map[string]any:
			if err := validateAnnotationsNode(root, iv, pointer+"/items", effective, advisoryComb, atomicConcreteComb, budget); err != nil {
				return err
			}
		case []any:
			for i, elem := range iv {
				if sub, ok := elem.(map[string]any); ok {
					childPtr := pointer + "/items/" + strconv.Itoa(i)
					if err := validateAnnotationsNode(root, sub, childPtr, effective, advisoryComb, atomicConcreteComb, budget); err != nil {
						return err
					}
				}
			}
		}
	}

	// prefixItems (2020-12).
	if pi, ok := node["prefixItems"].([]any); ok {
		for i, elem := range pi {
			if sub, ok := elem.(map[string]any); ok {
				childPtr := pointer + "/prefixItems/" + strconv.Itoa(i)
				if err := validateAnnotationsNode(root, sub, childPtr, effective, advisoryComb, atomicConcreteComb, budget); err != nil {
					return err
				}
			}
		}
	}

	// allOf (conjunction: partial concrete branches are sound).
	if allOf, ok := node["allOf"].([]any); ok {
		for i, elem := range allOf {
			if sub, ok := elem.(map[string]any); ok {
				childPtr := pointer + "/allOf/" + strconv.Itoa(i)
				if err := validateAnnotationsNode(root, sub, childPtr, effective, advisoryComb, atomicConcreteComb, budget); err != nil {
					return err
				}
			}
		}
	}

	// oneOf / anyOf.
	for _, combKey := range []string{"oneOf", "anyOf"} {
		if arr, ok := node[combKey].([]any); ok {
			nextAdv := advisoryComb
			nextAtomic := atomicConcreteComb
			if !effective && nextAdv == "" {
				nextAdv = combKey
			}
			if effective && nextAtomic == "" {
				nextAtomic = combKey
			}
			for i, elem := range arr {
				if sub, ok := elem.(map[string]any); ok {
					childPtr := pointer + "/" + combKey + "/" + strconv.Itoa(i)
					if err := validateAnnotationsNode(root, sub, childPtr, effective, nextAdv, nextAtomic, budget); err != nil {
						return err
					}
				}
			}
		}
	}

	// not.
	if notSub, ok := node["not"].(map[string]any); ok {
		nextAdv := advisoryComb
		nextAtomic := atomicConcreteComb
		if !effective && nextAdv == "" {
			nextAdv = "not"
		}
		if effective && nextAtomic == "" {
			nextAtomic = "not"
		}
		if err := validateAnnotationsNode(root, notSub, pointer+"/not", effective, nextAdv, nextAtomic, budget); err != nil {
			return err
		}
	}

	// if / then / else.
	if ifSub, ok := node["if"].(map[string]any); ok {
		// Check whether then/else have any concrete enforcement (following local $refs).
		thenHasConcrete := effective
		elseHasConcrete := effective
		if !effective {
			if tSub, ok := node["then"].(map[string]any); ok {
				thenHasConcrete = subtreeHasConcreteReachable(root, tSub, map[string]bool{}, 0)
			}
			if eSub, ok := node["else"].(map[string]any); ok {
				elseHasConcrete = subtreeHasConcreteReachable(root, eSub, map[string]bool{}, 0)
			}
		}
		// Placing x-concrete: true inside `if` when neither then nor else has concrete
		// enforcement has no validation effect in JSON Schema — reject explicitly.
		if !thenHasConcrete && !elseHasConcrete && subtreeHasConcreteReachable(root, ifSub, map[string]bool{}, 0) {
			return fmt.Errorf("%w at %s/if: x-concrete: true inside an if condition has no effect without concrete rules in then or else",
				ErrInvalidAnnotation, displayPointer(pointer))
		}
		// Inside `if` when enforced, opting out with x-concrete: false inverts the condition.
		nextAtomicIf := atomicConcreteComb
		if (effective || thenHasConcrete || elseHasConcrete) && nextAtomicIf == "" {
			nextAtomicIf = "if"
		}
		if err := validateAnnotationsNode(root, ifSub, pointer+"/if", effective || thenHasConcrete || elseHasConcrete, advisoryComb, nextAtomicIf, budget); err != nil {
			return err
		}
	}
	for _, branchKey := range []string{"then", "else"} {
		if sub, ok := node[branchKey].(map[string]any); ok {
			if err := validateAnnotationsNode(root, sub, pointer+"/"+branchKey, effective, advisoryComb, atomicConcreteComb, budget); err != nil {
				return err
			}
		}
	}

	return nil
}

// subtreeHasConcreteReachable reports whether any schema node reachable from raw
// (following local #/... $ref pointers with cycle detection, and skipping
// data-literal keywords and unreferenced $defs) carries x-concrete: true.
func subtreeHasConcreteReachable(root map[string]any, raw any, visited map[string]bool, depth int) bool {
	if depth > maxTraversalDepth {
		return false
	}
	sub, ok := raw.(map[string]any)
	if !ok {
		return false
	}
	if b, ok := sub[KeywordConcrete].(bool); ok && b {
		return true
	}
	if !isExplicitOptOut(sub) {
		if ref, ok := sub["$ref"].(string); ok && (ref == "#" || strings.HasPrefix(ref, "#/")) {
			if !visited[ref] {
				visited[ref] = true
				if target, err := resolveLocalPointer(root, ref); err == nil {
					if subtreeHasConcreteReachable(root, target, visited, depth+1) {
						return true
					}
				}
			}
		}
	}
	for _, mapKey := range []string{"properties", "patternProperties", "dependentSchemas", "dependencies"} {
		if m, ok := sub[mapKey].(map[string]any); ok {
			for _, v := range m {
				if child, ok := v.(map[string]any); ok && subtreeHasConcreteReachable(root, child, visited, depth+1) {
					return true
				}
			}
		}
	}
	for _, singleKey := range []string{"additionalProperties", "unevaluatedProperties", "additionalItems", "unevaluatedItems", "contains", "propertyNames", "not", "if", "then", "else"} {
		if child, ok := sub[singleKey].(map[string]any); ok && subtreeHasConcreteReachable(root, child, visited, depth+1) {
			return true
		}
	}
	if items, ok := sub["items"]; ok {
		switch iv := items.(type) {
		case map[string]any:
			if subtreeHasConcreteReachable(root, iv, visited, depth+1) {
				return true
			}
		case []any:
			for _, elem := range iv {
				if child, ok := elem.(map[string]any); ok && subtreeHasConcreteReachable(root, child, visited, depth+1) {
					return true
				}
			}
		}
	}
	for _, arrKey := range []string{"prefixItems", "allOf", "oneOf", "anyOf"} {
		if arr, ok := sub[arrKey].([]any); ok {
			for _, elem := range arr {
				if child, ok := elem.(map[string]any); ok && subtreeHasConcreteReachable(root, child, visited, depth+1) {
					return true
				}
			}
		}
	}
	return false
}

// ExtractConcreteSchema projects rawJSON into the concrete-only JSON Schema
// subset and computes its deterministic SHA-256 hash.
func ExtractConcreteSchema(rawJSON string) (Projection, error) {
	if strings.TrimSpace(rawJSON) == "" {
		return Projection{}, nil
	}
	if err := ValidateConcreteAnnotations(rawJSON); err != nil {
		return Projection{}, err
	}
	doc, err := decodeJSONStrict(rawJSON)
	if err != nil {
		return Projection{}, err
	}
	root, ok := doc.(map[string]any)
	if !ok {
		return Projection{}, nil
	}

	rootDeclaresBackups := false
	if props, ok := root["properties"].(map[string]any); ok {
		if _, declared := props["backups"]; declared {
			rootDeclaresBackups = true
		}
	}

	p := &projector{
		root:       root,
		draft07:    isDraft07OrOlder(root),
		defsKey:    defsKeyForRoot(root),
		synthDefs:  map[string]any{},
		refAliases: map[refModeKey]string{},
		inProgress: map[refModeKey]bool{},
		budget:     &walkBudget{},
	}

	projected, hasConcrete, err := p.project(root, false, false, 0)
	if err != nil {
		return Projection{}, err
	}
	if !hasConcrete {
		return Projection{RootDeclaresBackups: rootDeclaresBackups}, nil
	}

	outMap, ok := projected.(map[string]any)
	if !ok {
		// Root boolean schema (should only happen if root itself were boolean,
		// which already returned above, or a trivial wrap).
		outMap = map[string]any{}
	}
	if s, ok := root["$schema"].(string); ok && s != "" {
		outMap["$schema"] = s
	}
	if len(p.synthDefs) > 0 {
		outMap[p.defsKey] = p.synthDefs
	}

	canonical, err := marshalCanonicalJSON(outMap)
	if err != nil {
		return Projection{}, err
	}
	sum := sha256.New()
	sum.Write(canonical)
	if rootDeclaresBackups {
		sum.Write([]byte("|backups=declared"))
	} else {
		sum.Write([]byte("|backups=exempt"))
	}
	hash := hex.EncodeToString(sum.Sum(nil))

	return Projection{
		ProjectedJSON:       canonical,
		Hash:                hash,
		HasConcrete:         true,
		RootDeclaresBackups: rootDeclaresBackups,
	}, nil
}

type projMode int

const (
	modeAdvisory  projMode = 0
	modeConcrete  projMode = 1
	modeCondition projMode = 2 // full/condition mode for `if` predicates (preserves all constraints, rewrites local $refs)
)

type refModeKey struct {
	pointer string
	mode    projMode
}

type projector struct {
	root       map[string]any
	draft07    bool
	defsKey    string
	synthDefs  map[string]any
	refAliases map[refModeKey]string
	inProgress map[refModeKey]bool
	nextAlias  int
	budget     *walkBudget
}

// isUnsupportedConcreteConstruct checks for dynamic/anchor/subschema-$id constructs
// inside a concrete or condition-projected subschema that cannot be safely rewritten.
func checkUnsupportedConstructs(node map[string]any, depth int) error {
	for _, kw := range []string{"$dynamicRef", "$dynamicAnchor", "$anchor"} {
		if _, present := node[kw]; present {
			return fmt.Errorf("%w: %s is not supported inside concrete schema rules; use local #/$defs/... references", ErrUnsupportedConcreteConstruct, kw)
		}
	}
	if depth > 0 {
		if _, hasID := node["$id"]; hasID {
			return fmt.Errorf("%w: nested $id is not supported inside concrete schema rules", ErrUnsupportedConcreteConstruct)
		}
	}
	if ref, ok := node["$ref"].(string); ok && ref != "" {
		if !strings.HasPrefix(ref, "#/") && ref != "#" {
			return fmt.Errorf("%w: $ref %q is not a local JSON pointer (#/...); use local #/$defs references", ErrUnsupportedConcreteConstruct, ref)
		}
	}
	return nil
}

// resolveLocalPointer resolves a local RFC 6901 JSON Pointer ("#" or "#/...").
func resolveLocalPointer(root map[string]any, ref string) (any, error) {
	if ref == "#" {
		return root, nil
	}
	if !strings.HasPrefix(ref, "#/") {
		return nil, fmt.Errorf("%w: $ref %q is not a local JSON pointer", ErrUnsupportedConcreteConstruct, ref)
	}
	parts := strings.Split(ref[2:], "/")
	var cur any = root
	for _, raw := range parts {
		token := unescapePointer(raw)
		switch cv := cur.(type) {
		case map[string]any:
			next, ok := cv[token]
			if !ok {
				return nil, fmt.Errorf("unresolved local $ref %q", ref)
			}
			cur = next
		case []any:
			idx, err := strconv.Atoi(token)
			if err != nil || idx < 0 || idx >= len(cv) {
				return nil, fmt.Errorf("unresolved local $ref %q", ref)
			}
			cur = cv[idx]
		default:
			return nil, fmt.Errorf("unresolved local $ref %q", ref)
		}
	}
	return cur, nil
}

// resolvePointer resolves a local RFC 6901 JSON Pointer ("#" or "#/...").
func (p *projector) resolvePointer(ref string) (any, error) {
	return resolveLocalPointer(p.root, ref)
}

// isDirectlyConcreteProperty reports whether propSchema is itself directly
// marked concrete (either x-concrete: true on the wrapper, or via a transitive
// cycle-safe local $ref chain whose target has x-concrete: true and no hop
// explicitly opted out with x-concrete: false).
func (p *projector) isDirectlyConcreteProperty(raw any, seen map[string]bool, depth int) bool {
	if depth > maxTraversalDepth {
		return false
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return false
	}
	if b, has := m[KeywordConcrete].(bool); has {
		return b
	}
	ref, ok := m["$ref"].(string)
	if !ok || ref == "" || (!strings.HasPrefix(ref, "#/") && ref != "#") {
		return false
	}
	if seen[ref] {
		return false
	}
	seen[ref] = true
	target, err := p.resolvePointer(ref)
	if err != nil {
		return false
	}
	return p.isDirectlyConcreteProperty(target, seen, depth+1)
}

func isExplicitOptOut(raw any) bool {
	m, ok := raw.(map[string]any)
	if !ok {
		return false
	}
	b, has := m[KeywordConcrete].(bool)
	return has && !b
}

// isTransitivelyOptedOut reports whether propSchema is explicitly opted out
// via x-concrete: false directly OR via a cycle-safe local $ref chain whose
// target has x-concrete: false (and no wrapper hop explicitly sets x-concrete: true).
func (p *projector) isTransitivelyOptedOut(raw any, seen map[string]bool, depth int) bool {
	if depth > maxTraversalDepth {
		return false
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return false
	}
	if b, has := m[KeywordConcrete].(bool); has {
		return !b
	}
	ref, ok := m["$ref"].(string)
	if !ok || ref == "" || (!strings.HasPrefix(ref, "#/") && ref != "#") {
		return false
	}
	if seen[ref] {
		return false
	}
	seen[ref] = true
	target, err := p.resolvePointer(ref)
	if err != nil {
		return false
	}
	return p.isTransitivelyOptedOut(target, seen, depth+1)
}

// specializeRef projects the local JSON Pointer target under the requested mode
// into a synthesized definition in p.synthDefs, returning the rewritten "$ref"
// string and whether the target yielded any concrete rules.
func (p *projector) specializeRef(ref string, mode projMode, depth int) (string, bool, error) {
	if !strings.HasPrefix(ref, "#/") && ref != "#" {
		if mode == modeAdvisory {
			// Advisory non-pointer ref is ignored unless concrete.
			return "", false, nil
		}
		return "", false, fmt.Errorf("%w: $ref %q is not a local JSON pointer (#/...)", ErrUnsupportedConcreteConstruct, ref)
	}
	key := refModeKey{pointer: ref, mode: mode}
	if alias, exists := p.refAliases[key]; exists {
		return "#/" + p.defsKey + "/" + alias, true, nil
	}

	target, err := p.resolvePointer(ref)
	if err != nil {
		if mode == modeAdvisory {
			return "", false, nil
		}
		return "", false, err
	}

	// For advisory refs, check cycle-safe reachability before allocating an alias
	// so purely advisory recursive $defs never produce a false HasConcrete: true.
	if mode == modeAdvisory && !subtreeHasConcreteReachable(p.root, target, map[string]bool{ref: true}, 0) {
		return "", false, nil
	}

	// Pre-allocate alias before recursing so self/mutual recursion terminates cleanly.
	prefix := "__a_"
	if mode == modeConcrete {
		prefix = "__c_"
	} else if mode == modeCondition {
		prefix = "__if_"
	}
	alias := prefix + strconv.Itoa(p.nextAlias)
	p.nextAlias++
	p.refAliases[key] = alias
	p.inProgress[key] = true

	var projected any
	var hasConcrete bool
	if mode == modeCondition {
		projected, err = p.projectCondition(target, depth+1)
		hasConcrete = err == nil
	} else {
		projected, hasConcrete, err = p.project(target, mode == modeConcrete, false, depth+1)
	}
	delete(p.inProgress, key)
	if err != nil {
		delete(p.refAliases, key)
		return "", false, err
	}
	if !hasConcrete {
		delete(p.refAliases, key)
		return "", false, nil
	}
	p.synthDefs[alias] = projected
	return "#/" + p.defsKey + "/" + alias, true, nil
}

// projectCondition copies a condition schema (`if` branch) verbatim while
// stripping x-concrete and rewriting any local #/... $refs into p.synthDefs so
// no dangling pointers exist in the projected output.
func (p *projector) projectCondition(raw any, depth int) (any, error) {
	if err := p.budget.step(depth); err != nil {
		return nil, err
	}
	switch v := raw.(type) {
	case bool:
		return v, nil
	case map[string]any:
		if err := checkUnsupportedConstructs(v, depth); err != nil {
			return nil, err
		}
		if ref, hasRef := v["$ref"].(string); hasRef && p.draft07 {
			rewritten, _, err := p.specializeRef(ref, modeCondition, depth)
			if err != nil {
				return nil, err
			}
			return map[string]any{"$ref": rewritten}, nil
		}
		out := make(map[string]any, len(v))
		for _, k := range sortedKeys(v) {
			if k == KeywordConcrete || k == "$defs" || k == "definitions" || k == "$schema" {
				continue
			}
			val := v[k]
			switch k {
			case "$ref":
				if refStr, ok := val.(string); ok {
					rewritten, _, err := p.specializeRef(refStr, modeCondition, depth)
					if err != nil {
						return nil, err
					}
					out["$ref"] = rewritten
				}
			case "const", "enum", "default", "examples":
				out[k] = val
			case "properties", "patternProperties", "dependentSchemas":
				if m, ok := val.(map[string]any); ok {
					pm := make(map[string]any, len(m))
					for _, pk := range sortedKeys(m) {
						pv, err := p.projectCondition(m[pk], depth+1)
						if err != nil {
							return nil, err
						}
						pm[pk] = pv
					}
					out[k] = pm
				}
			case "dependencies":
				if m, ok := val.(map[string]any); ok {
					pm := make(map[string]any, len(m))
					for _, pk := range sortedKeys(m) {
						if sub, ok := m[pk].(map[string]any); ok {
							pv, err := p.projectCondition(sub, depth+1)
							if err != nil {
								return nil, err
							}
							pm[pk] = pv
						} else if b, ok := m[pk].(bool); ok {
							pm[pk] = b
						} else {
							pm[pk] = m[pk]
						}
					}
					out[k] = pm
				}
			case "additionalProperties", "unevaluatedProperties", "additionalItems", "unevaluatedItems", "contains", "propertyNames", "not", "if", "then", "else":
				pv, err := p.projectCondition(val, depth+1)
				if err != nil {
					return nil, err
				}
				out[k] = pv
			case "items":
				switch iv := val.(type) {
				case []any:
					arr := make([]any, len(iv))
					for i, elem := range iv {
						pv, err := p.projectCondition(elem, depth+1)
						if err != nil {
							return nil, err
						}
						arr[i] = pv
					}
					out[k] = arr
				default:
					pv, err := p.projectCondition(val, depth+1)
					if err != nil {
						return nil, err
					}
					out[k] = pv
				}
			case "prefixItems", "allOf", "oneOf", "anyOf":
				if arr, ok := val.([]any); ok {
					outArr := make([]any, len(arr))
					for i, elem := range arr {
						pv, err := p.projectCondition(elem, depth+1)
						if err != nil {
							return nil, err
						}
						outArr[i] = pv
					}
					out[k] = outArr
				}
			default:
				out[k] = val
			}
		}
		return out, nil
	default:
		return raw, nil
	}
}

// project extracts the concrete subset of a schema node.
// When emitPermissiveOnOptOut is true and the node explicitly opts out via
// x-concrete: false with no deeper concrete descendants, project returns ({}, true, nil)
// so enclosing additionalProperties/unevaluatedProperties/items: false cannot reject it.
func (p *projector) project(raw any, inheritedConcrete bool, emitPermissiveOnOptOut bool, depth int) (any, bool, error) {
	if err := p.budget.step(depth); err != nil {
		return nil, false, err
	}
	switch v := raw.(type) {
	case bool:
		if inheritedConcrete {
			return v, true, nil
		}
		return nil, false, nil
	case map[string]any:
		effective := inheritedConcrete
		explicitOptOut := false
		if b, has := v[KeywordConcrete].(bool); has {
			effective = b
			if !b {
				explicitOptOut = true
			}
		}
		if effective {
			proj, err := p.projectConcreteNode(v, depth)
			if err != nil {
				return nil, false, err
			}
			return proj, true, nil
		}
		proj, hasConcrete, err := p.projectAdvisoryNode(v, depth)
		if err != nil {
			return nil, false, err
		}
		if !hasConcrete {
			if explicitOptOut && emitPermissiveOnOptOut {
				return map[string]any{}, true, nil
			}
			return nil, false, nil
		}
		return proj, true, nil
	default:
		return nil, false, nil
	}
}

func (p *projector) projectConcreteNode(node map[string]any, depth int) (map[string]any, error) {
	if err := checkUnsupportedConstructs(node, depth); err != nil {
		return nil, err
	}

	// Draft-04/06/07: $ref ignores sibling keywords; emit only the rewritten $ref,
	// or a permissive "{}" schema if the target opted out completely.
	if ref, hasRef := node["$ref"].(string); hasRef && p.draft07 {
		rewritten, hasRefConcrete, err := p.specializeRef(ref, modeConcrete, depth)
		if err != nil {
			return nil, err
		}
		if !hasRefConcrete {
			return map[string]any{}, nil
		}
		return map[string]any{"$ref": rewritten}, nil
	}

	optedOutProps := map[string]bool{}
	if props, ok := node["properties"].(map[string]any); ok {
		for k, sub := range props {
			if p.isTransitivelyOptedOut(sub, map[string]bool{}, 0) {
				optedOutProps[k] = true
			}
		}
	}

	out := make(map[string]any, len(node))
	for _, k := range sortedKeys(node) {
		if k == KeywordConcrete || k == "$defs" || k == "definitions" || k == "$schema" {
			continue
		}
		val := node[k]
		switch k {
		case "$ref":
			if refStr, ok := val.(string); ok {
				rewritten, hasRefConcrete, err := p.specializeRef(refStr, modeConcrete, depth)
				if err != nil {
					return nil, err
				}
				if hasRefConcrete {
					out["$ref"] = rewritten
				}
			}
		case "const", "enum", "default", "examples":
			// JSON instance literals: copy verbatim, never inspect as schemas.
			out[k] = val
		case "required":
			if reqArr, ok := val.([]any); ok {
				kept := make([]any, 0, len(reqArr))
				for _, item := range reqArr {
					if name, ok := item.(string); ok && !optedOutProps[name] {
						kept = append(kept, name)
					}
				}
				if len(kept) > 0 {
					out["required"] = kept
				}
			}
		case "dependentRequired":
			if dr, ok := val.(map[string]any); ok {
				outDR := make(map[string]any, len(dr))
				for _, trigger := range sortedKeys(dr) {
					if arr, ok := dr[trigger].([]any); ok {
						kept := make([]any, 0, len(arr))
						for _, item := range arr {
							if name, ok := item.(string); ok && !optedOutProps[name] {
								kept = append(kept, name)
							}
						}
						if len(kept) > 0 {
							outDR[trigger] = kept
						}
					}
				}
				if len(outDR) > 0 {
					out["dependentRequired"] = outDR
				}
			}
		case "properties":
			if props, ok := val.(map[string]any); ok {
				outProps := make(map[string]any, len(props))
				for _, pk := range sortedKeys(props) {
					// Emit permissive "{}" for opted-out properties so
					// additionalProperties/unevaluatedProperties: false never rejects them.
					pv, okProj, err := p.project(props[pk], true, true, depth+1)
					if err != nil {
						return nil, err
					}
					if okProj {
						outProps[pk] = pv
					}
				}
				if len(outProps) > 0 {
					out["properties"] = outProps
				}
			}
		case "patternProperties":
			if pp, ok := val.(map[string]any); ok {
				outPP := make(map[string]any, len(pp))
				for _, pk := range sortedKeys(pp) {
					pv, okProj, err := p.project(pp[pk], true, true, depth+1)
					if err != nil {
						return nil, err
					}
					if okProj {
						outPP[pk] = pv
					}
				}
				if len(outPP) > 0 {
					out["patternProperties"] = outPP
				}
			}
		case "dependentSchemas":
			if ds, ok := val.(map[string]any); ok {
				outDS := make(map[string]any, len(ds))
				for _, pk := range sortedKeys(ds) {
					pv, okProj, err := p.project(ds[pk], true, false, depth+1)
					if err != nil {
						return nil, err
					}
					if okProj {
						outDS[pk] = pv
					}
				}
				if len(outDS) > 0 {
					out["dependentSchemas"] = outDS
				}
			}
		case "dependencies":
			if deps, ok := val.(map[string]any); ok {
				outDeps := make(map[string]any, len(deps))
				for _, pk := range sortedKeys(deps) {
					switch dv := deps[pk].(type) {
					case []any:
						kept := make([]any, 0, len(dv))
						for _, item := range dv {
							if name, ok := item.(string); ok && !optedOutProps[name] {
								kept = append(kept, name)
							}
						}
						if len(kept) > 0 {
							outDeps[pk] = kept
						}
					default:
						pv, okProj, err := p.project(dv, true, false, depth+1)
						if err != nil {
							return nil, err
						}
						if okProj {
							outDeps[pk] = pv
						}
					}
				}
				if len(outDeps) > 0 {
					out["dependencies"] = outDeps
				}
			}
		case "additionalProperties", "unevaluatedProperties", "additionalItems", "unevaluatedItems", "contains", "propertyNames":
			pv, okProj, err := p.project(val, true, false, depth+1)
			if err != nil {
				return nil, err
			}
			if okProj {
				out[k] = pv
			}
		case "items":
			switch iv := val.(type) {
			case []any:
				outArr := make([]any, len(iv))
				for i, elem := range iv {
					// Emit "{}" for opted-out tuple positions so indices never shift.
					pv, okProj, err := p.project(elem, true, true, depth+1)
					if err != nil {
						return nil, err
					}
					if okProj {
						outArr[i] = pv
					} else {
						outArr[i] = map[string]any{}
					}
				}
				out["items"] = outArr
			default:
				_, hasUnevalItems := node["unevaluatedItems"]
				pv, okProj, err := p.project(val, true, hasUnevalItems, depth+1)
				if err != nil {
					return nil, err
				}
				if okProj {
					out["items"] = pv
				}
			}
		case "prefixItems":
			if arr, ok := val.([]any); ok {
				outArr := make([]any, len(arr))
				for i, elem := range arr {
					pv, okProj, err := p.project(elem, true, true, depth+1)
					if err != nil {
						return nil, err
					}
					if okProj {
						outArr[i] = pv
					} else {
						outArr[i] = map[string]any{}
					}
				}
				out["prefixItems"] = outArr
			}
		case "allOf", "oneOf", "anyOf":
			if arr, ok := val.([]any); ok {
				outArr := make([]any, 0, len(arr))
				for _, elem := range arr {
					pv, okProj, err := p.project(elem, true, false, depth+1)
					if err != nil {
						return nil, err
					}
					if okProj {
						outArr = append(outArr, pv)
					}
				}
				if len(outArr) > 0 {
					out[k] = outArr
				}
			}
		case "not":
			pv, err := p.projectCondition(val, depth+1)
			if err != nil {
				return nil, err
			}
			out["not"] = pv
		case "if":
			// Project `if` in condition mode (preserves predicate intact, rewrites local $refs).
			pv, err := p.projectCondition(val, depth+1)
			if err != nil {
				return nil, err
			}
			out["if"] = pv
		case "then", "else":
			pv, okProj, err := p.project(val, true, false, depth+1)
			if err != nil {
				return nil, err
			}
			if okProj {
				out[k] = pv
			}
		default:
			out[k] = val
		}
	}

	// If `if` was present but both `then` and `else` opted out completely, drop `if`.
	if _, hasIf := out["if"]; hasIf {
		_, hasThen := out["then"]
		_, hasElse := out["else"]
		if !hasThen && !hasElse {
			delete(out, "if")
		}
	}

	return out, nil
}

func (p *projector) projectAdvisoryNode(node map[string]any, depth int) (map[string]any, bool, error) {
	out := map[string]any{}

	// Local $ref on an advisory node: project target in advisory mode so any
	// concrete fields inside the referenced definition are enforced, UNLESS this
	// wrapper node explicitly opted out via x-concrete: false.
	if !isExplicitOptOut(node) {
		if ref, hasRef := node["$ref"].(string); hasRef && ref != "" {
			rewritten, hasTargetConcrete, err := p.specializeRef(ref, modeAdvisory, depth)
			if err != nil {
				return nil, false, err
			}
			if p.draft07 {
				if hasTargetConcrete {
					return map[string]any{"$ref": rewritten}, true, nil
				}
				return nil, false, nil
			}
			if hasTargetConcrete {
				out["$ref"] = rewritten
			}
		}
	} else if p.draft07 {
		if _, hasRef := node["$ref"].(string); hasRef {
			return nil, false, nil
		}
	}

	// properties + required filtering.
	if props, ok := node["properties"].(map[string]any); ok {
		outProps := map[string]any{}
		for _, pk := range sortedKeys(props) {
			pv, hasProj, err := p.project(props[pk], false, false, depth+1)
			if err != nil {
				return nil, false, err
			}
			if hasProj {
				outProps[pk] = pv
			}
		}
		if len(outProps) > 0 {
			out["properties"] = outProps
		}

		if reqArr, ok := node["required"].([]any); ok {
			kept := make([]any, 0, len(reqArr))
			for _, item := range reqArr {
				name, ok := item.(string)
				if !ok {
					continue
				}
				if sub, exists := props[name]; exists && p.isDirectlyConcreteProperty(sub, map[string]bool{}, 0) {
					kept = append(kept, name)
				}
			}
			if len(kept) > 0 {
				out["required"] = kept
			}
		}
	}

	// patternProperties.
	if pp, ok := node["patternProperties"].(map[string]any); ok {
		outPP := map[string]any{}
		for _, pk := range sortedKeys(pp) {
			pv, hasProj, err := p.project(pp[pk], false, false, depth+1)
			if err != nil {
				return nil, false, err
			}
			if hasProj {
				outPP[pk] = pv
			}
		}
		if len(outPP) > 0 {
			out["patternProperties"] = outPP
		}
	}

	// dependentSchemas.
	if ds, ok := node["dependentSchemas"].(map[string]any); ok {
		outDS := map[string]any{}
		for _, pk := range sortedKeys(ds) {
			pv, hasProj, err := p.project(ds[pk], false, false, depth+1)
			if err != nil {
				return nil, false, err
			}
			if hasProj {
				outDS[pk] = pv
			}
		}
		if len(outDS) > 0 {
			out["dependentSchemas"] = outDS
		}
	}

	// Draft-07 schema-form dependencies (array-form is advisory under advisory parent).
	if deps, ok := node["dependencies"].(map[string]any); ok {
		outDeps := map[string]any{}
		for _, pk := range sortedKeys(deps) {
			if sub, ok := deps[pk].(map[string]any); ok {
				pv, hasProj, err := p.project(sub, false, false, depth+1)
				if err != nil {
					return nil, false, err
				}
				if hasProj {
					outDeps[pk] = pv
				}
			}
		}
		if len(outDeps) > 0 {
			out["dependencies"] = outDeps
		}
	}

	// Schema-valued additionalProperties / unevaluatedProperties / unevaluatedItems / propertyNames.
	for _, singleKey := range []string{"additionalProperties", "unevaluatedProperties", "unevaluatedItems", "propertyNames"} {
		if sub, ok := node[singleKey].(map[string]any); ok {
			pv, hasProj, err := p.project(sub, false, false, depth+1)
			if err != nil {
				return nil, false, err
			}
			if hasProj {
				out[singleKey] = pv
			}
		}
	}

	// If concrete additionalProperties or unevaluatedProperties was emitted on an
	// advisory object, preserve permissive "{}" placeholders for sibling advisory
	// properties and patternProperties so they are not rejected/re-validated.
	_, hasAddProps := out["additionalProperties"]
	_, hasUnevalProps := out["unevaluatedProperties"]
	if hasAddProps || hasUnevalProps {
		if props, ok := node["properties"].(map[string]any); ok && len(props) > 0 {
			outProps, _ := out["properties"].(map[string]any)
			if outProps == nil {
				outProps = map[string]any{}
			}
			for _, pk := range sortedKeys(props) {
				if _, exists := outProps[pk]; !exists {
					outProps[pk] = map[string]any{}
				}
			}
			out["properties"] = outProps
		}
		if pp, ok := node["patternProperties"].(map[string]any); ok && len(pp) > 0 {
			outPP, _ := out["patternProperties"].(map[string]any)
			if outPP == nil {
				outPP = map[string]any{}
			}
			for _, pk := range sortedKeys(pp) {
				if _, exists := outPP[pk]; !exists {
					outPP[pk] = map[string]any{}
				}
			}
			out["patternProperties"] = outPP
		}
	}

	// Arrays: items (single or draft-07 array), additionalItems, prefixItems, contains.
	_, hasUnevalItems := out["unevaluatedItems"]
	if items, ok := node["items"]; ok {
		switch iv := items.(type) {
		case map[string]any:
			pv, hasProj, err := p.project(iv, false, hasUnevalItems, depth+1)
			if err != nil {
				return nil, false, err
			}
			if hasProj {
				out["items"] = pv
			} else if hasUnevalItems {
				out["items"] = map[string]any{}
			}
		case []any:
			outArr := make([]any, len(iv))
			anyConcrete := false
			for i, elem := range iv {
				pv, hasProj, err := p.project(elem, false, false, depth+1)
				if err != nil {
					return nil, false, err
				}
				if hasProj {
					outArr[i] = pv
					anyConcrete = true
				} else {
					outArr[i] = map[string]any{}
				}
			}
			var addProj any
			var addHas bool
			if addItems, ok := node["additionalItems"].(map[string]any); ok {
				var err error
				addProj, addHas, err = p.project(addItems, false, false, depth+1)
				if err != nil {
					return nil, false, err
				}
			}
			if anyConcrete || addHas {
				out["items"] = outArr
				if addHas {
					out["additionalItems"] = addProj
				}
			}
		}
	}

	if pi, ok := node["prefixItems"].([]any); ok {
		outArr := make([]any, len(pi))
		anyConcrete := false
		for i, elem := range pi {
			pv, hasProj, err := p.project(elem, false, false, depth+1)
			if err != nil {
				return nil, false, err
			}
			if hasProj {
				outArr[i] = pv
				anyConcrete = true
			} else {
				outArr[i] = map[string]any{}
			}
		}
		_, hasItems := out["items"]
		if anyConcrete || hasItems || hasUnevalItems {
			out["prefixItems"] = outArr
		}
	}

	if contains, ok := node["contains"].(map[string]any); ok {
		pv, hasProj, err := p.project(contains, false, false, depth+1)
		if err != nil {
			return nil, false, err
		}
		if hasProj {
			out["contains"] = pv
			if p.isDirectlyConcreteProperty(contains, map[string]bool{}, 0) {
				if v, ok := node["minContains"]; ok {
					out["minContains"] = v
				}
				if v, ok := node["maxContains"]; ok {
					out["maxContains"] = v
				}
			}
		}
	}

	// allOf (conjunction: project concrete branches).
	if allOf, ok := node["allOf"].([]any); ok {
		outArr := make([]any, 0, len(allOf))
		for _, elem := range allOf {
			pv, hasProj, err := p.project(elem, false, false, depth+1)
			if err != nil {
				return nil, false, err
			}
			if hasProj {
				outArr = append(outArr, pv)
			}
		}
		if len(outArr) > 0 {
			out["allOf"] = outArr
		}
	}

	// if / then / else under advisory parent: if then or else has concrete
	// parts, preserve `if` (with local $refs rewritten) and project then/else.
	if ifRaw, hasIf := node["if"]; hasIf {
		var thenProj, elseProj any
		var thenHas, elseHas bool
		if tRaw, ok := node["then"]; ok {
			var err error
			thenProj, thenHas, err = p.project(tRaw, false, false, depth+1)
			if err != nil {
				return nil, false, err
			}
		}
		if eRaw, ok := node["else"]; ok {
			var err error
			elseProj, elseHas, err = p.project(eRaw, false, false, depth+1)
			if err != nil {
				return nil, false, err
			}
		}
		if thenHas || elseHas {
			ifProj, err := p.projectCondition(ifRaw, depth+1)
			if err != nil {
				return nil, false, err
			}
			out["if"] = ifProj
			if thenHas {
				out["then"] = thenProj
			}
			if elseHas {
				out["else"] = elseProj
			}
		}
	}

	if len(out) == 0 {
		return nil, false, nil
	}
	return out, true, nil
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func escapePointer(token string) string {
	token = strings.ReplaceAll(token, "~", "~0")
	token = strings.ReplaceAll(token, "/", "~1")
	return token
}

func unescapePointer(token string) string {
	token = strings.ReplaceAll(token, "~1", "/")
	token = strings.ReplaceAll(token, "~0", "~")
	return token
}

func displayPointer(ptr string) string {
	if ptr == "" {
		return "#"
	}
	return "#" + ptr
}

// marshalCanonicalJSON encodes v deterministically with sorted map keys and
// exact json.Number preservation.
func marshalCanonicalJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	if err := writeCanonicalJSON(&buf, v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeCanonicalJSON(buf *bytes.Buffer, v any) error {
	switch tv := v.(type) {
	case nil:
		buf.WriteString("null")
	case bool:
		if tv {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case json.Number:
		buf.WriteString(tv.String())
	case string:
		b, err := json.Marshal(tv)
		if err != nil {
			return err
		}
		buf.Write(b)
	case []any:
		buf.WriteByte('[')
		for i, elem := range tv {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeCanonicalJSON(buf, elem); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case map[string]any:
		buf.WriteByte('{')
		for i, k := range sortedKeys(tv) {
			if i > 0 {
				buf.WriteByte(',')
			}
			kb, err := json.Marshal(k)
			if err != nil {
				return err
			}
			buf.Write(kb)
			buf.WriteByte(':')
			if err := writeCanonicalJSON(buf, tv[k]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	default:
		b, err := json.Marshal(tv)
		if err != nil {
			return err
		}
		buf.Write(b)
	}
	return nil
}
