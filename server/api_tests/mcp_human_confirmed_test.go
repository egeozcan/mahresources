package api_tests

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gorilla/mux"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mahresources/auth"
	"mahresources/server"
	"mahresources/server/mcpserver"
	"mahresources/server/openapi"
)

// humanConfirmedProbe records, per stub handler invocation, whether the request
// context carried auth.HumanConfirmed.
type humanConfirmedProbe struct {
	mu    sync.Mutex
	calls map[string][]bool
}

func (p *humanConfirmedProbe) handler(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.calls[name] = append(p.calls[name], auth.HumanConfirmed(r.Context()))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}
}

func (p *humanConfirmedProbe) seen(name string) []bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]bool(nil), p.calls[name]...)
}

// TestMCP_HumanConfirmedSurvivesTheChain is the design gate for G3-over-MCP.
// Two real destructive operations (shareNote, unshareNote) are served by stub
// handlers behind the server's real middleware chain with auth ON. Only
// shareNote is declared human-gated for this test.
func TestMCP_HumanConfirmedSurvivesTheChain(t *testing.T) {
	env := newMCPEnv(t, true)
	probe := &humanConfirmedProbe{calls: map[string][]bool{}}

	router := mux.NewRouter()
	router.Methods(http.MethodPost).Path("/v1/note/share").HandlerFunc(probe.handler("gated"))
	router.Methods(http.MethodDelete).Path("/v1/note/share").HandlerFunc(probe.handler("ungated"))

	chain := server.BuildRequestChain(env.tc.AppCtx, router)

	registry := openapi.NewRegistry()
	server.RegisterAPIRoutesWithOpenAPI(registry)
	mcpHandler, err := mcpserver.New(mcpserver.Options{
		Dispatch:   chain,
		Spec:       registry.GenerateSpec(),
		SigningKey: env.tc.AppCtx.DeferredSigningKey(),
		HumanGated: map[string]bool{"shareNote": true},
	})
	if err != nil {
		t.Fatalf("mcpserver.New: %v", err)
	}
	router.Methods(http.MethodPost).Path(mcpserver.Path).Handler(mcpHandler)
	srv := httptest.NewServer(mcpserver.Admission(true, nil, chain))
	t.Cleanup(srv.Close)
	env.srv = srv

	gatedArgs := map[string]any{"operationId": "shareNote", "arguments": map[string]any{"noteId": 1}}
	ungatedArgs := map[string]any{"operationId": "unshareNote", "arguments": map[string]any{"noteId": 1}}

	t.Run("confirmed gated operation sees the flag", func(t *testing.T) {
		cs := env.connect(t, clientOpts{bearer: env.bearer, answer: accept})
		res := callTool(t, cs, "call_operation", gatedArgs)
		if res.IsError {
			t.Fatalf("confirmed call failed: %s", resultText(res))
		}
		if got := probe.seen("gated"); len(got) != 1 || !got[0] {
			t.Fatalf("handler saw HumanConfirmed = %v, want [true]", got)
		}
	})

	t.Run("confirmed destructive operation outside the gated set does not", func(t *testing.T) {
		cs := env.connect(t, clientOpts{bearer: env.bearer, answer: accept})
		res := callTool(t, cs, "call_operation", ungatedArgs)
		if res.IsError {
			t.Fatalf("confirmed call failed: %s", resultText(res))
		}
		if got := probe.seen("ungated"); len(got) != 1 || got[0] {
			t.Fatalf("handler saw HumanConfirmed = %v, want [false]", got)
		}
	})

	t.Run("declined, cancelled and unconfirmable calls never reach the handler", func(t *testing.T) {
		before := len(probe.seen("gated"))
		for _, ans := range []*mcp.ElicitResult{{Action: "decline"}, {Action: "cancel"}} {
			cs := env.connect(t, clientOpts{bearer: env.bearer, answer: ans})
			callTool(t, cs, "call_operation", gatedArgs)
		}
		cs := env.connect(t, clientOpts{bearer: env.bearer}) // cannot elicit
		res := callTool(t, cs, "call_operation", gatedArgs)
		if !res.IsError {
			t.Fatalf("a client that cannot confirm was not refused: %s", resultText(res))
		}
		if after := len(probe.seen("gated")); after != before {
			t.Fatalf("handler ran %d extra time(s) without a confirmation", after-before)
		}
	})

	t.Run("direct REST call with any headers sees false", func(t *testing.T) {
		for _, hdr := range []map[string]string{
			{},
			{"X-Human-Confirmed": "true", "X-Mah-Human-Confirmation": "1", "X-Confirmed": "true"},
			{"X-Forwarded-For": "127.0.0.1", "Origin": srv.URL, "Sec-Fetch-Site": "same-origin"},
		} {
			before := len(probe.seen("gated"))
			req, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/note/share?noteId=1", strings.NewReader("{}"))
			req.Header.Set("Authorization", env.bearer)
			req.Header.Set("Content-Type", "application/json")
			for k, v := range hdr {
				req.Header.Set(k, v)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			got := probe.seen("gated")
			if len(got) != before+1 {
				t.Fatalf("REST call (status %d) did not reach the stub handler", resp.StatusCode)
			}
			if got[len(got)-1] {
				t.Fatalf("REST call with headers %v saw HumanConfirmed = true", hdr)
			}
		}
	})
}
