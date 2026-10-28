package local

import (
	"context"
	"testing"
	"time"

	localprocess "github.com/mcp-platform/manager/internal/hosting/local/process"
)

type stoppingSupervisor struct {
	*reconcileSupervisor
	stopped chan error
}

func (s *stoppingSupervisor) StopAll(ctx context.Context) error {
	s.stopped <- ctx.Err()
	return nil
}

func TestStopTimeoutStillCleansUpAndCanBeJoined(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	supervisor := &stoppingSupervisor{
		stopped: make(chan error, 1),
		reconcileSupervisor: &reconcileSupervisor{reconcile: func(context.Context, []localprocess.Source) ([]localprocess.Source, error) {
			close(entered)
			<-release
			return nil, nil
		}},
	}
	host := New(Options{Directory: t.TempDir(), Supervisor: supervisor})
	reconciled := make(chan struct{})
	go func() { defer close(reconciled); _, _ = host.Reconcile(context.Background()) }()
	<-entered
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	host.Stop(ctx)
	select {
	case err := <-supervisor.stopped:
		if err != nil {
			t.Errorf("cleanup inherited expired waiting context: %v", err)
		}
	case <-time.After(time.Second):
		t.Error("shutdown did not attempt to stop the children")
	}
	select {
	case <-host.stopDone:
		t.Error("shutdown completed before admitted reconcile ended")
	default:
	}
	close(release)
	<-reconciled
	joinCtx, joinCancel := context.WithTimeout(context.Background(), time.Second)
	defer joinCancel()
	host.Stop(joinCtx)
	select {
	case <-host.stopDone:
	default:
		t.Fatal("second Stop did not join existing cleanup")
	}
	select {
	case <-supervisor.stopped:
		t.Fatal("repeated Stop started another cleanup")
	default:
	}
}
