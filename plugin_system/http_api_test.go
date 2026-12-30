package plugin_system

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// loopbackPlugin is the `plugin` manifest line for a test whose plugin talks to
// an address on this machine.
//
// httptest listens on loopback, and the dial-time layer of the egress control
// denies a loopback address to every plugin — legacy ones included, since
// exempting them would exempt exactly the population the deny exists for.
// Reaching one means naming the address in `network` and declaring
// allow_private_hosts, which is what a real plugin pointed at a LAN service has
// to do too. Naming the address is required as well as sufficient: a *name*
// rule deliberately never lifts the deny.
//
// The capability list is exactly what these plugins use: mah.http and
// mah.inject. An ungranted capability is a key that is never set, so widening
// this would hide a missing grant behind "attempt to index a nil value".
func loopbackPlugin(name, host string) string {
	return fmt.Sprintf(`plugin = { name = %q, version = "1.0", description = "http test",
           api_version = 1,
           capabilities = { "http", "inject" },
           network = { %q },
           allow_private_hosts = true }`, name, host)
}

// httpTestPlugin is loopbackPlugin for a live httptest server, whose address is
// read back off its URL rather than assumed: httptest falls back to [::1] when
// it cannot listen on 127.0.0.1, and the manifest has to name the address that
// will actually be dialled.
func httpTestPlugin(t *testing.T, name, srvURL string) string {
	t.Helper()
	host, _, err := net.SplitHostPort(strings.TrimPrefix(srvURL, "http://"))
	if err != nil {
		t.Fatalf("test bug: could not read the host from %q: %v", srvURL, err)
	}
	return loopbackPlugin(name, host)
}

// pollSlot polls RenderSlot until it returns a non-empty string or times out.
func pollSlot(t *testing.T, pm *PluginManager, slot string, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		result := pm.RenderSlot(context.Background(), slot, map[string]any{}, nil)
		if result != "" {
			return result
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for slot %q to produce output", slot)
	return ""
}

func TestHttpApi_GetSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		fmt.Fprint(w, "hello world")
	}))
	defer srv.Close()

	dir := t.TempDir()
	writePlugin(t, dir, "http-test", fmt.Sprintf(`
%s
http_result = ""

function init()
    mah.http.get(%q, function(resp)
        if resp.error then
            http_result = "ERR:" .. resp.error
        else
            http_result = resp.status_code .. ":" .. resp.body
        end
    end)
    mah.inject("page_bottom", function(ctx)
        return http_result
    end)
end
`, httpTestPlugin(t, "http-test", srv.URL), srv.URL))

	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer pm.Close()

	if err := pm.EnablePlugin("http-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	result := pollSlot(t, pm, "page_bottom", 5*time.Second)
	if result != "200:hello world" {
		t.Errorf("expected '200:hello world', got %q", result)
	}
}

func TestHttpApi_PostSuccess(t *testing.T) {
	var receivedBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		receivedBody = string(body)
		w.WriteHeader(201)
		fmt.Fprint(w, "created")
	}))
	defer srv.Close()

	dir := t.TempDir()
	writePlugin(t, dir, "http-test", fmt.Sprintf(`
%s
http_result = ""

function init()
    mah.http.post(%q, "my-body", function(resp)
        if resp.error then
            http_result = "ERR:" .. resp.error
        else
            http_result = resp.status_code .. ":" .. resp.body
        end
    end)
    mah.inject("page_bottom", function(ctx)
        return http_result
    end)
end
`, httpTestPlugin(t, "http-test", srv.URL), srv.URL))

	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer pm.Close()

	if err := pm.EnablePlugin("http-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	result := pollSlot(t, pm, "page_bottom", 5*time.Second)
	if result != "201:created" {
		t.Errorf("expected '201:created', got %q", result)
	}
	if receivedBody != "my-body" {
		t.Errorf("expected server to receive 'my-body', got %q", receivedBody)
	}
}

func TestHttpApi_RequestPut(t *testing.T) {
	var receivedMethod, receivedBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedMethod = r.Method
		body, _ := io.ReadAll(r.Body)
		receivedBody = string(body)
		w.WriteHeader(200)
		fmt.Fprint(w, "updated")
	}))
	defer srv.Close()

	dir := t.TempDir()
	writePlugin(t, dir, "http-test", fmt.Sprintf(`
%s
http_result = ""

function init()
    mah.http.request("PUT", %q, {
        body = "put-payload"
    }, function(resp)
        if resp.error then
            http_result = "ERR:" .. resp.error
        else
            http_result = resp.method .. ":" .. resp.body
        end
    end)
    mah.inject("page_bottom", function(ctx)
        return http_result
    end)
end
`, httpTestPlugin(t, "http-test", srv.URL), srv.URL))

	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer pm.Close()

	if err := pm.EnablePlugin("http-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	result := pollSlot(t, pm, "page_bottom", 5*time.Second)
	if result != "PUT:updated" {
		t.Errorf("expected 'PUT:updated', got %q", result)
	}
	if receivedMethod != "PUT" {
		t.Errorf("expected server to receive PUT, got %q", receivedMethod)
	}
	if receivedBody != "put-payload" {
		t.Errorf("expected server to receive 'put-payload', got %q", receivedBody)
	}
}

func TestHttpApi_CustomHeaders(t *testing.T) {
	var receivedAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedAuth = r.Header.Get("Authorization")
		w.WriteHeader(200)
		fmt.Fprint(w, "ok")
	}))
	defer srv.Close()

	dir := t.TempDir()
	writePlugin(t, dir, "http-test", fmt.Sprintf(`
%s
http_result = ""

function init()
    mah.http.get(%q, {
        headers = { ["Authorization"] = "Bearer secret123" }
    }, function(resp)
        http_result = resp.body
    end)
    mah.inject("page_bottom", function(ctx)
        return http_result
    end)
end
`, httpTestPlugin(t, "http-test", srv.URL), srv.URL))

	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer pm.Close()

	if err := pm.EnablePlugin("http-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	result := pollSlot(t, pm, "page_bottom", 5*time.Second)
	if result != "ok" {
		t.Errorf("expected 'ok', got %q", result)
	}
	if receivedAuth != "Bearer secret123" {
		t.Errorf("expected 'Bearer secret123', got %q", receivedAuth)
	}
}

func TestHttpApi_ResponseHeaders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Custom-Header", "custom-value")
		w.WriteHeader(200)
		fmt.Fprint(w, "ok")
	}))
	defer srv.Close()

	dir := t.TempDir()
	writePlugin(t, dir, "http-test", fmt.Sprintf(`
%s
http_result = ""

function init()
    mah.http.get(%q, function(resp)
        local h = resp.headers["x-custom-header"]
        if h then
            http_result = h
        else
            http_result = "NO_HEADER"
        end
    end)
    mah.inject("page_bottom", function(ctx)
        return http_result
    end)
end
`, httpTestPlugin(t, "http-test", srv.URL), srv.URL))

	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer pm.Close()

	if err := pm.EnablePlugin("http-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	result := pollSlot(t, pm, "page_bottom", 5*time.Second)
	if result != "custom-value" {
		t.Errorf("expected 'custom-value', got %q", result)
	}
}

// TestHttpApi_NetworkError pins that a genuine transport failure reaches the
// callback as resp.error.
//
// The manifest names 127.0.0.1 so the request is actually dialled: without it
// the egress control refuses the address before any socket is opened, and the
// test would go green on a refusal that says nothing about transport errors.
// Port 1 has nothing listening, so what comes back is a real dial failure —
// asserted as "not the egress refusal" rather than by matching the platform's
// wording for a refused connection.
func TestHttpApi_NetworkError(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "http-test", fmt.Sprintf(`
%s
http_result = ""

function init()
    mah.http.get("http://127.0.0.1:1", function(resp)
        if resp.error then
            http_result = "ERROR:" .. resp.error
        else
            http_result = "OK"
        end
    end)
    mah.inject("page_bottom", function(ctx)
        return http_result
    end)
end
`, loopbackPlugin("http-test", "127.0.0.1")))

	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer pm.Close()

	if err := pm.EnablePlugin("http-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	result := pollSlot(t, pm, "page_bottom", 5*time.Second)
	if !strings.HasPrefix(result, "ERROR:") {
		t.Errorf("expected a transport error, got %q", result)
	}
	if strings.Contains(result, "blocked request") {
		t.Errorf("the request never left the process: egress refused it, so this "+
			"says nothing about transport errors: %q", result)
	}
}

func TestHttpApi_InvalidScheme(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "http-test", `
plugin = { name = "http-test", version = "1.0", description = "http test" }
http_result = ""

function init()
    mah.http.get("ftp://example.com/file", function(resp)
        if resp.error then
            http_result = "SCHEME_ERROR"
        else
            http_result = "OK"
        end
    end)
    mah.inject("page_bottom", function(ctx)
        return http_result
    end)
end
`)

	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer pm.Close()

	if err := pm.EnablePlugin("http-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	result := pollSlot(t, pm, "page_bottom", 5*time.Second)
	if result != "SCHEME_ERROR" {
		t.Errorf("expected 'SCHEME_ERROR', got %q", result)
	}
}

func TestHttpApi_BodySizeLimit(t *testing.T) {
	// Create a response larger than 5MB
	bigBody := strings.Repeat("A", maxHttpResponseBody+1000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		fmt.Fprint(w, bigBody)
	}))
	defer srv.Close()

	dir := t.TempDir()
	writePlugin(t, dir, "http-test", fmt.Sprintf(`
%s
http_result = ""

function init()
    mah.http.get(%q, function(resp)
        if resp.error then
            http_result = "ERR:" .. resp.error
        else
            http_result = tostring(#resp.body)
        end
    end)
    mah.inject("page_bottom", function(ctx)
        return http_result
    end)
end
`, httpTestPlugin(t, "http-test", srv.URL), srv.URL))

	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer pm.Close()

	if err := pm.EnablePlugin("http-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	result := pollSlot(t, pm, "page_bottom", 5*time.Second)
	expected := fmt.Sprintf("%d", maxHttpResponseBody)
	if result != expected {
		t.Errorf("expected body length %s, got %q", expected, result)
	}
}

func TestHttpApi_Timeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(5 * time.Second)
		w.WriteHeader(200)
		fmt.Fprint(w, "slow")
	}))
	defer srv.Close()

	dir := t.TempDir()
	writePlugin(t, dir, "http-test", fmt.Sprintf(`
%s
http_result = ""

function init()
    mah.http.get(%q, {
        timeout = 1
    }, function(resp)
        if resp.error then
            http_result = "TIMEOUT:" .. resp.error
        else
            http_result = "OK"
        end
    end)
    mah.inject("page_bottom", function(ctx)
        return http_result
    end)
end
`, httpTestPlugin(t, "http-test", srv.URL), srv.URL))

	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer pm.Close()

	if err := pm.EnablePlugin("http-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	result := pollSlot(t, pm, "page_bottom", 5*time.Second)
	if !strings.HasPrefix(result, "TIMEOUT:") {
		t.Errorf("expected the request to time out, got %q", result)
	}
	// The manifest names the server's address so the request is really made and
	// really times out. Without that check this test goes green on the egress
	// refusal, which arrives instantly and has nothing to do with timeouts.
	if strings.Contains(result, "blocked request") {
		t.Errorf("the request never left the process: egress refused it, so no "+
			"timeout was exercised: %q", result)
	}
}

func TestHttpApi_CustomTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(500 * time.Millisecond)
		w.WriteHeader(200)
		fmt.Fprint(w, "ok")
	}))
	defer srv.Close()

	dir := t.TempDir()
	writePlugin(t, dir, "http-test", fmt.Sprintf(`
%s
http_result = ""

function init()
    mah.http.get(%q, {
        timeout = 5
    }, function(resp)
        if resp.error then
            http_result = "ERR:" .. resp.error
        else
            http_result = resp.body
        end
    end)
    mah.inject("page_bottom", function(ctx)
        return http_result
    end)
end
`, httpTestPlugin(t, "http-test", srv.URL), srv.URL))

	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer pm.Close()

	if err := pm.EnablePlugin("http-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	result := pollSlot(t, pm, "page_bottom", 5*time.Second)
	if result != "ok" {
		t.Errorf("expected 'ok', got %q", result)
	}
}

func TestHttpApi_NonOkStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
		fmt.Fprint(w, "not found")
	}))
	defer srv.Close()

	dir := t.TempDir()
	writePlugin(t, dir, "http-test", fmt.Sprintf(`
%s
http_result = ""

function init()
    mah.http.get(%q, function(resp)
        if resp.error then
            http_result = "ERR:" .. resp.error
        else
            http_result = resp.status_code .. ":" .. resp.body
        end
    end)
    mah.inject("page_bottom", function(ctx)
        return http_result
    end)
end
`, httpTestPlugin(t, "http-test", srv.URL), srv.URL))

	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer pm.Close()

	if err := pm.EnablePlugin("http-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	result := pollSlot(t, pm, "page_bottom", 5*time.Second)
	if result != "404:not found" {
		t.Errorf("expected '404:not found', got %q", result)
	}
}

func TestHttpApi_UserAgent(t *testing.T) {
	var receivedUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedUA = r.Header.Get("User-Agent")
		w.WriteHeader(200)
		fmt.Fprint(w, "ok")
	}))
	defer srv.Close()

	dir := t.TempDir()

	// Test default user-agent
	writePlugin(t, dir, "http-test", fmt.Sprintf(`
%s
http_result = ""

function init()
    mah.http.get(%q, function(resp)
        http_result = "done"
    end)
    mah.inject("page_bottom", function(ctx)
        return http_result
    end)
end
`, httpTestPlugin(t, "http-test", srv.URL), srv.URL))

	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}

	if err := pm.EnablePlugin("http-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	result := pollSlot(t, pm, "page_bottom", 5*time.Second)
	if result != "done" {
		t.Errorf("expected 'done', got %q", result)
	}
	if receivedUA != httpUserAgent {
		t.Errorf("expected default UA %q, got %q", httpUserAgent, receivedUA)
	}
	pm.Close()

	// Test custom user-agent override
	dir2 := t.TempDir()
	receivedUA = ""
	writePlugin(t, dir2, "http-test2", fmt.Sprintf(`
%s
http_result = ""

function init()
    mah.http.get(%q, {
        headers = { ["User-Agent"] = "CustomAgent/2.0" }
    }, function(resp)
        http_result = "done"
    end)
    mah.inject("page_bottom", function(ctx)
        return http_result
    end)
end
`, httpTestPlugin(t, "http-test2", srv.URL), srv.URL))

	pm2, err := NewPluginManager(dir2)
	if err != nil {
		t.Fatal(err)
	}
	defer pm2.Close()

	if err := pm2.EnablePlugin("http-test2"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	result = pollSlot(t, pm2, "page_bottom", 5*time.Second)
	if result != "done" {
		t.Errorf("expected 'done', got %q", result)
	}
	if receivedUA != "CustomAgent/2.0" {
		t.Errorf("expected 'CustomAgent/2.0', got %q", receivedUA)
	}
}

func TestHttpApi_RequestDelete(t *testing.T) {
	var receivedMethod string
	var receivedBodyLen int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedMethod = r.Method
		body, _ := io.ReadAll(r.Body)
		receivedBodyLen = len(body)
		w.WriteHeader(204)
	}))
	defer srv.Close()

	dir := t.TempDir()
	writePlugin(t, dir, "http-test", fmt.Sprintf(`
%s
http_result = ""

function init()
    mah.http.request("DELETE", %q, {}, function(resp)
        if resp.error then
            http_result = "ERR:" .. resp.error
        else
            http_result = resp.method .. ":" .. resp.status_code
        end
    end)
    mah.inject("page_bottom", function(ctx)
        return http_result
    end)
end
`, httpTestPlugin(t, "http-test", srv.URL), srv.URL))

	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer pm.Close()

	if err := pm.EnablePlugin("http-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	result := pollSlot(t, pm, "page_bottom", 5*time.Second)
	if result != "DELETE:204" {
		t.Errorf("expected 'DELETE:204', got %q", result)
	}
	if receivedMethod != "DELETE" {
		t.Errorf("expected server to receive DELETE, got %q", receivedMethod)
	}
	if receivedBodyLen != 0 {
		t.Errorf("expected empty body for DELETE, got %d bytes", receivedBodyLen)
	}
}

func TestHttpApi_ConcurrentRequests(t *testing.T) {
	var mu sync.Mutex
	var requestCount int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requestCount++
		mu.Unlock()
		w.WriteHeader(200)
		fmt.Fprintf(w, "resp-%s", r.URL.Path)
	}))
	defer srv.Close()

	dir := t.TempDir()
	writePlugin(t, dir, "http-test", fmt.Sprintf(`
%s
done_count = 0
http_result = ""

function init()
    for i = 1, 5 do
        mah.http.get(%q .. "/" .. tostring(i), function(resp)
            done_count = done_count + 1
            if done_count == 5 then
                http_result = "ALL_DONE"
            end
        end)
    end
    mah.inject("page_bottom", function(ctx)
        return http_result
    end)
end
`, httpTestPlugin(t, "http-test", srv.URL), srv.URL))

	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer pm.Close()

	if err := pm.EnablePlugin("http-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	result := pollSlot(t, pm, "page_bottom", 5*time.Second)
	if result != "ALL_DONE" {
		t.Errorf("expected 'ALL_DONE', got %q", result)
	}
	mu.Lock()
	if requestCount != 5 {
		t.Errorf("expected server to receive 5 requests, got %d", requestCount)
	}
	mu.Unlock()
}

func TestHttpApi_MultiValueHeaders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("X-Multi", "val1")
		w.Header().Add("X-Multi", "val2")
		w.WriteHeader(200)
		fmt.Fprint(w, "ok")
	}))
	defer srv.Close()

	dir := t.TempDir()
	writePlugin(t, dir, "http-test", fmt.Sprintf(`
%s
http_result = ""

function init()
    mah.http.get(%q, function(resp)
        local h = resp.headers["x-multi"]
        if h then
            http_result = h
        else
            http_result = "NO_HEADER"
        end
    end)
    mah.inject("page_bottom", function(ctx)
        return http_result
    end)
end
`, httpTestPlugin(t, "http-test", srv.URL), srv.URL))

	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer pm.Close()

	if err := pm.EnablePlugin("http-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	result := pollSlot(t, pm, "page_bottom", 5*time.Second)
	if result != "val1, val2" {
		t.Errorf("expected 'val1, val2', got %q", result)
	}
}

// ── Sync HTTP API tests ──

func TestHttpApi_GetSyncSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		fmt.Fprint(w, "sync hello")
	}))
	defer srv.Close()

	dir := t.TempDir()
	writePlugin(t, dir, "http-test", fmt.Sprintf(`
%s
function init()
    mah.inject("page_bottom", function(ctx)
        local resp = mah.http.get_sync(%q)
        if resp.error then
            return "ERR:" .. resp.error
        end
        return resp.status_code .. ":" .. resp.body
    end)
end
`, httpTestPlugin(t, "http-test", srv.URL), srv.URL))

	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer pm.Close()

	if err := pm.EnablePlugin("http-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	result := pm.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if result != "200:sync hello" {
		t.Errorf("expected '200:sync hello', got %q", result)
	}
}

func TestHttpApi_PostSyncSuccess(t *testing.T) {
	var receivedBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		receivedBody = string(body)
		w.WriteHeader(201)
		fmt.Fprint(w, "sync created")
	}))
	defer srv.Close()

	dir := t.TempDir()
	writePlugin(t, dir, "http-test", fmt.Sprintf(`
%s
function init()
    mah.inject("page_bottom", function(ctx)
        local resp = mah.http.post_sync(%q, "sync-body")
        if resp.error then
            return "ERR:" .. resp.error
        end
        return resp.status_code .. ":" .. resp.body
    end)
end
`, httpTestPlugin(t, "http-test", srv.URL), srv.URL))

	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer pm.Close()

	if err := pm.EnablePlugin("http-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	result := pm.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if result != "201:sync created" {
		t.Errorf("expected '201:sync created', got %q", result)
	}
	if receivedBody != "sync-body" {
		t.Errorf("expected server to receive 'sync-body', got %q", receivedBody)
	}
}

// TestHttpApi_GetSyncNetworkError is TestHttpApi_NetworkError for the sync API:
// the manifest names the address so a socket is really opened, and the
// assertion rules out the egress refusal that would otherwise stand in for a
// transport error.
func TestHttpApi_GetSyncNetworkError(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "http-test", fmt.Sprintf(`
%s
function init()
    mah.inject("page_bottom", function(ctx)
        local resp = mah.http.get_sync("http://127.0.0.1:1")
        if resp.error then
            return "ERROR:" .. resp.error
        end
        return "OK"
    end)
end
`, loopbackPlugin("http-test", "127.0.0.1")))

	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer pm.Close()

	if err := pm.EnablePlugin("http-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	result := pm.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if !strings.HasPrefix(result, "ERROR:") {
		t.Errorf("expected a transport error, got %q", result)
	}
	if strings.Contains(result, "blocked request") {
		t.Errorf("the request never left the process: egress refused it, so this "+
			"says nothing about transport errors: %q", result)
	}
}

func TestHttpApi_GetSyncInvalidScheme(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "http-test", `
plugin = { name = "http-test", version = "1.0", description = "http test" }
function init()
    mah.inject("page_bottom", function(ctx)
        local resp = mah.http.get_sync("ftp://example.com/file")
        if resp.error then
            return "SCHEME_ERROR"
        end
        return "OK"
    end)
end
`)

	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer pm.Close()

	if err := pm.EnablePlugin("http-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	result := pm.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if result != "SCHEME_ERROR" {
		t.Errorf("expected 'SCHEME_ERROR', got %q", result)
	}
}

func TestHttpApi_PostSyncWithHeaders(t *testing.T) {
	var receivedAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedAuth = r.Header.Get("Authorization")
		w.WriteHeader(200)
		fmt.Fprint(w, "authed")
	}))
	defer srv.Close()

	dir := t.TempDir()
	writePlugin(t, dir, "http-test", fmt.Sprintf(`
%s
function init()
    mah.inject("page_bottom", function(ctx)
        local resp = mah.http.post_sync(%q, "{}", {
            headers = { Authorization = "Key abc123" }
        })
        if resp.error then
            return "ERR:" .. resp.error
        end
        return resp.body
    end)
end
`, httpTestPlugin(t, "http-test", srv.URL), srv.URL))

	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer pm.Close()

	if err := pm.EnablePlugin("http-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	result := pm.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	if result != "authed" {
		t.Errorf("expected 'authed', got %q", result)
	}
	if receivedAuth != "Key abc123" {
		t.Errorf("expected 'Key abc123', got %q", receivedAuth)
	}
}

func TestHttpApi_GetSyncBodySizeLimit(t *testing.T) {
	bigBody := strings.Repeat("B", maxHttpResponseBody+1000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		fmt.Fprint(w, bigBody)
	}))
	defer srv.Close()

	dir := t.TempDir()
	writePlugin(t, dir, "http-test", fmt.Sprintf(`
%s
function init()
    mah.inject("page_bottom", function(ctx)
        local resp = mah.http.get_sync(%q)
        if resp.error then
            return "ERR:" .. resp.error
        end
        return tostring(#resp.body)
    end)
end
`, httpTestPlugin(t, "http-test", srv.URL), srv.URL))

	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer pm.Close()

	if err := pm.EnablePlugin("http-test"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}

	result := pm.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	expected := fmt.Sprintf("%d", maxHttpResponseBody)
	if result != expected {
		t.Errorf("expected body length %s, got %q", expected, result)
	}
}

// Sec-Fetch-Site is a browser's word, and what guards the review window of a request to an
// AI: a plugin must not be able to say it to this server.
func TestHttpApi_DoesNotClaimToBeAPage(t *testing.T) {
	got := make(chan http.Header, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got <- r.Header }))
	defer srv.Close()
	dir := t.TempDir()
	writePlugin(t, dir, "http-test", fmt.Sprintf(`
%s
function init()
    local headers = { ["sec-fetch-SITE"] = "same-origin", ["Sec-Fetch-Mode"] = "navigate" }
    mah.http.get(%q, { headers = headers }, function() end)
    mah.http.get_sync(%q, { headers = headers })
end
`, httpTestPlugin(t, "http-test", srv.URL), srv.URL, srv.URL))
	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer pm.Close()
	if err := pm.EnablePlugin("http-test"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		select {
		case h := <-got:
			if h.Get("Sec-Fetch-Site") != "" || h.Get("Sec-Fetch-Mode") != "navigate" {
				t.Errorf("sent %v", h)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no request")
		}
	}
}
