// Package control implements the Gateway control plane: snapshot building,
// publishing, and SSE streaming.
package control

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/mcp-platform/contracts"
)

// GatewayControl builds and publishes route snapshots for the data plane.
type GatewayControl struct {
	mu       sync.RWMutex
	revision atomic.Int64
	current  *contracts.GatewaySnapshot

	// Notifies SSE streamers when a new snapshot is available.
	// changed is closed and replaced on every publish, so every SSE connection
	// waiting on it wakes. A single-slot channel only wakes one of them: the others
	// would fall back to their 30s ping, which for a Gateway replica means routing
	// updates arriving half a minute late.
	changed chan struct{}

	// Persistent storage for revision continuity across restarts.
	store SnapshotStore
}

// SnapshotStore persists the latest snapshot for revision continuity.
type SnapshotStore interface {
	Load(ctx context.Context) (*contracts.GatewaySnapshot, error)
	Save(ctx context.Context, snap *contracts.GatewaySnapshot) error
}

// NewGatewayControl creates a control plane instance.
func NewGatewayControl(store SnapshotStore) *GatewayControl {
	gc := &GatewayControl{
		changed: make(chan struct{}),
		store:   store,
	}
	return gc
}

// Init loads the persisted snapshot to restore revision continuity.
func (gc *GatewayControl) Init(ctx context.Context) error {
	if gc.store == nil {
		return nil
	}
	snap, err := gc.store.Load(ctx)
	if err != nil {
		slog.Warn("failed to load persisted snapshot", "error", err)
		return nil // non-fatal
	}
	if snap != nil {
		gc.revision.Store(snap.Revision)
		gc.mu.Lock()
		gc.current = snap
		gc.mu.Unlock()
		slog.Info("restored gateway snapshot", "revision", snap.Revision)
	}
	return nil
}

// Current returns the latest published snapshot.
func (gc *GatewayControl) Current() *contracts.GatewaySnapshot {
	gc.mu.RLock()
	defer gc.mu.RUnlock()
	return gc.current
}

// SnapshotAndWatch returns the latest published snapshot together with the
// channel that the next publish closes, both taken under one lock.
//
// A consumer that reads the snapshot and only then asks for the channel can miss
// a publish that lands in between: the publish replaces the channel, so the one
// the consumer ends up waiting on is the fresh, unclosed one, and that revision
// is not delivered until the publish after it (or the consumer's keep-alive
// ping). Taking both here removes the window; the SSE handler is the only
// consumer, and every replica waits on its own read of the pair — the publish
// closes one channel per subscriber, so all of them wake.
func (gc *GatewayControl) SnapshotAndWatch() (*contracts.GatewaySnapshot, <-chan struct{}) {
	gc.mu.RLock()
	defer gc.mu.RUnlock()
	return gc.current, gc.changed
}

// Publish builds and publishes a new route snapshot.
func (gc *GatewayControl) Publish(ctx context.Context, doc *contracts.RoutesDocument) error {
	newRevision := gc.revision.Add(1)
	checksum := contracts.RoutesChecksum(doc)

	snap := &contracts.GatewaySnapshot{
		APIVersion:     contracts.GatewayControlAPIVersion,
		Kind:           contracts.GatewaySnapshotKind,
		Revision:       newRevision,
		Document:       *doc,
		ChecksumSHA256: checksum,
	}

	gc.mu.Lock()
	gc.current = snap
	gc.mu.Unlock()

	// Persist for revision continuity.
	if gc.store != nil {
		if err := gc.store.Save(ctx, snap); err != nil {
			slog.Error("failed to persist snapshot", "error", err, "revision", newRevision)
		}
	}

	// Notify every SSE streamer: closing the channel wakes all of them, and the
	// replacement gives the next publish a fresh one to close.
	gc.mu.Lock()
	close(gc.changed)
	gc.changed = make(chan struct{})
	gc.mu.Unlock()

	slog.Info("published gateway snapshot",
		"revision", newRevision,
		"servers", len(doc.Servers),
		"grants", len(doc.Grants),
	)
	return nil
}
