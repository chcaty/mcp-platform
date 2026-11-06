package registry

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/routetarget"
)

// --- P2C load balancing ---------------------------------------------------

func TestSelectPodSinglePod(t *testing.T) {
	t.Parallel()
	fake := newFakeMCP(t)
	r := New()
	if err := r.Reload(context.Background(), "srv", RouteConfig{
		Transport: "http", Enabled: true,
		Pods: []contracts.RoutePodEntry{{PodID: "only", URL: fake.srv.URL}},
	}); err != nil {
		t.Fatalf("Reload: %v", err)
	}

	for i := 0; i < 5; i++ {
		if got := r.SelectPod("srv"); got != "only" {
			t.Fatalf("SelectPod = %q, want only", got)
		}
	}
	if got := r.SelectPod("missing"); got != "" {
		t.Fatalf("SelectPod(unknown) = %q, want empty", got)
	}
}

// TestSelectPodBalancesTwoPods pins a deterministic P2C property: with two
// equally-loaded replicas and no releases, every pick goes to the replica with
// the strictly smaller in-flight count (ties broken by the random candidate),
// so the two counts can never differ by more than one — regardless of the
// (unseedable, math/rand/v2) RNG. This is the "P2C spreads bursts by
// construction" property in the package docs.
func TestSelectPodBalancesTwoPods(t *testing.T) {
	t.Parallel()
	fake := newFakeMCP(t)
	r := New()
	if err := r.Reload(context.Background(), "srv", RouteConfig{
		Transport: "http", Enabled: true,
		Pods: []contracts.RoutePodEntry{
			{PodID: "p1", URL: fake.srv.URL},
			{PodID: "p2", URL: fake.srv.URL},
		},
	}); err != nil {
		t.Fatalf("Reload: %v", err)
	}

	counts := map[string]int{}
	for i := 0; i < 200; i++ {
		got := r.SelectPod("srv")
		if got != "p1" && got != "p2" {
			t.Fatalf("SelectPod = %q", got)
		}
		counts[got]++
		diff := counts["p1"] - counts["p2"]
		if diff < -1 || diff > 1 {
			t.Fatalf("after pick %d: counts %v diverged (P2C must keep two replicas within 1)", i, counts)
		}
	}
}

// TestSelectPodAvoidsTheLoadedPod pins the core P2C property deterministically:
// a replica that is strictly the most loaded of the pair is never chosen
// (registry.go:513-520), so a saturated replica receives no new work until it
// drains. The load skew is constructed with ReleasePod, which decrements the
// atomic in-flight counter without clamping at zero (registry.go:537-539) —
// a quirk pinned here as the only exported lever for setting per-pod load.
func TestSelectPodAvoidsTheLoadedPod(t *testing.T) {
	t.Parallel()
	fake := newFakeMCP(t)
	r := New()
	if err := r.Reload(context.Background(), "srv", RouteConfig{
		Transport: "http", Enabled: true,
		Pods: []contracts.RoutePodEntry{
			{PodID: "hot", URL: fake.srv.URL},
			{PodID: "cold1", URL: fake.srv.URL},
			{PodID: "cold2", URL: fake.srv.URL},
		},
	}); err != nil {
		t.Fatalf("Reload: %v", err)
	}

	// Drive cold1/cold2 to in-flight -1000 while hot stays at 0. Because each
	// pick only increments the chosen pod's counter by one, hot remains the
	// strict maximum for the whole 300-pick run below and must never be
	// selected.
	const skew = 1000
	for i := 0; i < skew; i++ {
		r.ReleasePod("srv", "cold1")
		r.ReleasePod("srv", "cold2")
	}

	counts := map[string]int{}
	for i := 0; i < 300; i++ {
		counts[r.SelectPod("srv")]++
	}
	if counts["hot"] != 0 {
		t.Fatalf("P2C selected the strictly-most-loaded pod %d times: %v", counts["hot"], counts)
	}
	if counts["cold1"]+counts["cold2"] != 300 {
		t.Fatalf("all picks must go to the cold pods: %v", counts)
	}
}

// TestP2CDistributionSane is the roadmap priority-5 statistical check:
// with equally-loaded replicas a large burst must spread roughly evenly.
// math/rand/v2's global source cannot be seeded, so this uses generous bounds
// and is skipped under -short.
func TestP2CDistributionSane(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping statistical P2C distribution check in -short mode")
	}
	t.Parallel()
	fake := newFakeMCP(t)
	r := New()
	const pods = 4
	podIDs := make([]contracts.RoutePodEntry, 0, pods)
	for i := 0; i < pods; i++ {
		podIDs = append(podIDs, contracts.RoutePodEntry{PodID: fmt.Sprintf("p%d", i), URL: fake.srv.URL})
	}
	if err := r.Reload(context.Background(), "srv", RouteConfig{
		Transport: "http", Enabled: true, Pods: podIDs,
	}); err != nil {
		t.Fatalf("Reload: %v", err)
	}

	const picks = 4000
	counts := map[string]int{}
	for i := 0; i < picks; i++ {
		pod := r.SelectPod("srv")
		counts[pod]++
		r.ReleasePod("srv", pod) // keep the replicas equally loaded
	}

	mean := picks / pods
	for _, entry := range podIDs {
		got := counts[entry.PodID]
		// Generous ±40% band around the mean: P2C should do far better, but
		// the assertion must not flake.
		if got < mean*60/100 || got > mean*140/100 {
			t.Fatalf("pod %s got %d of %d picks, want within ±40%% of %d (all: %v)",
				entry.PodID, got, picks, mean, counts)
		}
	}
}

// TestSelectPodReleaseUnderConcurrentBurst hammers SelectPod/ReleasePod from
// many goroutines (run under -race) and checks the counter bookkeeping is
// sound: every call returns a known pod and the net in-flight count returns
// to zero after all releases.
func TestSelectPodReleaseUnderConcurrentBurst(t *testing.T) {
	t.Parallel()
	fake := newFakeMCP(t)
	r := New()
	podIDs := []contracts.RoutePodEntry{
		{PodID: "p1", URL: fake.srv.URL},
		{PodID: "p2", URL: fake.srv.URL},
		{PodID: "p3", URL: fake.srv.URL},
	}
	if err := r.Reload(context.Background(), "srv", RouteConfig{
		Transport: "http", Enabled: true, Pods: podIDs,
	}); err != nil {
		t.Fatalf("Reload: %v", err)
	}

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				pod := r.SelectPod("srv")
				if pod != "p1" && pod != "p2" && pod != "p3" {
					t.Errorf("SelectPod = %q", pod)
					return
				}
				r.ReleasePod("srv", pod)
			}
		}()
	}
	wg.Wait()

	r.mu.RLock()
	defer r.mu.RUnlock()
	entry := r.servers["srv"]
	for podID, conn := range entry.connections {
		if got := conn.inFlight.Load(); got != 0 {
			t.Fatalf("pod %s in-flight = %d after full release, want 0", podID, got)
		}
	}
}

func TestReleasePodNoOps(t *testing.T) {
	t.Parallel()
	fake := newFakeMCP(t)
	r := New()
	if err := r.Reload(context.Background(), "srv", RouteConfig{URL: fake.srv.URL, Transport: "http", Enabled: true}); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	// Unknown server / unknown pod must not panic.
	r.ReleasePod("missing", "pod")
	r.ReleasePod("srv", "unknown-pod")
}

// TestSelectPodWeighsSharedPodLoads pins the cross-replica term of the P2C load:
// the per-replica task counts read from the shared task store must count as much
// as this process's own in-flight reservations, so a replica a *sibling* Gateway
// loaded up receives no new work here.
//
// Deterministic without the RNG: a strictly heaviest replica is never chosen
// whether or not P2C draws it as a candidate (three candidates, two compared).
// Releasing each pick keeps the in-flight counters flat so the shared load
// stays the only difference for the whole run — if SelectPod stops adding
// sharedLoad, every replica ties and the hotspot gets picked almost immediately.
func TestSelectPodWeighsSharedPodLoads(t *testing.T) {
	t.Parallel()
	fake := newFakeMCP(t)
	r := New()
	if err := r.Reload(context.Background(), "srv", RouteConfig{
		Transport: "http", Enabled: true,
		Pods: []contracts.RoutePodEntry{
			{PodID: "hot", URL: fake.srv.URL},
			{PodID: "cold1", URL: fake.srv.URL},
			{PodID: "cold2", URL: fake.srv.URL},
		},
	}); err != nil {
		t.Fatalf("Reload: %v", err)
	}

	// What a sibling Gateway left behind: "hot" is working on 50 tasks.
	r.SetSharedPodLoads(map[routetarget.Replica]int{{ServerID: "srv", PodID: "hot"}: 50})

	counts := map[string]int{}
	for i := 0; i < 300; i++ {
		picked := r.SelectPod("srv")
		counts[picked]++
		r.ReleasePod("srv", picked)
	}
	if counts["hot"] != 0 {
		t.Fatalf("P2C selected the shared-load hotspot %d times: %v", counts["hot"], counts)
	}
	if counts["cold1"]+counts["cold2"] != 300 {
		t.Fatalf("all picks must go to the cold pods: %v", counts)
	}

	// The map is the whole set, not a delta: clearing it must release the
	// hotspot, or a replica that drained would look busy forever.
	r.SetSharedPodLoads(nil)
	released := false
	for i := 0; i < 300 && !released; i++ {
		picked := r.SelectPod("srv")
		r.ReleasePod("srv", picked)
		released = picked == "hot"
	}
	if !released {
		t.Fatal("after clearing the shared loads the hotspot must be selectable again")
	}
}

// TestRegistryConcurrentAccess mixes topology changes with request-path reads
// under -race.
