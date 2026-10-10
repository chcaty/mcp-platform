package registry

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSDKExchangeReadsLiveSSEAndKeepsExtensions(t *testing.T) {
	released := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(released) }) }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var req struct {
			ID     any
			Method string
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if req.Method == "initialize" {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Mcp-Session-Id", "session-1")
			json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{
				"protocolVersion": "2026-07-28", "capabilities": map[string]any{"extensions": map[string]any{"vendor/future": map[string]any{}}},
			}})
			return
		}
		if req.Method == "notifications/initialized" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		if req.Method != "server/discover" && r.Header.Get("Mcp-Session-Id") != "session-1" {
			t.Error("session id lost")
		}
		if req.Method != "tools/call" {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{}})
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message\r\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\",\"params\":{}}\r\n\r\n")
		result, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{
			"resultType": "task", "taskId": "task-1", "status": "working", "ttlMs": nil, "_meta": map[string]any{"ui": map[string]any{"resourceUri": "ui://app/view.html"}}, "vendor/future": true,
		}})
		fmt.Fprintf(w, "event: message\r\ndata: %s\r\n\r\n", result)
		w.(http.Flusher).Flush()
		select {
		case <-released:
		case <-r.Context().Done():
		}
	}))
	defer func() { release(); server.Close() }()
	registry := New()
	defer registry.CloseAll()
	if err := registry.Reload(t.Context(), "app", RouteConfig{URL: server.URL, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	capabilities := registry.Get("app").Protocol.Capabilities
	if capabilities["extensions"].(map[string]any)["vendor/future"] == nil {
		t.Fatal("handshake lost unknown extension capabilities")
	}
	result := make(chan any, 1)
	errs := make(chan error, 1)
	go func() {
		value, err := registry.RawRequest(t.Context(), "app", "", "tools/call", map[string]any{"name": "app"}, "upstream-1")
		if err != nil {
			errs <- err
		} else {
			result <- value
		}
	}()
	select {
	case err := <-errs:
		t.Fatal(err)
	case value := <-result:
		object := value.(map[string]any)
		if object["resultType"] != "task" || object["vendor/future"] != true || object["_meta"] == nil {
			t.Fatalf("extension data lost: %#v", object)
		}
	case <-time.After(5 * time.Second):
		release()
		t.Fatal("response waited for SSE EOF instead of matching frame")
	}
}

func TestSDKHandshakeResponseLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, strings.Repeat(" ", (1<<20)+1))
		fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"result":{}}`)
	}))
	defer server.Close()
	registry := New()
	defer registry.CloseAll()
	err := registry.Reload(t.Context(), "oversized", RouteConfig{URL: server.URL, Enabled: true})
	if err == nil || !strings.Contains(err.Error(), "size limit") {
		t.Fatalf("error = %v, want size limit rejection", err)
	}
}

func TestSameUpstreamIDDoesNotMixConcurrentResults(t *testing.T) {
	fake := newFakeMCP(t)
	fake.setRPCOverride(func(method string, id any, params map[string]any) (any, *jsonRPCError, string) {
		if method == "tools/call" {
			return map[string]any{"name": params["name"]}, nil, ""
		}
		return nil, nil, ""
	})
	registry := New()
	defer registry.CloseAll()
	if err := registry.Reload(t.Context(), "app", RouteConfig{URL: fake.srv.URL, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	for i := range 16 {
		group.Add(1)
		go func() {
			defer group.Done()
			name := fmt.Sprint(i)
			result, err := registry.RawRequest(t.Context(), "app", "", "tools/call", map[string]any{"name": name}, 7)
			if err != nil {
				t.Error(err)
				return
			}
			if result.(map[string]any)["name"] != name {
				t.Errorf("request %s got %#v", name, result)
			}
		}()
	}
	group.Wait()
}

// serveStreamableMCP answers the Streamable HTTP handshake the way a Starlette
// Mount child does once the request reaches the real endpoint.
func serveStreamableMCP(t *testing.T, w http.ResponseWriter, r *http.Request, calls *[]string) {
	t.Helper()
	if r.Method == http.MethodDelete {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var req struct {
		ID     any            `json:"id"`
		Method string         `json:"method"`
		Params map[string]any `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		t.Error(err)
		return
	}
	if calls != nil {
		*calls = append(*calls, r.Method+" "+r.URL.Path+" "+req.Method)
	}
	switch req.Method {
	case "initialize":
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Mcp-Session-Id", "session-1")
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{
			"protocolVersion": "2026-07-28",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "trailing-slash", "version": "1.0.0"},
		}})
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
	default:
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"ok": true}})
	}
}

// A Starlette `Mount("/mcp", ...)` — and therefore the MCP Python SDK's
// streamable_http_app, which registers exactly that way — answers the bare path
// a manifest declares with a 307 to the trailing-slash form. This transport is
// the http.Client's RoundTripper, so returning that redirect as an error (what
// it used to do for every non-2xx) stops net/http from ever following it and the
// handshake can never complete.
func TestSDKExchangeFollowsSameHostRedirect(t *testing.T) {
	var (
		mu        sync.Mutex
		redirects int
		calls     []string
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mcp" {
			mu.Lock()
			redirects++
			mu.Unlock()
			// Absolute, like Starlette writes it.
			w.Header().Set("Location", "http://"+r.Host+"/mcp/")
			w.WriteHeader(http.StatusTemporaryRedirect)
			return
		}
		serveStreamableMCP(t, w, r, &calls)
	}))
	defer server.Close()

	registry := New()
	defer registry.CloseAll()
	if err := registry.Reload(t.Context(), "trailing", RouteConfig{URL: server.URL + "/mcp", Enabled: true}); err != nil {
		t.Fatalf("handshake through a same-host redirect failed: %v", err)
	}
	if _, err := registry.RawRequest(t.Context(), "trailing", "", "tools/list", map[string]any{}, 1); err != nil {
		t.Fatalf("request after redirect failed: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if redirects == 0 {
		t.Fatal("the redirect was never exercised")
	}
	// Every request that reached the downstream server must have arrived on the
	// redirected path, with the POST body replayed rather than dropped.
	if len(calls) == 0 {
		t.Fatal("no request reached the redirected endpoint")
	}
	for _, call := range calls {
		if !strings.Contains(call, " /mcp/ ") {
			t.Fatalf("request reached the un-redirected path: %q (all: %v)", call, calls)
		}
	}
	found := false
	for _, call := range calls {
		if strings.HasSuffix(call, " tools/list") {
			found = true
		}
	}
	if !found {
		t.Fatalf("the replayed tools/list POST never arrived: %v", calls)
	}
}

// A cross-host Location must not be followed: the replayed request carries the
// internal service token, so following it would hand that credential to whatever
// host the downstream server names.
func TestSDKExchangeRefusesCrossHostRedirect(t *testing.T) {
	var leaked bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Internal-Token") != "" {
			leaked = true
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer other.Close()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", other.URL+"/mcp")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	defer server.Close()

	registry := New()
	defer registry.CloseAll()
	err := registry.Reload(t.Context(), "cross", RouteConfig{
		URL:     server.URL,
		Headers: map[string]string{"X-Internal-Token": "internal-secret"},
		Enabled: true,
	})
	if err == nil || !strings.Contains(err.Error(), "307") {
		t.Fatalf("error = %v, want the 307 to be reported instead of followed", err)
	}
	if leaked {
		t.Fatal("internal token reached the cross-host redirect target")
	}
}

func TestReplayableRedirectClassification(t *testing.T) {
	// Only 307/308 preserve method and body. 303 rewrites POST to GET, and Go's
	// client downgrades 301/302 the same way, so a JSON-RPC call must not be sent
	// through them.
	for status, want := range map[int]bool{
		http.StatusTemporaryRedirect: true,
		http.StatusPermanentRedirect: true,
		http.StatusMovedPermanently:  false,
		http.StatusFound:             false,
		http.StatusSeeOther:          false,
		http.StatusOK:                false,
	} {
		if got := isReplayableRedirect(status); got != want {
			t.Errorf("isReplayableRedirect(%d) = %v, want %v", status, got, want)
		}
	}
}

func TestSameEndpointRedirectScope(t *testing.T) {
	from := &url.URL{Scheme: "http", Host: "10.1.0.7:8730", Path: "/mcp"}
	for _, testCase := range []struct {
		location string
		wantOK   bool
		wantPath string
	}{
		{"http://10.1.0.7:8730/mcp/", true, "/mcp/"},
		{"/mcp/", true, "/mcp/"},
		{"", false, ""},
		{"https://10.1.0.7:8730/mcp/", false, ""},
		{"http://evil.example.com/mcp/", false, ""},
		{"http://10.1.0.7:9999/mcp/", false, ""},
	} {
		target, ok := sameEndpointRedirect(from, testCase.location)
		if ok != testCase.wantOK {
			t.Errorf("sameEndpointRedirect(%q) ok = %v, want %v", testCase.location, ok, testCase.wantOK)
			continue
		}
		if ok && target.Path != testCase.wantPath {
			t.Errorf("sameEndpointRedirect(%q) path = %q, want %q", testCase.location, target.Path, testCase.wantPath)
		}
	}
}
