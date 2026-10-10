package control

import (
	"context"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

// TestPublishWakesEveryStreamer pins the snapshot notification as a broadcast.
//
// Each Gateway replica holds one SSE stream against this Manager, so a publish
// has to wake all of them. A single-slot channel only ever wakes one: the others
// keep waiting until their 30s ping, which means routing decisions reach most
// replicas half a minute late.
func TestPublishWakesEveryStreamer(t *testing.T) {
	control := NewGatewayControl(nil)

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
	if err := control.Publish(context.Background(), &contracts.RoutesDocument{Version: 1}); err != nil {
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
	control := NewGatewayControl(nil)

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
	if err := control.Publish(context.Background(), &contracts.RoutesDocument{Version: 1}); err != nil {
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
