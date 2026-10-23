package gatewaycontrol

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

type failingSnapshotStore struct {
	snapshot *contracts.GatewaySnapshot
	loadErr  error
	saveErr  error
}

func (s *failingSnapshotStore) Load(context.Context) (*contracts.GatewaySnapshot, error) {
	return s.snapshot, s.loadErr
}

func TestLegacySnapshotRestoresRevision(t *testing.T) {
	document := testRoutesDocument(nil)
	store := &failingSnapshotStore{snapshot: &contracts.GatewaySnapshot{
		Revision: 7, Document: *document, ChecksumSHA256: contracts.RoutesChecksum(document),
	}}
	control := NewPublisher(store)
	if err := control.Init(context.Background()); err != nil {
		t.Fatalf("Init legacy snapshot: %v", err)
	}
	changed := testRoutesDocument(map[string]contracts.RouteServerEntry{
		"new": {DisplayName: "New", URL: "http://127.0.0.1:8080/mcp", Transport: "http", Expose: true},
	})
	if err := control.Publish(context.Background(), changed); err != nil {
		t.Fatalf("Publish after restore: %v", err)
	}
	if current := control.Current(); current == nil || current.Revision != 8 {
		t.Fatalf("revision after restore = %+v, want 8", current)
	}
}

func testRoutesDocument(servers map[string]contracts.RouteServerEntry) *contracts.RoutesDocument {
	if servers == nil {
		servers = map[string]contracts.RouteServerEntry{}
	}
	return &contracts.RoutesDocument{
		Version:      1,
		GeneratedAt:  time.Now().UTC().Format(time.RFC3339),
		Grants:       []contracts.AccessGrant{},
		Servers:      servers,
		Publications: map[string]contracts.RouteToolPublication{},
	}
}

func (s *failingSnapshotStore) Save(context.Context, *contracts.GatewaySnapshot) error {
	return s.saveErr
}

func TestSnapshotLoadFailureStopsInitialization(t *testing.T) {
	want := errors.New("snapshot database unavailable")
	control := NewPublisher(&failingSnapshotStore{loadErr: want})
	if err := control.Init(context.Background()); !errors.Is(err, want) {
		t.Fatalf("Init() error = %v, want %v", err, want)
	}
}

func TestFailedSnapshotSaveDoesNotPublish(t *testing.T) {
	want := errors.New("snapshot database unavailable")
	store := &failingSnapshotStore{saveErr: want}
	control := NewPublisher(store)
	_, changed := control.SnapshotAndWatch()
	if err := control.Publish(context.Background(), &contracts.RoutesDocument{Version: 1}); !errors.Is(err, want) {
		t.Fatalf("Publish() error = %v, want %v", err, want)
	}
	if current := control.Current(); current != nil {
		t.Fatalf("failed publish became current: %+v", current)
	}
	select {
	case <-changed:
		t.Fatal("failed publish woke snapshot subscribers")
	default:
	}

	store.saveErr = nil
	if err := control.Publish(context.Background(), &contracts.RoutesDocument{Version: 1}); err != nil {
		t.Fatalf("retry Publish(): %v", err)
	}
	if current := control.Current(); current == nil || current.Revision != 1 {
		t.Fatalf("retry revision = %+v, want 1", current)
	}
}

// TestPublishWakesEveryStreamer pins the snapshot notification as a broadcast.
//
// Each Gateway replica holds one SSE stream against this Manager, so a publish
// has to wake all of them. A single-slot channel only ever wakes one: the others
// keep waiting until their 30s ping, which means routing decisions reach most
// replicas half a minute late.
func TestPublishWakesEveryStreamer(t *testing.T) {
	control := NewPublisher(nil)

	const streamers = 3
	waiting := make([]<-chan struct{}, streamers)
	for index := range waiting {
		_, waiting[index] = control.SnapshotAndWatch()
	}

	if err := control.Publish(context.Background(), &contracts.RoutesDocument{Version: 1}); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	for index, changed := range waiting {
		select {
		case <-changed:
		case <-time.After(time.Second):
			t.Fatalf("streamer %d was not woken by the publish", index)
		}
	}

	// A streamer that re-subscribes (its loop re-reads the snapshot and takes the
	// channel again) is woken by the next publish, not by the previous one.
	_, next := control.SnapshotAndWatch()
	select {
	case <-next:
		t.Fatal("a fresh subscription must not report the previous publish")
	default:
	}
	if err := control.Publish(context.Background(), &contracts.RoutesDocument{Version: 2}); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	select {
	case <-next:
	case <-time.After(time.Second):
		t.Fatal("the second publish did not wake the new subscription")
	}
}

// TestSnapshotAndWatchDoesNotMissAPublish pins the fix for a publish that lands
// between reading the snapshot and taking the wake-up channel.
//
// The SSE handler used to read the current snapshot first and only then take the
// wake-up channel. A publish in between closed the channel the handler had not
// taken yet and installed a fresh one, so the handler waited on the new, unclosed
// channel and did not deliver that revision until the next publish or its 30s
// keep-alive ping. Reading both under one lock removes the window.
func TestSnapshotAndWatchDoesNotMissAPublish(t *testing.T) {
	control := NewPublisher(nil)

	if err := control.Publish(context.Background(), &contracts.RoutesDocument{Version: 1}); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	// The read the handler performs at the top of its loop.
	current, changed := control.SnapshotAndWatch()
	if current == nil || current.Revision != 1 {
		t.Fatalf("SnapshotAndWatch reported revision %v, want 1", current)
	}

	// The publish that used to slip into the gap between Current() and
	// Changed().
	if err := control.Publish(context.Background(), &contracts.RoutesDocument{Version: 2}); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	select {
	case <-changed:
	case <-time.After(time.Second):
		t.Fatal("the publish after SnapshotAndWatch did not wake the streamer")
	}

	next, _ := control.SnapshotAndWatch()
	if next == nil || next.Revision != 2 {
		t.Fatalf("SnapshotAndWatch reported revision %v, want 2", next)
	}
}

func TestUnchangedRoutesDoNotPublishAnotherRevision(t *testing.T) {
	control := NewPublisher(nil)
	document := &contracts.RoutesDocument{Version: 1}
	if err := control.Publish(context.Background(), document); err != nil {
		t.Fatal(err)
	}
	_, changed := control.SnapshotAndWatch()
	if err := control.Publish(context.Background(), &contracts.RoutesDocument{Version: 1, GeneratedAt: "later"}); err != nil {
		t.Fatal(err)
	}
	if current := control.Current(); current == nil || current.Revision != 1 {
		t.Fatalf("unchanged document advanced revision: %+v", current)
	}
	select {
	case <-changed:
		t.Fatal("unchanged document woke Gateway subscribers")
	default:
	}
}
