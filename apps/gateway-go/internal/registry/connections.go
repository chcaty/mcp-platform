package registry

import (
	"math/rand/v2"
	"net/http"

	"github.com/mcp-platform/gateway/internal/routetarget"
)

// ClientFor returns the HTTP client for a specific pod. RLock only.
func (r *Registry) ClientFor(serverID, podID string) *http.Client {
	r.mu.RLock()
	defer r.mu.RUnlock()
	entry, ok := r.servers[serverID]
	if !ok {
		return nil
	}
	conn := entry.connectionFor(podID)
	if conn == nil {
		return nil
	}
	return conn.client
}

// RoutablePods returns pods that can receive new work. RLock only.
func (r *Registry) RoutablePods(serverID string) []PodConnection {
	r.mu.RLock()
	defer r.mu.RUnlock()
	entry, ok := r.servers[serverID]
	if !ok {
		return nil
	}
	var result []PodConnection
	for _, conn := range entry.connections {
		if conn.podID == "" {
			continue
		}
		if entry.connectionStatus(conn).Routable() {
			result = append(result, PodConnection{
				PodID:  conn.podID,
				URL:    conn.url,
				Status: entry.connectionStatus(conn),
			})
		}
	}
	return result
}

// SelectPod picks a replica using Power of Two Choices (P2C).
//
// P2C selects two random pods and returns the one with fewer in-flight
// requests. This naturally spreads bursts without the pendingSelections
// compensation mechanism the Node.js Gateway needed. With N pods, P2C
// achieves near-optimal load distribution with O(1) overhead per call,
// regardless of how stale the load view is.
//
// The load compared is "in-flight reservations made by this process" plus
// "tasks known to be running on that replica in the shared task store"
// (set by SetSharedPodLoads). The first term alone is a *partial* view, which
// P2C does not correct for: a sibling Gateway's placements are invisible to it.
//
// The in-flight counter is updated atomically, so no lock is needed on
// the request path beyond the initial RLock to read the pod list.
func (r *Registry) SelectPod(serverID string) string {
	r.mu.RLock()
	entry, ok := r.servers[serverID]
	if !ok {
		r.mu.RUnlock()
		return ""
	}

	// Collect routable *replicas*. A route that publishes no pods is served
	// through one Service URL whose connection is named "": it has no replica to
	// choose between, so selecting returns "" and must not reserve a slot —
	// reserving one would inflate the load view of the default connection with a
	// reservation nobody ever releases.
	var pods []*podConn
	for _, conn := range entry.connections {
		if conn.podID == "" {
			continue
		}
		if entry.connectionStatus(conn).Routable() {
			pods = append(pods, conn)
		}
	}
	r.mu.RUnlock()

	if len(pods) == 0 {
		return ""
	}
	if len(pods) == 1 {
		pods[0].inFlight.Add(1)
		return pods[0].podID
	}

	// P2C: pick two at random, choose the less loaded.
	i := rand.IntN(len(pods))
	j := rand.IntN(len(pods) - 1)
	if j >= i {
		j++
	}

	a, b := pods[i], pods[j]
	loadA := a.inFlight.Load() + a.sharedLoad.Load()
	loadB := b.inFlight.Load() + b.sharedLoad.Load()

	chosen := a
	if loadB < loadA {
		chosen = b
	}

	chosen.inFlight.Add(1)
	return chosen.podID
}

// SetSharedPodLoads replaces the cluster-wide per-replica task counts that P2C
// adds to its own in-flight reservations.
//
// The caller must pass the *complete* current set, not a delta: a replica absent
// from the map is reset to zero, which is the correct answer once it has drained
// or scaled away. A partial update would leave a departed replica looking busy
// forever. A pod ID is scoped to the route publishing it.
func (r *Registry) SetSharedPodLoads(counts map[routetarget.Replica]int) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for serverID, entry := range r.servers {
		for podID, conn := range entry.connections {
			conn.sharedLoad.Store(int64(counts[routetarget.Replica{ServerID: serverID, PodID: podID}]))
		}
	}
}

// ReleasePod decrements the in-flight counter for a pod after a call completes.
func (r *Registry) ReleasePod(serverID, podID string) {
	r.mu.RLock()
	entry, ok := r.servers[serverID]
	if !ok {
		r.mu.RUnlock()
		return
	}
	conn := entry.connectionFor(podID)
	r.mu.RUnlock()

	if ok && conn != nil {
		conn.inFlight.Add(-1)
	}
}

// connectionFor resolves the connection a request should use.
//
// `podID` empty means "no replica pinned": the single-URL connection is used
// when it exists, otherwise the first reachable replica. That distinction is
// load-bearing for a pod-publishing server — the previous lookup asked for a
// connection literally named "" and then failed, so every unpinned request to a
// multi-replica server errored with "no connection".
//
// A non-empty podID is exact on purpose: a request addressed to a replica that
// has left must fail rather than be retried somewhere that never held its state
// (mirrors connectionFor in the removed apps/gateway/src/registry.ts).
func (e *serverEntry) connectionFor(podID string) *podConn {
	if podID != "" {
		return e.connections[podID]
	}
	if conn := e.connections[""]; conn != nil {
		return conn
	}
	for _, podID := range e.order {
		if conn := e.connections[podID]; conn != nil && conn.status.Alive() {
			return conn
		}
	}
	// No recorded order (an entry built by a test): fall back to any reachable
	// connection rather than failing every request.
	for _, conn := range e.connections {
		if conn.status.Alive() {
			return conn
		}
	}
	return nil
}

// HasRoutableReplicas reports whether a route publishes at least one replica that
// may receive new work.
//
// The single-URL connection is deliberately not a replica: spreading a call
// across "one Service URL" has no effect, and the Node Gateway likewise spreads
// only when `entry.pods` is non-empty.
func (e *serverEntry) HasRoutableReplicas() bool {
	for _, conn := range e.connections {
		if conn.podID == "" {
			continue
		}
		if e.connectionStatus(conn).Routable() {
			return true
		}
	}
	return false
}

// HasRoutableReplicas reports whether a server publishes any selectable replica.
func (r *Registry) HasRoutableReplicas(serverID string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	entry, ok := r.servers[serverID]
	return ok && entry.HasRoutableReplicas()
}

// InFlightForServer reports every reserved slot of one server, replicas and the
// single-URL connection alike.
//
// It is the "work already accepted but not yet finished" signal admission needs:
// a reservation is taken when a replica is chosen and returned when the call
// ends, so the sum is the node's live load for that server.
func (r *Registry) InFlightForServer(serverID string) int {
	r.mu.RLock()
	entry, ok := r.servers[serverID]
	if !ok {
		r.mu.RUnlock()
		return 0
	}
	total := 0
	for _, conn := range entry.connections {
		total += int(conn.inFlight.Load())
	}
	r.mu.RUnlock()
	return total
}

// AutoscalingTarget returns the server's published target active tasks per
// replica, or nil when it declares none.
func (r *Registry) AutoscalingTarget(serverID string) *float64 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	entry, ok := r.servers[serverID]
	if !ok || entry.snapshot.Autoscaling == nil {
		return nil
	}
	return entry.snapshot.Autoscaling.TargetActiveTasksPerReplica
}

// Connected reports whether the server has at least one usable connection.
func (r *Registry) Connected(serverID string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	entry, ok := r.servers[serverID]
	if !ok {
		return false
	}
	for _, conn := range entry.connections {
		if entry.connectionStatus(conn).Routable() {
			return true
		}
	}
	return false
}

// InFlightFor reports the reserved-slot count of one replica, for tests that
// need to prove a reservation was returned.
func (r *Registry) InFlightFor(podID string) int64 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, entry := range r.servers {
		if conn, ok := entry.connections[podID]; ok {
			return conn.inFlight.Load()
		}
	}
	return 0
}
