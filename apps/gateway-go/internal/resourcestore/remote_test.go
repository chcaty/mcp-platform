package resourcestore

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

func TestLearnedResourceRequestsRejectForeignRedirects(t *testing.T) {
	var calls atomic.Int32
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"serverIds":[]}`))
	}))
	defer foreign.Close()
	manager := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, foreign.URL, 307) }))
	defer manager.Close()
	remote := NewRemote(manager.URL, "private-manager-token", time.Second)
	if err := remote.Remember(context.Background(), []contracts.LearnedResourceEntry{{Key: "key", ServerID: "server"}}); err == nil {
		t.Error("push accepted a foreign redirect")
	}
	if _, err := remote.Targets(context.Background(), "key"); err == nil {
		t.Error("lookup accepted a foreign redirect")
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("foreign service received %d internal requests", got)
	}
}

func TestLearnedResourceLookupEscapesTheKey(t *testing.T) {
	const key = "tenant&resource=ui://app?version=2+3"
	manager := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("key") != key || len(r.URL.Query()) != 1 {
			t.Errorf("lookup key changed: %v", r.URL.Query())
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"serverIds":[]}`))
	}))
	defer manager.Close()
	if _, err := NewRemote(manager.URL, "", time.Second).Targets(context.Background(), key); err != nil {
		t.Fatal(err)
	}
}

// TestRemoteLearnedResourceStoreTalksToTheManager pins the mirror protocol: the
// Manager endpoint, the control credential, and the {serverIds} response shape.
func TestRemoteLearnedResourceStoreTalksToTheManager(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var sawPush, sawLookup http.Header
	var pushed contracts.LearnedResourcePush

	manager := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/learned-resources" {
			http.NotFound(w, r)
			return
		}
		switch r.Method {
		case http.MethodPost:
			sawPush = r.Header.Clone()
			_ = json.NewDecoder(r.Body).Decode(&pushed)
			w.WriteHeader(http.StatusAccepted)
		case http.MethodGet:
			sawLookup = r.Header.Clone()
			_ = json.NewEncoder(w).Encode(contracts.LearnedResourceLookup{ServerIDs: []string{"srv-1", "srv-2"}})
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(manager.Close)

	// A bare host:port address is normalized, exactly as the TypeScript store does.
	store := NewRemote(strings.TrimPrefix(manager.URL, "http://"), "control-token", 0)
	entries := []contracts.LearnedResourceEntry{{Key: strings.Repeat("ab", 32), ServerID: "srv-1", TTLMS: 60000}}
	if err := store.Remember(ctx, entries); err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if got := sawPush.Get("Authorization"); got != "Bearer control-token" {
		t.Fatalf("push Authorization = %q", got)
	}
	if len(pushed.Entries) != 1 || pushed.Entries[0].ServerID != "srv-1" {
		t.Fatalf("pushed = %+v", pushed)
	}

	owners, err := store.Targets(ctx, strings.Repeat("ab", 32))
	if err != nil {
		t.Fatalf("Targets: %v", err)
	}
	if len(owners) != 2 || owners[0] != (contracts.LearnedResourceOwner{ServerID: "srv-1"}) || owners[1] != (contracts.LearnedResourceOwner{ServerID: "srv-2"}) {
		t.Fatalf("owners = %v", owners)
	}
	if got := sawLookup.Get("Authorization"); got != "Bearer control-token" {
		t.Fatalf("lookup Authorization = %q", got)
	}

	// A non-2xx response is an error, so the layered store can degrade to local.
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(broken.Close)
	if err := NewRemote(broken.URL, "", 0).Remember(ctx, entries); err == nil {
		t.Fatal("a failing push must be reported so the caller can log and continue")
	}
	if _, err := NewRemote(broken.URL, "", 0).Targets(ctx, "key"); err == nil {
		t.Fatal("a failing lookup must be reported")
	}
}
