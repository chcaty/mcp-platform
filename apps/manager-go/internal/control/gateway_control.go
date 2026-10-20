// Package control implements the Gateway control plane: snapshot building,
// publishing, and SSE streaming.
package control

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"github.com/mcp-platform/contracts"
)

// GatewayControl builds and publishes route snapshots for the data plane.
type GatewayControl struct {
	mu       sync.RWMutex
	revision int64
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
		return fmt.Errorf("load persisted gateway snapshot: %w", err)
	}
	if snap != nil {
		validate := contracts.ValidateReceivedSnapshot
		if snap.APIVersion == "" && snap.Kind == "" {
			validate = contracts.ValidateLegacySnapshot
		}
		if err := validate(snap); err != nil {
			return fmt.Errorf("validate persisted gateway snapshot: %w", err)
		}
		gc.mu.Lock()
		gc.revision = snap.Revision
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
	gc.mu.Lock()
	defer gc.mu.Unlock()
	// generatedAt describes a publish, not a route change. Compare the rest of
	// the document before allocating a revision or waking Gateway subscribers.
	if gc.current != nil && gc.current.APIVersion == contracts.GatewayControlAPIVersion &&
		gc.current.Kind == contracts.GatewaySnapshotKind && sameRoutes(gc.current.Document, *doc) {
		return nil
	}
	newRevision := gc.revision + 1
	checksum := contracts.RoutesChecksum(doc)

	snap := &contracts.GatewaySnapshot{
		APIVersion:     contracts.GatewayControlAPIVersion,
		Kind:           contracts.GatewaySnapshotKind,
		Revision:       newRevision,
		Document:       *doc,
		ChecksumSHA256: checksum,
	}

	// Persist before exposing the revision to Gateway subscribers. A failed write
	// must leave the current snapshot and revision unchanged so retry is safe.
	if gc.store != nil {
		if err := gc.store.Save(ctx, snap); err != nil {
			return fmt.Errorf("persist gateway snapshot revision %d: %w", newRevision, err)
		}
	}
	gc.revision = newRevision
	gc.current = snap

	// Notify every SSE streamer: closing the channel wakes all of them, and the
	// replacement gives the next publish a fresh one to close.
	close(gc.changed)
	gc.changed = make(chan struct{})

	slog.Info("published gateway snapshot",
		"revision", newRevision,
		"servers", len(doc.Servers),
		"grants", len(doc.Grants),
	)
	return nil
}

func sameRoutes(previous, incoming contracts.RoutesDocument) bool {
	previous.GeneratedAt = ""
	incoming.GeneratedAt = ""
	return contracts.RoutesChecksum(&previous) == contracts.RoutesChecksum(&incoming)
}
