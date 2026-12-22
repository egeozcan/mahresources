package shortcodes

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type thisEntity struct {
	ID         uint
	Name       string
	NoteTypeId *uint
}

// thisCtx is a note named like a date, owned by group 7, with note type 4.
func thisCtx() MetaShortcodeContext {
	noteType := uint(4)
	return MetaShortcodeContext{
		EntityType:   "note",
		EntityID:     3,
		Entity:       &thisEntity{ID: 3, Name: "-7d", NoteTypeId: &noteType},
		Meta:         []byte(`{"client":7,"camera":"X100","num":"5","empty":"","nil":null,"off":false,"tags":["a"],"obj":{"deep":"d"}}`),
		ScopeGroupID: 7,
	}
}

func TestThisValuesTravelBesideTheQuery(t *testing.T) {
	query := `type = note AND id != $this.id AND name = $this.name AND owner = $this.owner AND noteType = $this.category AND meta.c = $this.meta.client AND meta.d = $this.meta.obj.deep AND meta.n = $this.meta.num AND meta.o = $this.meta.off AND tags = $t`
	want := map[string]any{"id": uint(3), "name": "-7d", "owner": uint(7), "category": uint(4), "meta.client": 7.0, "meta.obj.deep": "d", "meta.num": "5", "meta.off": false}
	for name, markup := range map[string]string{
		"mrql":        `[mrql query='` + query + `' param-t="x"]`,
		"conditional": `[conditional mrql='` + query + `' param-t="x" gt="0"]a[/conditional]`,
		"numbered":    `[conditional path="camera" eq="X100" mrql2='` + query + `' param-t="x" gt2="0"]a[/conditional]`,
		"elseif":      `[conditional path="camera" eq="no"]a[elseif mrql='` + query + `' param-t="x" gt="0"]b[/conditional]`,
		"using":       `[using query='` + query + `' param-t="x"]a[/using]`,
	} {
		exec := &fakeUsingExecutor{result: &QueryResult{Mode: "flat"}}
		Process(context.Background(), markup, thisCtx(), nil, exec.exec)
		require.Len(t, exec.calls, 1, name)
		assert.Equal(t, query, exec.calls[0].query, name)
		assert.Equal(t, want, exec.calls[0].opts.This, name)
		assert.Equal(t, map[string]string{"t": "x"}, exec.calls[0].opts.Params, name)
	}
}

func TestThisMissingValueIsAnEmptyResult(t *testing.T) {
	orphan := thisCtx()
	orphan.ScopeGroupID = unresolvedScopeSentinel
	orphan.Entity = &thisEntity{ID: 3}
	for _, ref := range []string{"meta.nope", "meta.nope.deep", "meta.empty", "meta.nil", "owner", "category", "name"} {
		// != is no more a question than = is.
		for _, op := range []string{"=", "!="} {
			q := `type = note AND meta.x ` + op + ` $this.` + ref
			exec := &fakeUsingExecutor{err: errors.New("the query must not run")}
			render := func(markup string) string { return Process(context.Background(), markup, orphan, nil, exec.exec) }
			assert.Equal(t, `<div class="mrql-results">none of 0</div>`, render(`[mrql query='`+q+`']row[else]none of {total}[/mrql]`), q)
			assert.Equal(t, "0", render(`[mrql query='`+q+`' value="count"]`), q)
			assert.Equal(t, "none", render(`[conditional mrql='`+q+`' gt="0"]some[else]none[/conditional]`), q)
			assert.Equal(t, "none", render(`[using query='`+q+`']some[else]none[/using]`), q)
			assert.Empty(t, exec.calls, q)
			assert.Equal(t, "0", render(`[mrql query='`+q+` GROUP BY name COUNT()' value="count"]`), q)
			// A summary has its row without a match too, as when it runs.
			assert.Equal(t, "0", render(`[mrql query='`+q+` COUNT() AS n SUM(meta.x) AS s' value="n"]`), q)
			assert.Equal(t, "", render(`[mrql query='`+q+` COUNT() AS n SUM(meta.x) AS s' value="s"]`), q)
			assert.Equal(t, "all done", render(`[conditional mrql='`+q+` COUNT() AS n' aggregate="n" eq="0"]all done[else]open[/conditional]`), q)
			assert.Equal(t, `<div class="mrql-results">none</div>`, render(`[mrql query='`+q+` COUNT() AS n HAVING COUNT() > 0']row[else]none[/mrql]`), q)
			assert.NotContains(t, render(`[conditional mrql='`+q+` GROUP BY name COUNT()' aggregate="count" gt="0"]some[/conditional]`), "mrql-error", q)
		}
	}
	// The entity having no value does not hide that the query is broken.
	exec := &fakeUsingExecutor{result: &QueryResult{Mode: "flat"}}
	for _, q := range []string{`type = note AND bogus = $this.meta.nope`, `type = note AND name = $this.meta.nope AND tags = $t`} {
		assert.Contains(t, Process(context.Background(), `[mrql query='`+q+`']row[else]none[/mrql]`, orphan, nil, exec.exec), "mrql-error", q)
	}
	assert.Empty(t, exec.calls)
}

func TestThisMistakesRenderAMarker(t *testing.T) {
	header := MetaShortcodeContext{EntityType: "category", EntityID: 2, Entity: &thisEntity{ID: 2, Name: "Cat"}}
	for _, c := range []struct {
		ref, want string
		ctx       MetaShortcodeContext
	}{
		{"meta.tags", "$this.meta.tags is a list; use one value", thisCtx()},
		{"meta.obj", "$this.meta.obj is an object; use one value", thisCtx()},
		{"title", "unknown $this.title; use $this.id, $this.name, $this.owner, $this.category or $this.meta.&lt;path&gt;", thisCtx()},
		{"id", "$this.id: there is no current entity here", header},
	} {
		exec := &fakeUsingExecutor{result: &QueryResult{Mode: "flat"}}
		q := `type = note AND id = $this.` + c.ref
		for name, markup := range map[string]string{
			"mrql":        `[mrql query='` + q + `']row[else]none[/mrql]`,
			"conditional": `[conditional mrql='` + q + `' gt="0"]some[else]none[/conditional]`,
			"using":       `[using query='` + q + `']some[else]none[/using]`,
		} {
			out := Process(context.Background(), markup, c.ctx, nil, exec.exec)
			assert.Contains(t, out, `class="shortcode-error`, name)
			assert.Contains(t, strings.ReplaceAll(out, "&#39;", "'"), c.want, name)
			assert.NotContains(t, out, "none", name)
		}
		assert.Empty(t, exec.calls)
	}
}

func TestThisIsTheEntityTheTagRendersFor(t *testing.T) {
	row := QueryResultItem{EntityType: "group", EntityID: 9, Entity: &thisEntity{ID: 9, Name: "Row"}, Meta: []byte(`{}`), ScopeGroupID: 9}
	exec := &fakeUsingExecutor{result: &QueryResult{Mode: "flat", Items: []QueryResultItem{row}}}
	ids := func(markup string) []any {
		exec.calls = nil
		ctx := thisCtx()
		ctx.Meta = []byte(`{"tags":["a"]}`)
		Process(context.Background(), markup, ctx, nil, exec.exec)
		var out []any
		for _, c := range exec.calls {
			out = append(out, c.opts.This["id"])
		}
		return out
	}
	const inner = `[conditional mrql="owner = $this.id" gt="0"]x[/conditional]`
	assert.Equal(t, []any{nil, uint(9)}, ids(`[mrql query="type = group"]`+inner+`[/mrql]`))
	assert.Equal(t, []any{nil, uint(9)}, ids(`[using type="group" id="9"]`+inner+`[/using]`))
	assert.Equal(t, []any{uint(3)}, ids(`[each path="tags"]`+inner+`[/each]`))
}

func TestThisRefusedByShortcodesWithoutIt(t *testing.T) {
	validate := LintOptions{Known: KnownFromBuiltins()}
	for name, markup := range map[string]string{
		"chart":    `[chart query="type = note AND owner = $this.id GROUP BY name COUNT()"]`,
		"pivot":    `[pivot query="type = note AND owner = $this.id" rows="name" cols="created.month"]`,
		"calendar": `[calendar mrql="type = note AND owner = $this.id"]`,
	} {
		want := "$this does not work in [" + name + "]"
		exec := &fakeUsingExecutor{result: &QueryResult{Mode: "flat"}}
		out := strings.ReplaceAll(Process(context.Background(), markup, thisCtx(), nil, exec.exec), "&#39;", "'")
		assert.Contains(t, out, want)
		assert.Regexp(t, `class="(shortcode|mrql-results mrql)-error`, out)
		assert.Empty(t, exec.calls)
		var messages []string
		for _, i := range Lint(markup, validate) {
			messages = append(messages, i.Severity+": "+i.Message)
		}
		assert.Contains(t, messages, SeverityError+": "+want)
	}
}

// Two rows asking the same text are two queries, and the kind of a value is
// part of the question.
func TestThisValuesArePartOfTheCacheKey(t *testing.T) {
	seen := map[string]any{}
	for _, this := range []map[string]any{nil, {"id": uint(1)}, {"id": uint(2)}, {"owner": uint(1)}, {"meta.a": 5.0}, {"meta.a": "5"}, {"meta.a": "true"}, {"meta.a": true}, {"meta.a": 1.0}, {"meta.a": "x\x00|"}} {
		key := budgetCacheKey("q", QueryOptions{This: this})
		if prev, ok := seen[key]; ok {
			t.Errorf("%v and %v share the key %q", prev, this, key)
		}
		seen[key] = this
	}
}

func TestLintThisWithoutAnEntity(t *testing.T) {
	assert.True(t, IsCarrierSlot("CustomListHeader") && IsCarrierSlot("CustomListFooterCSS") && !IsCarrierSlot("CustomHeader") && !IsCarrierSlot(""))
	opts := LintOptions{Known: KnownFromBuiltins(), ValidateMRQL: func(string, MRQLCheckOptions) error { return nil }}
	const message = "$this.id: there is no current entity here"
	for markup, bad := range map[string]bool{
		`[mrql query="owner = $this.id"]`:                                                                 true,
		`[gallery query="owner = $this.id"]`:                                                              true,
		`[using query="owner = $this.id"]x[/using]`:                                                       true,
		`[conditional mrql="owner = $this.id" gt="0"]x[/conditional]`:                                     true,
		`[conditional path="a" eq="1"]x[elseif mrql="owner = $this.id" gt="0"]y[/conditional]`:            true,
		`[mrql query="type = note"]x[/mrql]`:                                                              false,
		`[mrql query="type = group"][gallery query="owner = $this.id"][/mrql]`:                            false,
		`[using query="type = group"][conditional mrql="owner = $this.id" gt="0"]x[/conditional][/using]`: false,
	} {
		for _, carrier := range []bool{true, false} {
			opts.Carrier = carrier
			found := false
			for _, issue := range Lint(markup, opts) {
				if issue.Message == message {
					found = true
					assert.Equal(t, SeverityError, issue.Severity)
				}
			}
			assert.Equal(t, bad && carrier, found, "carrier=%t %s", carrier, markup)
		}
	}
}

func TestLintThisMetaPathAgainstTheSchema(t *testing.T) {
	opts := LintOptions{Known: KnownFromBuiltins(), ValidateMRQL: func(string, MRQLCheckOptions) error { return nil }, MetaSchema: `{"properties":{"client":{"type":"string"},"a":{"type":"object"}}}`}
	const message = `$this.meta path "cleint.x": "cleint" is not declared in the metadata schema (declared: a, client); if it is a typo, the query finds nothing`
	for markup, want := range map[string]int{
		`[mrql query="meta.client = $this.meta.cleint.x"]`:                                      1,
		`[conditional mrql="meta.client = $this.meta.cleint.x" gt="0"]x[/conditional]`:          1,
		`[mrql query="meta.client = $this.meta.client AND meta.a.b = $this.meta.a.b"]`:          0,
		`[mrql query="type = group"][gallery query="meta.client = $this.meta.cleint.x"][/mrql]`: 0,
	} {
		got := 0
		for _, issue := range Lint(markup, opts) {
			if issue.Message == message {
				got++
				assert.Equal(t, SeverityWarning, issue.Severity)
			}
		}
		assert.Equal(t, want, got, markup)
	}
}
