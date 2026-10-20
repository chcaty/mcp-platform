package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

// --- Snapshot endpoints --------------------------------------------------

func TestSnapshotPollAuthorization(t *testing.T) {
	server, _, _, gateway := newTestServer(t, nil)
	gateway.current = &contracts.GatewaySnapshot{Revision: 5}

	cases := []struct {
		name    string
		headers map[string]string
		status  int
	}{
		{"no credential", nil, http.StatusUnauthorized},
		{"wrong credential", bearer("nope"), http.StatusUnauthorized},
		{"bearer", bearer(testControlToken), http.StatusOK},
		{"platform token header", map[string]string{"X-MCP-Platform-Token": testControlToken}, http.StatusOK},
		{"console token is not a control credential", map[string]string{consoleTokenHeader: testConsoleToken}, http.StatusUnauthorized},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			response := do(t, server, http.MethodGet, "/internal/snapshot?since=0", "", testCase.headers)
			if response.Code != testCase.status {
				t.Fatalf("status = %d, want %d", response.Code, testCase.status)
			}
		})
	}
}

func TestSnapshotPollReturnsSnapshotAndNotModified(t *testing.T) {
	server, _, _, gateway := newTestServer(t, nil)
	gateway.current = &contracts.GatewaySnapshot{Revision: 5, ChecksumSHA256: "abc"}

	response := do(t, server, http.MethodGet, "/internal/snapshot?since=0", "", bearer(testControlToken))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	var snapshot contracts.GatewaySnapshot
	if err := json.Unmarshal(response.Body.Bytes(), &snapshot); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	if snapshot.Revision != 5 || snapshot.ChecksumSHA256 != "abc" {
		t.Fatalf("snapshot = %+v, want revision 5 and checksum abc", snapshot)
	}

	upToDate := do(t, server, http.MethodGet, "/internal/snapshot?since=5", "", bearer(testControlToken))
	if upToDate.Code != http.StatusNotModified {
		t.Fatalf("status = %d, want 304", upToDate.Code)
	}
}

func TestSnapshotPollWithoutStoreAnswers503(t *testing.T) {
	server, _, _, _ := newTestServer(t, func(options *Options) { options.Gateway = nil })

	response := do(t, server, http.MethodGet, "/internal/snapshot", "", bearer(testControlToken))
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", response.Code)
	}
}

func TestSnapshotStreamRequiresControlToken(t *testing.T) {
	server, _, _, _ := newTestServer(t, nil)

	response := do(t, server, http.MethodGet, "/internal/snapshot/stream", "", nil)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", response.Code)
	}
}

func TestSnapshotStreamEmitsSnapshot(t *testing.T) {
	server, _, _, gateway := newTestServer(t, nil)
	gateway.current = &contracts.GatewaySnapshot{Revision: 3}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request := httptest.NewRequest(http.MethodGet, "/internal/snapshot/stream?since=0", nil).WithContext(ctx)
	request.Header.Set("Authorization", "Bearer "+testControlToken)

	// The recorder signals the first write, so the test never reads the body
	// while the handler goroutine is still writing to it.
	recorder := newSignalingRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		server.Handler().ServeHTTP(recorder, request)
	}()

	select {
	case <-recorder.firstWrite:
	case <-time.After(2 * time.Second):
		cancel()
		<-done
		t.Fatal("the snapshot stream did not emit anything")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the snapshot stream did not stop after its context was cancelled")
	}

	if contentType := recorder.Header().Get("Content-Type"); contentType != "text/event-stream" {
		t.Fatalf("content type = %q, want text/event-stream", contentType)
	}
	if body := recorder.Body.String(); !strings.Contains(body, `"revision":3`) {
		t.Fatalf("stream body = %q, want the revision-3 snapshot", body)
	}
}

// signalingRecorder is a response recorder that closes firstWrite on its first
// write, which lets a test wait for a streaming handler without racing it.
type signalingRecorder struct {
	*httptest.ResponseRecorder
	firstWrite chan struct{}
	once       sync.Once
}

func newSignalingRecorder() *signalingRecorder {
	return &signalingRecorder{
		ResponseRecorder: httptest.NewRecorder(),
		firstWrite:       make(chan struct{}),
	}
}

func (r *signalingRecorder) Write(data []byte) (int, error) {
	written, err := r.ResponseRecorder.Write(data)
	r.once.Do(func() { close(r.firstWrite) })
	return written, err
}

func TestControlStatusReportsRevision(t *testing.T) {
	server, _, _, gateway := newTestServer(t, nil)
	gateway.current = &contracts.GatewaySnapshot{Revision: 7}

	response := do(t, server, http.MethodGet, "/internal/control-status", "", bearer(testControlToken))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	if body := strings.TrimSpace(response.Body.String()); body != `{"revision":7}` {
		t.Fatalf("body = %q, want revision 7", body)
	}

	unauthorized := do(t, server, http.MethodGet, "/internal/control-status", "", nil)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", unauthorized.Code)
	}
}
