package shortcodes

import (
	"context"
	"strings"
	"testing"
)

// A Description or note text block under -auth is written by any account that
// may write the entity, a group-limited one included, and rendered for whoever
// views it. Every access decision at the render seam is the viewer's, so the
// author would choose a plugin's inputs or a query and the viewer would supply
// the authority. Untrusted content therefore runs no plugin and no query, for
// any viewer (#106). The same source renders both in a trusted template slot.
func TestUntrustedSourceRunsNoPluginAndNoQuery(t *testing.T) {
	pluginCalls, queryCalls := 0, 0
	renderer := func(string, Shortcode, MetaShortcodeContext) (string, error) {
		pluginCalls++
		return "PLUGIN-RAN", nil
	}
	executor := func(context.Context, string, QueryOptions) (*QueryResult, error) {
		queryCalls++
		return &QueryResult{EntityType: "note", Items: []QueryResultItem{{EntityType: "note", EntityID: 9, Entity: map[string]any{"Name": "secret-outside"}}}}, nil
	}
	source := strings.Join([]string{
		`[plugin:acme:probe x="1"]`,
		`[mrql query='type = note' format=list]`,
		`[conditional mrql='type = note' gt=0]COND-TRUE[/conditional]`,
		`[lazy][plugin:acme:probe][/lazy]`,
		`[details summary=s][mrql query='type = note'][/details]`,
	}, "\n")

	untrusted := MetaShortcodeContext{EntityType: "note", EntityID: 1, Meta: []byte(`{}`), UntrustedSource: true}
	out := Process(context.Background(), source, untrusted, renderer, executor)
	if pluginCalls != 0 || queryCalls != 0 {
		t.Fatalf("untrusted content ran %d plugin renders and %d queries:\n%s", pluginCalls, queryCalls, out)
	}
	for _, leaked := range []string{"PLUGIN-RAN", "secret-outside", "COND-TRUE"} {
		if strings.Contains(out, leaked) {
			t.Errorf("untrusted render contains %q:\n%s", leaked, out)
		}
	}

	trusted := untrusted
	trusted.UntrustedSource = false
	out = Process(context.Background(), `[plugin:acme:probe x="1"] [mrql query='type = note' format=list]`, trusted, renderer, executor)
	if pluginCalls == 0 || queryCalls == 0 || !strings.Contains(out, "PLUGIN-RAN") {
		t.Fatalf("a trusted render must still run plugins and queries (plugin %d, query %d):\n%s", pluginCalls, queryCalls, out)
	}
}
