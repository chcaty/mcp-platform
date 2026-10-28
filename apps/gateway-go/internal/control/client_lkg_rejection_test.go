package control

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

func TestRejectedLKGDoesNotAdvanceResumeRevision(t *testing.T) {
	mgr := newFakeManager(t)
	snapshot := snapshotFor(t, 1, "srv-1")
	mgr.publish(snapshot)
	path := filepath.Join(t.TempDir(), "lkg.json")
	data, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	c := newTestClient(t, mgr.srv.URL, path, 10*time.Millisecond)
	var calls atomic.Int32
	applied := make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := c.Start(ctx, func(doc *contracts.RoutesDocument) error {
		if calls.Add(1) == 1 {
			return errors.New("reject local snapshot")
		}
		select {
		case applied <- struct{}{}:
		default:
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-applied:
	case <-time.After(2 * time.Second):
		t.Fatal("rejected LKG revision was skipped when resuming from Manager")
	}
	requests := mgr.requestLog()
	if len(requests) == 0 || requests[0].Since != 0 {
		t.Fatalf("resume requests = %+v, want initial since=0", requests)
	}
}
