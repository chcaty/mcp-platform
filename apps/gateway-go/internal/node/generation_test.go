package node

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/contracts/identity"
	"github.com/mcp-platform/gateway/internal/admission"
	"github.com/mcp-platform/gateway/internal/config"
	"github.com/mcp-platform/gateway/internal/registry"
)

type gatedBody struct {
	io.Reader
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *gatedBody) Read(p []byte) (int, error) {
	b.once.Do(func() { close(b.entered); <-b.release })
	return b.Reader.Read(p)
}
func (b *gatedBody) Close() error { return nil }
func generationDoc(url string, grants []contracts.AccessGrant) *contracts.RoutesDocument {
	return &contracts.RoutesDocument{Version: 1, ClaimMapping: identity.DefaultClaimMapping(), Servers: map[string]contracts.RouteServerEntry{"s": {DisplayName: "s", URL: url, Expose: true, Transport: "http"}}, Grants: grants, Publications: map[string]contracts.RouteToolPublication{}}
}

func TestRequestPinsGenerationBeforeReadingBody(t *testing.T) {
	for _, revoke := range []bool{false, true} {
		t.Run(map[bool]string{false: "routes", true: "acl"}[revoke], func(t *testing.T) {
			n := newTestNode(t, nil)
			old := newFakeDownstream(t)
			next := newFakeDownstream(t)
			old.setToolResult("echo", map[string]any{"content": []any{map[string]any{"type": "text", "text": "old-generation"}}})
			next.setToolResult("echo", map[string]any{"content": []any{map[string]any{"type": "text", "text": "new-generation"}}})
			if err := n.applySnapshot(generationDoc(old.srv.URL, allAccess())); err != nil {
				t.Fatal(err)
			}
			body := &gatedBody{Reader: strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`), entered: make(chan struct{}), release: make(chan struct{})}
			request := httptest.NewRequest(http.MethodPost, "/mcp/s", body)
			response := httptest.NewRecorder()
			done := make(chan struct{})
			go func() { n.handler().ServeHTTP(response, request); close(done) }()
			<-body.entered
			grants := allAccess()
			if revoke {
				grants = nil
			}
			if err := n.applySnapshot(generationDoc(next.srv.URL, grants)); err != nil {
				close(body.release)
				t.Fatal(err)
			}
			newer := doServe(t, n, http.MethodPost, "/mcp/s", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"echo"}}`, nil)
			if revoke {
				if strings.Contains(newer.Body.String(), "new-generation") || !strings.Contains(newer.Body.String(), `"error"`) {
					t.Fatalf("new ACL not used: %s", newer.Body.String())
				}
			} else if !strings.Contains(newer.Body.String(), "new-generation") {
				t.Fatalf("new route not used: %s", newer.Body.String())
			}
			close(body.release)
			<-done
			if !strings.Contains(response.Body.String(), "old-generation") {
				t.Fatalf("old request crossed generations: %s", response.Body.String())
			}
		})
	}
}

func TestCancelledSnapshotDoesNotPublishPartialRoutes(t *testing.T) {
	n := newTestNode(t, nil)
	old := newFakeDownstream(t)
	previous := generationDoc(old.srv.URL, allAccess())
	if err := n.applySnapshot(previous); err != nil {
		t.Fatal(err)
	}
	published := n.document
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := n.applySnapshotContext(ctx, generationDoc("http://127.0.0.1:1", nil)); err == nil {
		t.Fatal("cancelled candidate accepted")
	}
	if n.reg.Get("s").Config.URL != old.srv.URL || n.document != published {
		t.Fatal("cancellation changed published generation")
	}
}

func TestPublishedDocumentIsDetachedFromCaller(t *testing.T) {
	n := newTestNode(t, nil)
	downstream := newFakeDownstream(t)
	doc := generationDoc(downstream.srv.URL, allAccess())
	doc.Publications["p"] = contracts.RouteToolPublication{Tools: []contracts.ToolPublicationBinding{{}}}
	if err := n.applySnapshot(doc); err != nil {
		t.Fatal(err)
	}
	doc.Grants = nil
	delete(doc.Servers, "s")
	delete(doc.Publications, "p")
	doc.ClaimMapping.Username = "changed"
	n.mu.RLock()
	published := n.document
	n.mu.RUnlock()
	if len(published.Grants) == 0 || len(published.Servers) != 1 || len(published.Publications) != 1 || published.ClaimMapping.Username == "changed" {
		t.Fatal("caller mutated published policy")
	}
	result := doServe(t, n, http.MethodPost, "/mcp/s", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`, nil)
	if strings.Contains(result.Body.String(), `"error"`) {
		t.Fatalf("caller mutation changed access: %s", result.Body.String())
	}
}

func TestRemovedRouteKeepsOldRequestUntilGenerationRelease(t *testing.T) {
	n := newTestNode(t, nil)
	downstream := newFakeDownstream(t)
	var deletes atomic.Int32
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			deletes.Add(1)
			w.WriteHeader(204)
			return
		}
		w.Header().Set("Mcp-Session-Id", "owned-session")
		downstream.handle(w, r)
	}))
	defer endpoint.Close()
	if err := n.applySnapshot(generationDoc(endpoint.URL, allAccess())); err != nil {
		t.Fatal(err)
	}
	view, release := n.pinGeneration()
	defer release()
	removed := generationDoc("", nil)
	removed.Servers = map[string]contracts.RouteServerEntry{}
	for range 5 {
		if err := n.applySnapshot(removed); err != nil {
			t.Fatal(err)
		}
	}
	if deletes.Load() != 0 {
		t.Fatal("old request lost its retained session")
	}
	if got := doServe(t, n, http.MethodPost, "/mcp/s", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, nil); got.Code != 404 {
		t.Fatalf("new generation retained removed route: %d", got.Code)
	}
	if _, err := view.reg.RawRequest(t.Context(), "s", "", "tools/call", map[string]any{"name": "echo"}, 1); err != nil {
		t.Fatal(err)
	}
	release()
	awaitMaintenance(t, func() bool { return deletes.Load() == 1 })
	awaitMaintenance(t, func() bool { n.mu.RLock(); defer n.mu.RUnlock(); return len(n.generations) == 1 })
}

func TestCancellationAfterPartialPreparationKeepsLiveGeneration(t *testing.T) {
	n := newTestNode(t, nil)
	oldA := newFakeDownstream(t)
	oldB := newFakeDownstream(t)
	next := newFakeDownstream(t)
	original := generationDoc(oldA.srv.URL, allAccess())
	original.Servers["b"] = contracts.RouteServerEntry{URL: oldB.srv.URL, Expose: true}
	if err := n.applySnapshot(original); err != nil {
		t.Fatal(err)
	}
	published := n.document
	var deleted atomic.Int32
	replacement := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			deleted.Add(1)
			w.WriteHeader(204)
			return
		}
		w.Header().Set("Mcp-Session-Id", "candidate-only")
		next.handle(w, r)
	}))
	defer replacement.Close()
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	blocked := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer blocked.Close()
	defer close(release)
	candidate := generationDoc(replacement.URL, nil)
	candidate.Servers["b"] = contracts.RouteServerEntry{URL: blocked.URL, Expose: true}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- n.applySnapshotContext(ctx, candidate) }()
	<-entered
	awaitMaintenance(t, func() bool { return len(next.seenMethod("tools/list")) > 0 })
	if n.reg.Get("s").Config.URL != oldA.srv.URL || n.reg.Get("b").Config.URL != oldB.srv.URL || n.document != published {
		t.Fatal("candidate leaked before publication")
	}
	cancel()
	if err := <-done; err == nil {
		t.Fatal("partial preparation cancellation accepted")
	}
	if n.document != published {
		t.Fatal("cancelled policy became active")
	}
	for _, id := range []string{"s", "b"} {
		if result := doServe(t, n, http.MethodPost, "/mcp/"+id, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`, nil); strings.Contains(result.Body.String(), `"error"`) {
			t.Fatalf("old generation damaged: %s", result.Body.String())
		}
	}
	if deleted.Load() != 1 {
		t.Fatalf("candidate-only session leaked: DELETE=%d", deleted.Load())
	}
}

func TestCancelledPreparationTerminatesCandidateSession(t *testing.T) {
	for _, reconnect := range []bool{false, true} {
		for _, blockedMethod := range []string{"notifications/initialized", "tools/list"} {
			t.Run(fmt.Sprintf("reconnect=%t/%s", reconnect, blockedMethod), func(t *testing.T) {
				n := newTestNode(t, nil)
				fake := newFakeDownstream(t)
				var healthy atomic.Bool
				var deleted atomic.Int32
				entered := make(chan struct{}, 1)
				release := make(chan struct{})
				endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method == http.MethodDelete {
						deleted.Add(1)
						w.WriteHeader(204)
						return
					}
					if !healthy.Load() {
						w.WriteHeader(503)
						return
					}
					raw, _ := io.ReadAll(r.Body)
					r.Body = io.NopCloser(bytes.NewReader(raw))
					var rpc struct {
						Method string `json:"method"`
					}
					_ = json.Unmarshal(raw, &rpc)
					if rpc.Method == blockedMethod {
						select {
						case entered <- struct{}{}:
						default:
						}
						select {
						case <-r.Context().Done():
						case <-release:
						}
						return
					}
					w.Header().Set("Mcp-Session-Id", "candidate-negotiated-session")
					fake.handle(w, r)
				}))
				defer endpoint.Close()
				defer close(release)
				original := generationDoc(fake.srv.URL, allAccess())
				if reconnect {
					original.Servers["s"] = contracts.RouteServerEntry{DisplayName: "s", URL: endpoint.URL, Expose: true}
				}
				if err := n.applySnapshot(original); err != nil {
					t.Fatal(err)
				}
				published := n.document
				healthy.Store(true)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				done := make(chan struct{})
				go func() {
					defer close(done)
					if reconnect {
						n.reconnectRoutes(ctx)
					} else {
						_ = n.applySnapshotContext(ctx, generationDoc(endpoint.URL, nil))
					}
				}()
				<-entered
				cancel()
				<-done
				if deleted.Load() != 1 {
					t.Fatalf("negotiated candidate session not cleaned: DELETE=%d", deleted.Load())
				}
				if n.document != published {
					t.Fatal("canceled preparation changed policy")
				}
				if reconnect && n.reg.Get("s").Status != registry.StatusError {
					t.Fatal("canceled reconnect published candidate")
				}
				if !reconnect && n.reg.Get("s").Config.URL != fake.srv.URL {
					t.Fatal("canceled apply replaced old route")
				}
			})
		}
	}
}

func TestDisconnectedReplacementPublishesRevocationWithoutOldDestinationFallback(t *testing.T) {
	n := newTestNode(t, nil)
	old := newFakeDownstream(t)
	if err := n.applySnapshot(generationDoc(old.srv.URL, allAccess())); err != nil {
		t.Fatal(err)
	}
	view, release := n.pinGeneration()
	defer release()
	unavailable := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	defer unavailable.Close()
	next := generationDoc(unavailable.URL, nil)
	if err := n.applySnapshot(next); err != nil {
		t.Fatal(err)
	}
	if len(n.getGrants()) != 0 || n.reg.Get("s").Config.URL != unavailable.URL || n.reg.Get("s").Status != registry.StatusError {
		t.Fatal("unreachable route prevented coherent ACL revocation")
	}
	if _, err := n.reg.RawRequest(t.Context(), "s", "", "tools/call", map[string]any{"name": "echo"}, 1); err == nil {
		t.Fatal("new unavailable route fell back to old destination")
	}
	if _, err := view.reg.RawRequest(t.Context(), "s", "", "tools/call", map[string]any{"name": "echo"}, 1); err != nil {
		t.Fatalf("old in-flight generation unusable: %v", err)
	}
}

func TestAdmissionCountsReservationsAcrossRoutingGenerations(t *testing.T) {
	n := newTestNode(t, func(c *config.Config) {
		c.AdmissionMode = "enforce"
		c.AdmissionMaxInFlight = 1
		c.AdmissionCeilingMultiplier = 1
		c.SpreadStatelessCalls = true
	})
	old, next := newFakeDownstream(t), newFakeDownstream(t)
	document := generationDoc(old.srv.URL, allAccess())
	server := document.Servers["s"]
	server.Pods = []contracts.RoutePodEntry{{PodID: "old", URL: old.srv.URL, Status: "ready"}}
	document.Servers["s"] = server
	if err := n.applySnapshot(document); err != nil {
		t.Fatal(err)
	}
	view, release := n.pinGeneration()
	defer release()
	pod := view.selectPod("s")
	if pod != "old" {
		t.Fatalf("pod=%q", pod)
	}
	server.URL = next.srv.URL
	server.Pods = []contracts.RoutePodEntry{{PodID: "new", URL: next.srv.URL, Status: "ready"}}
	document.Servers["s"] = server
	if err := n.applySnapshot(document); err != nil {
		t.Fatal(err)
	}
	current, done := n.pinGeneration()
	defer done()
	verdict, err := current.Admit(t.Context(), "s", admission.KindTask)
	if err != nil || verdict.Allowed {
		t.Fatalf("old-generation reservation disappeared: %+v %v", verdict, err)
	}
	view.releasePod("s", pod)
	verdict, err = current.Admit(t.Context(), "s", admission.KindTask)
	if err != nil || !verdict.Allowed {
		t.Fatalf("old-generation release did not restore capacity: %+v %v", verdict, err)
	}
	verdict.Release()
}

func TestPinnedRequestRetainsAuthenticatorAndPublication(t *testing.T) {
	h := newJWKSHarness(t)
	n := newTestNode(t, h.configure)
	downstream := newFakeDownstream(t)
	doc := generationDoc(downstream.srv.URL, allAccess())
	doc.ClaimMapping.Username = "old_name"
	if err := n.applySnapshot(doc); err != nil {
		t.Fatal(err)
	}
	doc.Publications["p"] = testPublication(t, n, "s", "echo", "old-alias")
	if err := n.applySnapshot(doc); err != nil {
		t.Fatal(err)
	}
	token := h.token(t, map[string]any{"old_name": "old-user", "new_name": "new-user"})
	for _, request := range []struct{ path, body, old, next string }{
		{"/mcp/s", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"platform_get_current_user"}}`, "old-user", "new-user"},
		{"/mcp/publish/p", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, "old-alias", "new-alias"},
	} {
		t.Run(request.path, func(t *testing.T) {
			doc.ClaimMapping.Username = "old_name"
			doc.Publications["p"] = testPublication(t, n, "s", "echo", "old-alias")
			if err := n.applySnapshot(doc); err != nil {
				t.Fatal(err)
			}
			body := &gatedBody{Reader: strings.NewReader(request.body), entered: make(chan struct{}), release: make(chan struct{})}
			req := httptest.NewRequest(http.MethodPost, request.path, body)
			req.Header.Set("Authorization", "Bearer "+token)
			oldResponse := httptest.NewRecorder()
			done := make(chan struct{})
			go func() { n.handler().ServeHTTP(oldResponse, req); close(done) }()
			<-body.entered
			doc.ClaimMapping.Username = "new_name"
			doc.Publications["p"] = testPublication(t, n, "s", "echo", "new-alias")
			if err := n.applySnapshot(doc); err != nil {
				close(body.release)
				t.Fatal(err)
			}
			newResponse := doServe(t, n, http.MethodPost, request.path, request.body, http.Header{"Authorization": []string{"Bearer " + token}})
			close(body.release)
			<-done
			if !strings.Contains(oldResponse.Body.String(), request.old) || strings.Contains(oldResponse.Body.String(), request.next) {
				t.Fatalf("old authentication/publication crossed generations: %s", oldResponse.Body.String())
			}
			if !strings.Contains(newResponse.Body.String(), request.next) || strings.Contains(newResponse.Body.String(), request.old) {
				t.Fatalf("new authentication/publication not published: %s", newResponse.Body.String())
			}
		})
	}
}
