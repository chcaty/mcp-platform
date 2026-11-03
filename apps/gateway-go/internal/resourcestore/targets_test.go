package resourcestore

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

func TestMemoryRuntimeOwnersKeepIndependentTTL(t *testing.T) {
	now := time.Now()
	s := NewMemoryWith(MemoryOptions{Now: func() time.Time { return now }})
	entries := []contracts.LearnedResourceEntry{
		{Key: "key", ServerID: "server", TTLMS: 10000},
		{Key: "key", ServerID: "server", PodID: "a", TargetID: strings.Repeat("a", 43), TTLMS: 1000},
		{Key: "key", ServerID: "server", PodID: "b", TargetID: strings.Repeat("b", 43), TTLMS: 5000},
	}
	if err := s.Remember(t.Context(), entries); err != nil {
		t.Fatal(err)
	}
	owners, err := s.Targets(t.Context(), "key")
	if err != nil || len(owners) != 2 {
		t.Fatalf("owners=%v err=%v", owners, err)
	}
	now = now.Add(2 * time.Second)
	owners, err = s.Targets(t.Context(), "key")
	if err != nil || !reflect.DeepEqual(owners, []contracts.LearnedResourceOwner{entries[2].Owner()}) {
		t.Fatalf("runtime expiry lost: owners=%v err=%v", owners, err)
	}
	if err := s.Remember(t.Context(), entries[:1]); err != nil {
		t.Fatal(err)
	}
	now = now.Add(4 * time.Second)
	owners, err = s.Targets(t.Context(), "key")
	if err != nil || len(owners) != 0 {
		t.Fatalf("expired runtime fell back to legacy owner: %v %v", owners, err)
	}
}

func TestMemoryRuntimeOwnersShareTheCapacityBudget(t *testing.T) {
	s := NewMemoryWith(MemoryOptions{MaxEntries: 2})
	for _, entry := range []contracts.LearnedResourceEntry{
		{Key: "legacy", ServerID: "server", TTLMS: 10000},
		{Key: "generated", ServerID: "server", PodID: "a", TargetID: strings.Repeat("a", 43), TTLMS: 10000},
		{Key: "generated", ServerID: "server", PodID: "b", TargetID: strings.Repeat("b", 43), TTLMS: 10000},
	} {
		if err := s.Remember(t.Context(), []contracts.LearnedResourceEntry{entry}); err != nil {
			t.Fatal(err)
		}
	}
	legacy, _ := s.Targets(t.Context(), "legacy")
	runtime, _ := s.Targets(t.Context(), "generated")
	if len(legacy) != 0 || len(runtime) != 2 {
		t.Fatalf("shared bound not enforced: legacy=%v runtime=%v", legacy, runtime)
	}
}

func TestRemoteRuntimeOwnerRoundTrip(t *testing.T) {
	shared := NewMemory()
	manager := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var push contracts.LearnedResourcePush
			if err := json.NewDecoder(r.Body).Decode(&push); err != nil {
				t.Error(err)
				w.WriteHeader(400)
				return
			}
			_ = shared.Remember(r.Context(), push.Entries)
			w.WriteHeader(http.StatusAccepted)
			return
		}
		owners, _ := shared.Targets(r.Context(), r.URL.Query().Get("key"))
		_ = json.NewEncoder(w).Encode(contracts.LearnedResourceLookup{ServerIDs: contracts.LearnedResourceServerIDs(owners), Owners: contracts.MergeLearnedResourceOwners(owners)})
	}))
	t.Cleanup(manager.Close)
	first := NewLayered(NewMemory(), NewRemote(manager.URL, "control", time.Second))
	second := NewLayered(NewMemory(), NewRemote(manager.URL, "control", time.Second))
	entry := contracts.LearnedResourceEntry{Key: strings.Repeat("a", 64), ServerID: "server", PodID: "b", TargetID: strings.Repeat("b", 43), TTLMS: 5000}
	if err := first.Remember(t.Context(), []contracts.LearnedResourceEntry{entry}); err != nil {
		t.Fatal(err)
	}
	owners, err := second.Targets(t.Context(), entry.Key)
	if err != nil || !reflect.DeepEqual(owners, []contracts.LearnedResourceOwner{entry.Owner()}) {
		t.Fatalf("owners=%v err=%v", owners, err)
	}
}

func TestOlderManagerCannotDowngradeRuntimeOwnership(t *testing.T) {
	var pushes atomic.Int64
	manager := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			pushes.Add(1)
			w.WriteHeader(http.StatusAccepted)
			return
		}
		_, _ = w.Write([]byte(`{"serverIds":["server"]}`))
	}))
	t.Cleanup(manager.Close)
	local := NewMemory()
	store := NewLayered(local, NewRemote(manager.URL, "", time.Second))
	entry := contracts.LearnedResourceEntry{Key: strings.Repeat("a", 64), ServerID: "server", PodID: "b", TargetID: strings.Repeat("b", 43), TTLMS: 1000}
	if err := store.Remember(t.Context(), []contracts.LearnedResourceEntry{entry}); err != nil {
		t.Fatal(err)
	}
	owners, err := store.Targets(t.Context(), entry.Key)
	if err != nil || !reflect.DeepEqual(owners, []contracts.LearnedResourceOwner{entry.Owner()}) || pushes.Load() != 0 {
		t.Fatalf("ownership downgraded: owners=%v pushes=%d err=%v", owners, pushes.Load(), err)
	}
	if _, err := LookupTargets(context.Background(), local, entry.Key); err != nil {
		t.Fatal(err)
	}
}
