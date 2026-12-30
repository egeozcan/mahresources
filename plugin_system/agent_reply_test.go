package plugin_system

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"runtime"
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

// The library cannot be stopped while it checks, and each of these took it minutes or gigabytes.
func TestAgentReplyThatIsMoreWorkThanItIsLong(t *testing.T) {
	tree := `{"type":"object","properties":{"root":{"$ref":"#/$defs/block"}},"$defs":{"block":{"anyOf":[
		{"type":"object","required":["text"],"properties":{"text":{"type":"string"},"in":{"$ref":"#/$defs/block"}}},
		{"type":"object","required":["list"],"properties":{"list":{"type":"string"},"in":{"$ref":"#/$defs/block"}}},
		{"type":"object","required":["title"],"properties":{"title":{"type":"string"},"in":{"$ref":"#/$defs/block"}}}]}}}`
	nested := func(depth int, leaf string) string {
		return `{"root":` + strings.Repeat(`{"text":"a","in":`, depth) + leaf + strings.Repeat("}", depth) + "}"
	}
	chain := `{"type":"object","anyOf":[{"$ref":"#/$defs/s0"}],"$defs":{"s60":{"required":["x"]}`
	for i := range 60 {
		chain += fmt.Sprintf(`,"s%d":{"anyOf":[{"$ref":"#/$defs/s%d"},{"$ref":"#/$defs/s%d"}]}`, i, i+1, i+1)
	}
	chain += "}}"
	many := `{"type":"object","properties":{"all":{"type":"array","items":{"anyOf":[` + strings.Repeat(`{"type":"null"},`, 1000) + `{"type":"null"}]}}}}`

	if _, err := agentFormat(t, tree).Read(nested(5, `{"text":"b"}`)); err != nil {
		t.Errorf("an ordinary tree: %v", err)
	}
	var mismatch *AgentReplyMismatch
	if _, err := agentFormat(t, tree).Read(nested(5, `{"text":5}`)); !errors.As(err, &mismatch) {
		t.Errorf("a wrong leaf: %v", err)
	}
	for name, c := range map[string][2]string{
		"alternatives that go on":   {tree, nested(40, `{"text":5}`)},
		"one inside the other":      {`{"type":"object","properties":{"x":{"$ref":"#"}}}`, strings.Repeat(`{"x":`, 5000) + "1" + strings.Repeat("}", 5000)},
		"alternatives in a row":     {chain, `{"y":1}`},
		"many for each":             {many, `{"all":[1` + strings.Repeat(",1", 9000) + `]}`},
		"a schema that is itself":   {`{"type":"object","anyOf":[{"$ref":"#/$defs/a"}],"$defs":{"a":{"$ref":"#/$defs/b"},"b":{"$ref":"#/$defs/a"}}}`, `{"y":1}`},
		"nulls with much behind it": {strings.Replace(chain, `"type":"object",`, `"type":"object","properties":{"n":{"$ref":"#/$defs/s0"}},`, 1), `{"n":null}`},
	} {
		var before, after runtime.MemStats
		f, started := agentFormat(t, c[0]), time.Now()
		runtime.ReadMemStats(&before)
		_, err := f.Read(c[1])
		runtime.ReadMemStats(&after)
		if took := time.Since(started); !errors.Is(err, ErrAgentReplyTooLong) || took > 5*time.Second || after.TotalAlloc-before.TotalAlloc > 1<<30 {
			t.Errorf("%s: %v after %s and %d MB", name, err, took, (after.TotalAlloc-before.TotalAlloc)>>20)
		} else {
			t.Logf("%s: %s, %d MB", name, took, (after.TotalAlloc-before.TotalAlloc)>>20)
		}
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
