package mcpclient

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// TestConcurrentListTools exercises the shared client from several goroutines and
// asserts that every request got its own id.
func TestConcurrentListTools(t *testing.T) {
	const workers = 16

	var (
		mu  sync.Mutex
		ids = map[string]int{}
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRPCRequest(t, r)
		switch req.Method {
		case "server/discover":
			writeJSONRPCError(w, req.ID, -32601, "legacy peer")
		case "initialize":
			writeJSONRPC(w, req.ID, initializeResultJSON(map[string]any{"tools": map[string]any{}}))
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			mu.Lock()
			ids[string(req.ID)]++
			mu.Unlock()
			writeJSONRPC(w, req.ID, map[string]any{
				"tools": []map[string]any{{"name": "shared"}},
			})
		default:
			t.Errorf("unexpected method %q", req.Method)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client, err := Connect(context.Background(), server.URL+"/mcp", Options{})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer client.Close()

	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tools, err := client.ListTools(context.Background())
			if err != nil {
				errs <- err
				return
			}
			if len(tools.Items) != 1 {
				errs <- fmt.Errorf("got %d tools, want 1", len(tools.Items))
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent ListTools: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(ids) != workers {
		t.Errorf("saw %d distinct request ids, want %d", len(ids), workers)
	}
	for id, count := range ids {
		if count != 1 {
			t.Errorf("request id %s used %d times", id, count)
		}
	}
}
