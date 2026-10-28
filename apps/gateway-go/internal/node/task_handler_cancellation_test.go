package node

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mcp-platform/gateway/internal/registry"
)

func TestHTTPTaskRequestCancellationStopsDownstreamCall(t *testing.T) {
	h := newJWKSHarness(t)
	n := newTestNode(t, h.configure)
	downstream := newFakeDownstream(t)
	started, canceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	blocked := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return
		}
		var rpc struct {
			Method string `json:"method"`
		}
		_ = json.Unmarshal(body, &rpc)
		if rpc.Method == "tasks/get" {
			close(started)
			select {
			case <-r.Context().Done():
				close(canceled)
			case <-release:
			}
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		downstream.srv.Config.Handler.ServeHTTP(w, r)
	}))
	defer blocked.Close()
	defer close(release)
	if err := n.reg.Reload(context.Background(), "srv-1", registry.RouteConfig{URL: blocked.URL, Transport: "http", Enabled: true, Expose: true}); err != nil {
		t.Fatal(err)
	}
	setDocument(n, allAccess())
	credential := h.token(t, nil)
	authenticated, err := n.authenticator.Authenticate(context.Background(), "Bearer "+credential, "")
	if err != nil {
		t.Fatal(err)
	}
	token := mintTaskToken(t, n, defaultRoute(), authenticated.User)
	body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tasks/get","params":{"taskId":%q}}`, token)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request := httptest.NewRequest(http.MethodPost, "/mcp/srv-1", bytes.NewBufferString(body)).WithContext(ctx)
	request.Header.Set("Authorization", "Bearer "+credential)
	done := make(chan struct{})
	go func() { defer close(done); n.handler().ServeHTTP(httptest.NewRecorder(), request) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("task request never reached downstream")
	}
	cancel()
	for _, signal := range []<-chan struct{}{done, canceled} {
		select {
		case <-signal:
		case <-time.After(2 * time.Second):
			t.Fatal("HTTP cancellation did not stop the task request")
		}
	}
}
