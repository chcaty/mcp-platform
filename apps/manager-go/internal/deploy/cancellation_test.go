package deploy

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/runtime"
)

type pendingDeployDriver struct {
	*dmFakeDriver
	entered chan struct{}
	release chan struct{}
}

func (d *pendingDeployDriver) Deploy(ctx context.Context, input runtime.DeployInput) (runtime.DeployResult, error) {
	close(d.entered)
	select {
	case <-ctx.Done():
		return runtime.DeployResult{}, ctx.Err()
	case <-d.release:
		return d.dmFakeDriver.Deploy(ctx, input)
	}
}

func TestCanceledOperationsDoNotWaitForAnActiveDeployment(t *testing.T) {
	for _, name := range []string{"deploy", "retry", "rollback", "remove", "forget"} {
		t.Run(name, func(t *testing.T) {
			driver := &pendingDeployDriver{
				dmFakeDriver: &dmFakeDriver{deployResult: runtime.DeployResult{ContainerID: "original", InternalURL: "http://runtime/mcp"}},
				entered:      make(chan struct{}), release: make(chan struct{}),
			}
			m := newDMTestManager(t, dmSingleEndpointCatalog(), driver)
			first := make(chan error, 1)
			go func() {
				_, err := m.Deploy(context.Background(), Request{RepoID: "repo", McpID: "weather", Tag: "original"})
				first <- err
			}()
			var once sync.Once
			release := func() { once.Do(func() { close(driver.release) }) }
			t.Cleanup(func() {
				release()
				if err := <-first; err != nil {
					t.Error(err)
				}
			})
			select {
			case <-driver.entered:
			case <-time.After(5 * time.Second):
				t.Fatal("initial deployment did not reach the runtime")
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			finished := make(chan error, 1)
			go func() {
				var err error
				switch name {
				case "deploy":
					_, err = m.Deploy(ctx, Request{RepoID: "repo", McpID: "weather", Tag: "canceled"})
				case "retry":
					_, err = m.Retry(ctx, "weather")
				case "rollback":
					_, err = m.Rollback(ctx, "weather")
				case "remove":
					_, err = m.Remove(ctx, "weather", false)
				case "forget":
					_, err = m.Forget(ctx, "weather", false)
				}
				finished <- err
			}()
			select {
			case err := <-finished:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("%s returned %v, want cancellation", name, err)
				}
			case <-time.After(200 * time.Millisecond):
				t.Error("canceled operation waited for an unrelated request's runtime call")
				release()
				<-finished
			}
		})
	}
}

func TestRestoreDesiredStatePreservesCancellation(t *testing.T) {
	driver := &dmFakeDriver{}
	m := newDMTestManager(t, dmSingleEndpointCatalog(), driver)
	if _, err := m.Deploy(t.Context(), Request{RepoID: "repo", McpID: "weather", Tag: "original"}); err != nil {
		t.Fatal(err)
	}
	// Block recovery at the same operation boundary as a deployment still
	// exiting when startup is asked to stop.
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- m.runExclusive(t.Context(), "weather", func() error { close(entered); <-release; return nil })
	}()
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(func() { unblock(); <-done })
	<-entered
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	finished := make(chan error, 1)
	go func() { finished <- m.RestoreDesiredState(ctx) }()
	select {
	case err := <-finished:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("restore returned %v, want deadline exceeded", err)
		}
	case <-time.After(200 * time.Millisecond):
		t.Error("recovery ignored its deadline while waiting for an instance")
		unblock()
		<-finished
	}
	stored, err := m.Get(t.Context(), "weather")
	if err != nil || stored == nil || stored.State != contracts.DeploymentHealthy {
		t.Fatalf("canceled recovery changed deployment: %+v, %v", stored, err)
	}
}

type canceledRecoveryDriver struct {
	*dmFakeDriver
	entered chan string
}

type interruptedDeployDriver struct {
	*dmFakeDriver
	cancel context.CancelFunc
}

func (d *interruptedDeployDriver) Deploy(ctx context.Context, input runtime.DeployInput) (runtime.DeployResult, error) {
	result, err := d.dmFakeDriver.Deploy(ctx, input)
	d.cancel()
	return result, err
}

func TestDeployRecordsRuntimeOutcomeAfterCallerCancellation(t *testing.T) {
	for _, state := range []contracts.DeploymentState{contracts.DeploymentHealthy, contracts.DeploymentError} {
		t.Run(string(state), func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			driver := &interruptedDeployDriver{dmFakeDriver: &dmFakeDriver{
				deployResult: runtime.DeployResult{ContainerID: "runtime", InternalURL: "http://runtime/mcp"},
			}, cancel: cancel}
			if state == contracts.DeploymentError {
				driver.deployErr = context.Canceled
			}
			m := newDMTestManager(t, dmSingleEndpointCatalog(), driver)
			_, _ = m.Deploy(ctx, Request{RepoID: "repo", McpID: "weather", Tag: "v1"})
			record := deploymentRecord(t, m)
			if record.State != state {
				t.Fatalf("stored state = %q, want %q", record.State, state)
			}
			if state == contracts.DeploymentHealthy && record.InternalURL != driver.deployResult.InternalURL {
				t.Fatalf("healthy runtime URL not saved: %+v", record)
			}
		})
	}
}

func (d *canceledRecoveryDriver) Deploy(ctx context.Context, input runtime.DeployInput) (runtime.DeployResult, error) {
	d.entered <- input.ID
	<-ctx.Done()
	return runtime.DeployResult{}, ctx.Err()
}

func TestRestoreBoundsRuntimeFanoutAndStopsQueuedWork(t *testing.T) {
	driver := &canceledRecoveryDriver{dmFakeDriver: &dmFakeDriver{}, entered: make(chan string, 5)}
	m := newDMTestManager(t, dmSingleEndpointCatalog(), driver)
	if _, err := m.store.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := m.store.Mutate(t.Context(), func(document *Document) error {
		for _, id := range []string{"a", "b", "c", "d", "e"} {
			document.Deployments[id] = contracts.Deployment{ID: id, State: contracts.DeploymentStarting, Image: "image:" + id,
				RepoID: "repo", McpID: "weather", Runtime: &contracts.McpRuntimeSpec{Port: 8000, McpPath: "/mcp"}}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- m.RestoreDesiredState(ctx) }()
	for range 4 {
		select {
		case <-driver.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("four runtime recoveries did not start")
		}
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("restore returned %v, want cancellation", err)
		}
	case <-time.After(time.Second):
		t.Fatal("recovery did not join canceled runtime calls")
	}
	if len(driver.entered) != 0 {
		t.Fatal("queued deployment reached the runtime after cancellation")
	}
}
