package application_context

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// AppGrantError is one problem with a grant set, at a JSON path in the body the
// author sent ("grants[0].config.fields[1].maxLength"). Code is "invalid" (a
// 422) or "forbidden" (a 403: the saver lacks the right to name that group).
type AppGrantError struct {
	Path    string `json:"path"`
	Message string `json:"message"`
	Code    string `json:"code"`
}

func (e AppGrantError) Error() string { return e.Path + ": " + e.Message }

// AppGrantErrors is every problem found. A grant set is rejected whole when it
// holds any.
type AppGrantErrors []AppGrantError

func (e AppGrantErrors) Error() string {
	parts := make([]string, len(e))
	for i, err := range e {
		parts[i] = err.Error()
	}
	return strings.Join(parts, "; ")
}

// Forbidden reports whether any problem is a permission failure, which the
// route answers with 403 rather than 422.
func (e AppGrantErrors) Forbidden() bool {
	for _, err := range e {
		if err.Code == "forbidden" {
			return true
		}
	}
	return false
}

func (e *AppGrantErrors) add(path, format string, args ...any) {
	*e = append(*e, AppGrantError{Path: path, Message: fmt.Sprintf(format, args...), Code: "invalid"})
}

func (e *AppGrantErrors) forbid(path, format string, args ...any) {
	*e = append(*e, AppGrantError{Path: path, Message: fmt.Sprintf(format, args...), Code: "forbidden"})
}

// AppPrivateField names a private field of a stored collection grant.
type AppPrivateField struct {
	Grant string // the grant's label
	Field string
}

// AppGrantEnv is what the validator needs to know about the rest of the
// system: which groups, note types and tags exist, what the saver may do, and
// which private fields other grants declare. *MahresourcesContext provides it
// (NoteAppGrantEnv); tests use an in-memory fake.
type AppGrantEnv interface {
	GroupExists(id uint) (bool, error)
	// CanWriteGroup reports whether the saver may write into the group, and
	// CanSeeGroup whether it is inside what the saver can see.
	CanWriteGroup(id uint) (bool, error)
	CanSeeGroup(id uint) (bool, error)
	NoteTypeExists(id uint) (bool, error)
	MissingTags(ids []uint) ([]uint, error)
	// Unconfined reports that the saver is not confined to a subtree (an admin,
	// an unscoped user, or anyone with auth off).
	Unconfined() bool
	// GroupInSubtree reports whether group is root or lies below it.
	GroupInSubtree(group, root uint) (bool, error)
	// PrivateFieldsElsewhere lists the private fields of stored collection
	// grants outside blockID that a query with the given scope could reach:
	// every grant in an app block of noteID, and every grant (in any note)
	// whose group lies inside scopeGroupID's subtree, or all of them when
	// everything is set. The block's own stored grants are excluded because
	// the save replaces them.
	PrivateFieldsElsewhere(noteID, blockID, scopeGroupID uint, everything bool) ([]AppPrivateField, error)
}

// AppGrantValidation is the context of one grant-set save.
type AppGrantValidation struct {
	NoteID, BlockID uint
	// AllowNewGroup accepts "groupId": "new" (create_app and the editor); the
	// caller creates the group before storing.
	AllowNewGroup bool
}

// ValidateAppGrants validates a whole grant set (the JSON array of grants) and
// returns the effective grants, or every problem found. The set is valid or
// rejected as a whole.
func ValidateAppGrants(env AppGrantEnv, v AppGrantValidation, raw json.RawMessage) ([]AppGrant, AppGrantErrors) {
	var errs AppGrantErrors
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		var syn *json.SyntaxError
		if errors.As(err, &syn) {
			errs.add("grants", "is not valid JSON: %v", err)
		} else {
			errs.add("grants", "must be an array of grants")
		}
		return nil, errs
	}
	if len(items) > AppMaxGrantsPerBlock {
		errs.add("grants", "an app block can have at most %d grants; got %d", AppMaxGrantsPerBlock, len(items))
		return nil, errs
	}

	grants := make([]AppGrant, 0, len(items))
	seen := map[string]int{}
	for i, item := range items {
		path := fmt.Sprintf("grants[%d]", i)
		g, ok := validateOneGrant(env, v, item, path, &errs)
		if !ok {
			grants = append(grants, AppGrant{})
			continue
		}
		if prev, dup := seen[g.Name]; dup {
			errs.add(path+".name", "%q is used twice (also grants[%d])", g.Name, prev)
		}
		seen[g.Name] = i
		grants = append(grants, g)
	}

	checkQueriesAgainstPrivateFields(env, v, grants, &errs)
	if len(errs) > 0 {
		return nil, errs
	}
	return grants, nil
}

func validateOneGrant(env AppGrantEnv, v AppGrantValidation, raw json.RawMessage, path string, errs *AppGrantErrors) (AppGrant, bool) {
	var g AppGrant
	before := len(*errs)
	obj, ok := decodeExactObject(raw, AppGrantKeyTable["grant"], path, errs)
	if !ok {
		return g, false
	}

	if name, present := stringKey(obj, "name", path, errs); !present {
		errs.add(path+".name", "is required")
	} else if !appGrantNameRE.MatchString(name) {
		errs.add(path+".name", "must match [a-z][a-z0-9_]{0,39}")
	} else {
		g.Name = name
	}

	if kind, present := stringKey(obj, "kind", path, errs); !present {
		errs.add(path+".kind", "is required")
	} else if kind != AppKindCollection && kind != AppKindQuery {
		errs.add(path+".kind", "must be collection or query")
	} else {
		g.Kind = kind
	}

	if label, present := stringKey(obj, "label", path, errs); !present {
		errs.add(path+".label", "is required")
	} else {
		g.Label = label
		checkLabel(label, path+".label", errs)
	}

	cfgRaw, present := obj["config"]
	if !present {
		errs.add(path+".config", "is required")
		return g, false
	}
	switch g.Kind {
	case AppKindCollection:
		g.Collection, g.NewGroup = validateCollectionConfig(env, v, cfgRaw, path+".config", errs)
	case AppKindQuery:
		g.Query = validateQueryConfig(env, cfgRaw, path+".config", errs)
	default:
		// The kind error above is reported; still check that config is an object.
		decodeExactObject(cfgRaw, nil, path+".config", errs)
	}
	return g, len(*errs) == before
}

func checkLabel(label, path string, errs *AppGrantErrors) {
	if strings.TrimSpace(label) == "" {
		errs.add(path, "must not be blank")
		return
	}
	if utf8.RuneCountInString(label) > AppMaxLabelChars {
		errs.add(path, "must be at most %d characters", AppMaxLabelChars)
	}
	checkShownText(label, path, false, errs)
}

// checkShownText refuses control and Unicode format characters in text an
// approver reads in a confirmation, where they could hide or reorder it. With
// allowLayout (an MRQL) newlines and tabs stay legal.
func checkShownText(s, path string, allowLayout bool, errs *AppGrantErrors) {
	for _, r := range s {
		if allowLayout && (r == '\n' || r == '\t') {
			continue
		}
		if unsafeDisplayRune(r) {
			errs.add(path, "contains control or formatting characters")
			return
		}
	}
}

// ---- Exact-key decoding ---------------------------------------------------

// decodeExactObject reads a JSON object whose keys must be among allowed, with
// no case or Unicode folding and no repeated key. A nil allowed list accepts
// any key (used only to check that something is an object).
func decodeExactObject(raw json.RawMessage, allowed []string, path string, errs *AppGrantErrors) (map[string]json.RawMessage, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		errs.add(path, "must be an object")
		return nil, false
	}
	out := map[string]json.RawMessage{}
	ok := true
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			errs.add(path, "is not valid JSON")
			return nil, false
		}
		key, _ := keyTok.(string)
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			errs.add(path+"."+key, "is not valid JSON")
			return nil, false
		}
		if _, dup := out[key]; dup {
			errs.add(path+"."+key, "duplicate key")
			ok = false
			continue
		}
		if allowed != nil && !containsString(allowed, key) {
			errs.add(path+"."+key, "unknown key (allowed: %s)", strings.Join(allowed, ", "))
			ok = false
			continue
		}
		out[key] = val
	}
	// The closing brace must be there (an unterminated object is an error, not
	// the keys read so far) and nothing may follow it.
	if end, err := dec.Token(); err != nil || end != json.Delim('}') {
		errs.add(path, "is not valid JSON")
		return nil, false
	}
	if _, err := dec.Token(); err != io.EOF {
		errs.add(path, "is not valid JSON: nothing may follow the object")
		return nil, false
	}
	return out, ok
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func stringKey(obj map[string]json.RawMessage, key, path string, errs *AppGrantErrors) (string, bool) {
	raw, present := obj[key]
	if !present {
		return "", false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		errs.add(path+"."+key, "must be a string")
		return "", true
	}
	return s, true
}

func boolKey(obj map[string]json.RawMessage, key, path string, errs *AppGrantErrors) (val, present bool) {
	raw, present := obj[key]
	if !present {
		return false, false
	}
	if err := json.Unmarshal(raw, &val); err != nil {
		errs.add(path+"."+key, "must be true or false")
	}
	return val, true
}

// numberKey reads a finite JSON number. isInt reports that it was written as an
// integer (no fraction or exponent).
func numberValue(raw json.RawMessage) (f float64, isInt bool, ok bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var n json.Number
	if err := dec.Decode(&n); err != nil {
		return 0, false, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return 0, false, false
	}
	f, err := strconv.ParseFloat(string(n), 64)
	if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
		return 0, false, false
	}
	_, intErr := strconv.ParseInt(string(n), 10, 64)
	return f, intErr == nil, true
}

func numberKey(obj map[string]json.RawMessage, key, path string, errs *AppGrantErrors) (f float64, isInt, present bool) {
	raw, present := obj[key]
	if !present {
		return 0, false, false
	}
	f, isInt, ok := numberValue(raw)
	if !ok {
		errs.add(path+"."+key, "must be a finite number")
		return 0, false, true
	}
	return f, isInt, true
}

// intKey reads a whole number. ok is false (and an error is recorded) when it
// is present but is not one.
func intKey(obj map[string]json.RawMessage, key, path string, errs *AppGrantErrors) (n int, present, ok bool) {
	f, isInt, present := numberKey(obj, key, path, errs)
	if !present {
		return 0, false, false
	}
	if !isInt {
		_ = f
		errs.add(path+"."+key, "must be an integer")
		return 0, true, false
	}
	if f > math.MaxInt32 || f < math.MinInt32 {
		errs.add(path+"."+key, "is out of range")
		return 0, true, false
	}
	return int(f), true, true
}

func stringListKey(obj map[string]json.RawMessage, key, path string, errs *AppGrantErrors) (list []string, present, ok bool) {
	raw, present := obj[key]
	if !present {
		return nil, false, false
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		errs.add(path+"."+key, "must be an array of strings")
		return nil, true, false
	}
	ok = true
	for i, item := range items {
		var s string
		if err := json.Unmarshal(item, &s); err != nil {
			errs.add(fmt.Sprintf("%s.%s[%d]", path, key, i), "must be a string")
			ok = false
			continue
		}
		list = append(list, s)
	}
	return list, true, ok
}

func uintListKey(obj map[string]json.RawMessage, key, path string, errs *AppGrantErrors) (list []uint, present, ok bool) {
	raw, present := obj[key]
	if !present {
		return nil, false, false
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		errs.add(path+"."+key, "must be an array of ids")
		return nil, true, false
	}
	ok = true
	for i, item := range items {
		f, isInt, good := numberValue(item)
		if !good || !isInt || f < 1 || f > math.MaxUint32 {
			errs.add(fmt.Sprintf("%s.%s[%d]", path, key, i), "must be a positive whole number")
			ok = false
			continue
		}
		list = append(list, uint(f))
	}
	return list, true, ok
}

func sortedUnique(ids []uint) []uint {
	if len(ids) == 0 {
		return nil
	}
	out := append([]uint(nil), ids...)
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	w := 1
	for i := 1; i < len(out); i++ {
		if out[i] != out[w-1] {
			out[w] = out[i]
			w++
		}
	}
	return out[:w]
}
