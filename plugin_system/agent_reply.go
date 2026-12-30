package plugin_system

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

// Reading a model's answer against the schema a task asked for. The answer may
// stand in a code fence or behind a <think> block. Two things models do are put
// right before the check: a null where the schema wants the property left out, and
// a property the schema does not name.

// agentReplyMaxProblems bounds what is said about an answer that does not fit.
const agentReplyMaxProblems = 12

// AgentReplyFormat is a task's compiled reply schema.
type AgentReplyFormat struct{ schema *jsonschema.Schema }

// CompileAgentReplyFormat compiles a schema that PrepareAgentTask accepted.
func CompileAgentReplyFormat(schema json.RawMessage) (*AgentReplyFormat, error) {
	compiled, err := compileSchema("reply", string(schema))
	if err != nil {
		return nil, err
	}
	// Where these lead depends on the way there, which replyWorkFits does not follow.
	var plain any
	if json.Unmarshal(schema, &plain) == nil && refersDynamically(plain) {
		return nil, errors.New("$dynamicRef and $recursiveRef are not supported here; use $ref")
	}
	return &AgentReplyFormat{schema: compiled}, nil
}

func refersDynamically(schema any) bool {
	switch s := schema.(type) {
	case map[string]any:
		for name, part := range s {
			if _, ok := part.(string); ok && (name == "$dynamicRef" || name == "$recursiveRef") || refersDynamically(part) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(s, refersDynamically)
	}
	return false
}

// AgentReplyMismatch is an answer that does not fit. Problems go back to the model,
// which wrote the values in them; Paths name the schema's keywords alone and may be
// logged.
type AgentReplyMismatch struct {
	Problems []string
	Paths    []string
}

func (e *AgentReplyMismatch) Error() string {
	return "the answer does not have the expected form: " + strings.Join(e.Paths, ", ")
}

// ErrAgentReplyTooLong is an answer with more values than a task is handed.
var ErrAgentReplyTooLong = errors.New("the answer holds too many values")

// agentReplyMaxWork bounds what the check of an answer may take: 1 for each value and each
// schema it is held against, 1 more for every step that leads there, and what ownWork adds.
const agentReplyMaxWork = 2_000_000

// Read finds the answer's object in text and returns it as plain values.
func (f *AgentReplyFormat) Read(text string) (map[string]any, error) {
	object, ok := findJSONObject(text)
	if !ok {
		return nil, &AgentReplyMismatch{Problems: []string{"it holds no JSON object"}, Paths: []string{"no JSON object"}}
	}
	// Into plain numbers, before the schema sees them. As it stands in the text, 1e10000000
	// makes the schema library fail on a nil pointer, and 1e999999 takes it a long time.
	var value any
	if json.Unmarshal(object, &value) != nil {
		return nil, &AgentReplyMismatch{Problems: []string{"it is not valid JSON, or a number in it is too large"}, Paths: []string{"not JSON"}}
	}
	if !AgentValuesFit(value) {
		return nil, ErrAgentReplyTooLong
	}
	// The schema library cannot be stopped. It goes into every alternative and keeps each error with
	// its whole place, so a schema that refers to itself makes gigabytes of a few hundred bytes.
	if left := agentReplyMaxWork; !replyWorkFits(f.schema, value, 0, &left) {
		return nil, fmt.Errorf("%w for its schema: it is nested too deep, or has too many alternatives", ErrAgentReplyTooLong)
	}
	value = tidyReply([]*jsonschema.Schema{f.schema}, value)
	if err := f.schema.Validate(value); err != nil {
		var invalid *jsonschema.ValidationError
		if !errors.As(err, &invalid) {
			return nil, err
		}
		return nil, describeMismatch(invalid)
	}
	return value.(map[string]any), nil // findJSONObject finds nothing else
}

var agentThinkBlock = regexp.MustCompile(`(?s)^\s*<think(?:ing)?>.*?</think(?:ing)?>`)

// StripAgentThinking takes the <think> block some models write before their answer
// off a text.
func StripAgentThinking(text string) string {
	return strings.TrimSpace(agentThinkBlock.ReplaceAllString(text, ""))
}

// findJSONObject is the text itself where that is an object, else the longest
// object in it.
func findJSONObject(text string) ([]byte, bool) {
	text = StripAgentThinking(text)
	if strings.HasPrefix(text, "{") && json.Valid([]byte(text)) {
		return []byte(text), true
	}
	var longest []byte
	// A cut-off answer is scanned to its end from every brace, so the tries are bounded.
	for at, tries := 0, 0; tries < 100; tries++ {
		next := strings.IndexByte(text[at:], '{')
		if next < 0 {
			break
		}
		at += next
		var object json.RawMessage
		if json.NewDecoder(strings.NewReader(text[at:])).Decode(&object) != nil {
			at++
			continue
		}
		if len(object) > len(longest) {
			longest = object
		}
		at += len(object)
	}
	return longest, longest != nil
}

// combined is what a schema refers to and what it is made of, for the same value.
func combined(s *jsonschema.Schema) []*jsonschema.Schema {
	parts := slices.Concat([]*jsonschema.Schema{s.Ref, s.If, s.Then, s.Else}, s.AllOf, s.AnyOf, s.OneOf,
		slices.Collect(maps.Values(s.DependentSchemas)))
	for _, dependency := range s.Dependencies {
		if part, ok := dependency.(*jsonschema.Schema); ok {
			parts = append(parts, part)
		}
	}
	return slices.DeleteFunc(parts, func(part *jsonschema.Schema) bool { return part == nil })
}

// replyWorkFits goes the way the schema library goes, without its results, until left is
// used up.
func replyWorkFits(s *jsonschema.Schema, value any, depth int, left *int) bool {
	if s == nil {
		return true
	}
	if *left -= 1 + depth + ownWork(s, value); *left < 0 {
		return false
	}
	for _, part := range append(combined(s), s.Not) {
		if !replyWorkFits(part, value, depth+1, left) {
			return false
		}
	}
	switch v := value.(type) {
	case map[string]any:
		for name, item := range v {
			of := []*jsonschema.Schema{s.Properties[name]}
			for pattern, property := range s.PatternProperties {
				if pattern.MatchString(name) {
					of = append(of, property)
				}
			}
			if rest, ok := s.AdditionalProperties.(*jsonschema.Schema); ok && len(of) == 1 && of[0] == nil {
				of = append(of, rest)
			}
			for _, property := range append(of, s.UnevaluatedProperties) {
				if !replyWorkFits(property, item, depth+1, left) {
					return false
				}
			}
			if !replyWorkFits(s.PropertyNames, name, depth+1, left) {
				return false
			}
		}
	case []any:
		for i, item := range v {
			for _, of := range slices.Concat(itemSchemas(s, i), []*jsonschema.Schema{s.Contains, s.UnevaluatedItems}) {
				if !replyWorkFits(of, item, depth+1, left) {
					return false
				}
			}
		}
	}
	return true
}

// ownWork is what the library does with a value at one schema, beside the schemas and values
// below it, in steps of about a tenth of a microsecond.
func ownWork(s *jsonschema.Schema, value any) int {
	work := len(s.Required)
	if s.Const != nil {
		work += compareWork(*s.Const)
	}
	if s.Enum != nil {
		for _, one := range s.Enum.Values {
			work += compareWork(one)
		}
	}
	for _, names := range s.DependentRequired {
		work += len(names)
	}
	for _, dependency := range s.Dependencies {
		if names, ok := dependency.([]string); ok {
			work += len(names)
		}
	}
	switch v := value.(type) {
	case map[string]any:
		// It goes through all names, and an error keeps those that the schema does not know.
		work += len(v)
		for name := range v {
			work += len(s.PatternProperties) * (1 + len(name))
		}
	case []any:
		work += len(v)
		if s.UniqueItems {
			work += compareWork(v) * min(len(v), 20) // up to 20 are compared with each other
		}
	case string:
		if s.Pattern != nil || s.Format != nil {
			work += len(v)
		} else if s.MinLength != nil || s.MaxLength != nil {
			work += len(v) / 50
		}
	case float64:
		work += 4
	}
	return work
}

// compareWork is what it takes to compare a value with another. A number becomes a fraction
// each time.
func compareWork(value any) int {
	work := 1
	switch v := value.(type) {
	case map[string]any:
		for name, item := range v {
			work += 1 + len(name)/50 + compareWork(item)
		}
	case []any:
		for _, item := range v {
			work += compareWork(item)
		}
	case string:
		work += len(v) / 50
	case float64, json.Number:
		work += 9
	}
	return work
}

// inPlace collects the schemas that apply to the same value as those given: what
// they refer to and what they are combined from.
func inPlace(schemas []*jsonschema.Schema) []*jsonschema.Schema {
	var all []*jsonschema.Schema
	seen := map[*jsonschema.Schema]bool{}
	var add func(*jsonschema.Schema)
	add = func(s *jsonschema.Schema) {
		if s == nil || seen[s] {
			return
		}
		seen[s] = true
		all = append(all, s)
		for _, other := range combined(s) {
			add(other)
		}
	}
	for _, s := range schemas {
		add(s)
	}
	return all
}

// tidyReply leaves out, at every depth, properties that no schema names, unless one
// says itself what becomes of further properties, and nulls that stand for "not
// there": in a property that is not required and takes no null.
func tidyReply(schemas []*jsonschema.Schema, value any) any {
	schemas = inPlace(schemas)
	switch v := value.(type) {
	case map[string]any:
		open := false
		for _, s := range schemas {
			open = open || s.AdditionalProperties != nil || s.PatternProperties != nil || s.UnevaluatedProperties != nil
		}
		for name, item := range v {
			var of []*jsonschema.Schema
			required := false
			for _, s := range schemas {
				if property, ok := s.Properties[name]; ok {
					of = append(of, property)
				}
				required = required || slices.Contains(s.Required, name)
			}
			if of == nil {
				if !open {
					delete(v, name)
				}
				continue
			}
			if item == nil {
				takesNull := slices.ContainsFunc(of, func(s *jsonschema.Schema) bool { return s.Validate(nil) == nil })
				if !required && !takesNull {
					delete(v, name)
				}
				continue
			}
			v[name] = tidyReply(of, item)
		}
	case []any:
		for i, item := range v {
			var of []*jsonschema.Schema
			for _, s := range schemas {
				of = append(of, itemSchemas(s, i)...)
			}
			if of != nil {
				v[i] = tidyReply(of, item)
			}
		}
	}
	return value
}

func itemSchemas(s *jsonschema.Schema, i int) []*jsonschema.Schema {
	if i < len(s.PrefixItems) {
		return s.PrefixItems[i : i+1]
	}
	if s.Items2020 != nil {
		return []*jsonschema.Schema{s.Items2020}
	}
	switch items := s.Items.(type) {
	case *jsonschema.Schema:
		return []*jsonschema.Schema{items}
	case []*jsonschema.Schema:
		if i < len(items) {
			return items[i : i+1]
		}
		if rest, ok := s.AdditionalItems.(*jsonschema.Schema); ok {
			return []*jsonschema.Schema{rest}
		}
	}
	return nil
}

func describeMismatch(invalid *jsonschema.ValidationError) *AgentReplyMismatch {
	printer := message.NewPrinter(language.English)
	problems, paths := []string{}, map[string]bool{}
	var walk func(*jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		if len(e.Causes) > 0 {
			for _, cause := range e.Causes {
				walk(cause)
			}
			return
		}
		_, fragment, _ := strings.Cut(e.SchemaURL, "#")
		if plain, err := url.PathUnescape(fragment); err == nil {
			fragment = plain
		}
		paths[fragment+"/"+strings.Join(e.ErrorKind.KeywordPath(), "/")] = true
		if len(problems) < agentReplyMaxProblems {
			said := []rune(e.ErrorKind.LocalizedString(printer))
			if len(said) > 300 {
				said = append(said[:300], '…')
			}
			problems = append(problems, fmt.Sprintf("at /%s: %s", strings.Join(e.InstanceLocation, "/"), string(said)))
		}
	}
	walk(invalid)
	names := slices.Sorted(maps.Keys(paths))
	return &AgentReplyMismatch{Problems: problems, Paths: names[:min(len(names), agentReplyMaxProblems)]}
}
