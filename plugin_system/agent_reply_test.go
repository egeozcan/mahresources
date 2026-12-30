package plugin_system

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func agentFormat(t *testing.T, schema string) *AgentReplyFormat {
	t.Helper()
	f, err := CompileAgentReplyFormat(json.RawMessage(schema))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

const contactSchema = `{"type":"object","required":["name","note"],"properties":{
	"name":{"type":"string"},"phone":{"type":"string"},"note":{"type":["string","null"]},
	"kind":{"enum":["person","company"]},"tags":{"type":"array","items":{"$ref":"#/$defs/tag"}},
	"free":{"type":"object","additionalProperties":true}},
	"$defs":{"tag":{"type":"object","required":["t"],"properties":{"t":{"type":"string"},"n":{"type":"integer"},"sub":{"$ref":"#/$defs/tag"}}}}}`

func TestAgentReplyRead(t *testing.T) {
	f := agentFormat(t, contactSchema)
	for name, c := range map[string]struct {
		text string
		want map[string]any
	}{
		"plain":           {`{"name":"Ada","note":"x"}`, map[string]any{"name": "Ada", "note": "x"}},
		"fence":           {"Here it is:\n```json\n{\"name\":\"Ada\",\"note\":\"x\"}\n```\nAnything else?", map[string]any{"name": "Ada", "note": "x"}},
		"think":           {"<think>maybe {\"name\":\"Bob\",\"note\":\"a much longer draft than the answer\"}</think>\n{\"name\":\"Ada\",\"note\":\"x\"}", map[string]any{"name": "Ada", "note": "x"}},
		"braces before":   {`In the form {name}: {"name":"Ada","note":"x"}`, map[string]any{"name": "Ada", "note": "x"}},
		"null left out":   {`{"name":"Ada","note":null,"phone":null,"kind":null,"tags":null}`, map[string]any{"name": "Ada", "note": nil}},
		"undeclared":      {`{"name":"Ada","note":"x","redirect":"/logout","ask":{"content":"y"}}`, map[string]any{"name": "Ada", "note": "x"}},
		"undeclared deep": {`{"name":"Ada","note":"x","tags":[{"t":"a","n":null,"evil":1,"sub":{"t":"b","evil":2}}]}`, map[string]any{"name": "Ada", "note": "x", "tags": []any{map[string]any{"t": "a", "sub": map[string]any{"t": "b"}}}}},
		"open":            {`{"name":"Ada","note":"x","free":{"any":1}}`, map[string]any{"name": "Ada", "note": "x", "free": map[string]any{"any": 1.0}}},
	} {
		got, err := f.Read(c.text)
		if err != nil {
			t.Errorf("%s: %v", name, err)
		} else if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, want %v", name, got, c.want)
		}
	}
}

func TestAgentReplyMismatchKeepsValuesOutOfThePaths(t *testing.T) {
	f := agentFormat(t, contactSchema)
	for name, text := range map[string]string{
		"no object":     "I cannot read this.",
		"cut off":       `{"name":"Ada","note":"x","tags":[{"t":"secret`,
		"a list":        `[1,2]`,
		"wrong value":   `{"name":"Ada","note":"x","kind":"secret"}`,
		"required null": `{"name":null,"note":"secret"}`,
		"missing":       `{"note":"secret"}`,
	} {
		_, err := f.Read(text)
		var m *AgentReplyMismatch
		if !errors.As(err, &m) {
			t.Errorf("%s: got %v, want a mismatch", name, err)
			continue
		}
		if len(m.Problems) == 0 || len(m.Paths) == 0 {
			t.Errorf("%s: nothing said: %+v", name, m)
		}
		if strings.Contains(strings.Join(m.Paths, " ")+err.Error(), "secret") {
			t.Errorf("%s: a value of the answer is in the paths: %v", name, m.Paths)
		}
	}
}

// A photo can hold any text, and a model repeats it. These ended the server or kept it busy.
func TestAgentReplyNumbersWithoutMeasure(t *testing.T) {
	f := agentFormat(t, `{"type":"object","properties":{"n":{"type":"number","minimum":0,"multipleOf":0.01},"all":{"type":"array","uniqueItems":true,"items":{"type":"integer","maximum":9}}}}`)
	started := time.Now()
	for text, want := range map[string]error{
		`{"n": 1e10000000}`: &AgentReplyMismatch{}, `{"n": -1e10000000}`: &AgentReplyMismatch{}, `{"all": [1e999999]}`: &AgentReplyMismatch{},
		`{"n": 1e-10000000}`: nil, `{"n": 1.` + strings.Repeat("0", 1_000_000) + `}`: nil, `{"all": [1e300, 1]}`: &AgentReplyMismatch{},
		`{"all": [1` + strings.Repeat(",1", agentMaxValues) + `]}`: ErrAgentReplyTooLong,
	} {
		_, err := f.Read(text)
		if reflect.TypeOf(err) != reflect.TypeOf(want) {
			t.Errorf("%.30s: %v", text, err)
		}
	}
	if took := time.Since(started); took > 5*time.Second {
		t.Errorf("it took %s", took)
	}
}

func TestAgentReplySchemaThatRefersToItself(t *testing.T) {
	f := agentFormat(t, `{"type":"object","anyOf":[{"$ref":"#/$defs/a"},{"$ref":"#/$defs/b"}],
		"$defs":{"a":{"$ref":"#/$defs/b"},"b":{"properties":{"x":{"$ref":"#"}}}}}`)
	got, err := f.Read(`{"x":{"x":{"y":1}},"z":2}`)
	if err != nil || !reflect.DeepEqual(got, map[string]any{"x": map[string]any{"x": map[string]any{}}}) {
		t.Fatalf("got %v, %v", got, err)
	}
}
