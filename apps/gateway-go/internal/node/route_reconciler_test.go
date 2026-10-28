package node

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"testing/synctest"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/registry"
)

type topologyFixture struct {
	servers map[string]registry.ServerSnapshot
	routes  map[string]registry.RouteConfig
	err     error
	ctx     context.Context
}

func (f *topologyFixture) Get(id string) *registry.ServerSnapshot {
	s, ok := f.servers[id]
	if !ok {
		return nil
	}
	return &s
}
func (f *topologyFixture) List() []registry.ServerSnapshot {
	var result []registry.ServerSnapshot
	for _, s := range f.servers {
		result = append(result, s)
	}
	return result
}
func (f *topologyFixture) Remove(id string) { delete(f.servers, id) }
func (f *topologyFixture) Reload(ctx context.Context, id string, route registry.RouteConfig) error {
	f.ctx = ctx
	f.routes[id] = route
	if f.err != nil {
		return f.err
	}
	pods := make([]registry.PodConnection, 0, len(route.Pods))
	for _, pod := range route.Pods {
		pods = append(pods, registry.PodConnection{
			PodID:  pod.PodID,
			URL:    pod.URL,
			Status: registry.ConnectionStatus(pod.Status),
		})
	}
	f.servers[id] = registry.ServerSnapshot{ID: id, Config: route, Pods: pods}
	return nil
}

type departedTasksFixture struct {
	pods []string
	ctx  context.Context
}

func (f *departedTasksFixture) FailTasksOnPods(ctx context.Context, pods []string, _ string) (int, error) {
	f.ctx = ctx
	f.pods = append(f.pods, pods...)
	return len(pods), nil
}

func TestRouteReconcilerUpdatesTopologyAndTasks(t *testing.T) {
	for _, tc := range []struct {
		name         string
		reloadErr    error
		wantDeparted []string
	}{
		{name: "successful reload", wantDeparted: []string{"departed"}},
		{name: "failed reload retains previous replicas", reloadErr: errors.New("unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			type callerKey struct{}
			ctx, cancel := context.WithCancel(context.WithValue(t.Context(), callerKey{}, "caller"))
			defer cancel()
			reg := &topologyFixture{servers: map[string]registry.ServerSnapshot{
				"active":  {ID: "active", Pods: []registry.PodConnection{{PodID: "departed"}, {PodID: "draining", Status: "draining"}}},
				"removed": {ID: "removed"},
			}, routes: make(map[string]registry.RouteConfig), err: tc.reloadErr}
			tasks := &departedTasksFixture{}
			var missing []string
			reconciler := routeReconciler{registry: reg, tasks: tasks, onMissing: func(id string) { missing = append(missing, id) }}
			entry := contracts.RouteServerEntry{DisplayName: "Active", URL: "http://active/mcp", Transport: "http", Expose: true,
				Headers: map[string]string{"X-Test": "value"}, CapabilityRevision: "revision",
				Pods: []contracts.RoutePodEntry{{PodID: "draining", Status: "draining"}, {PodID: "new", Status: "ready"}}}
			err := reconciler.reconcile(ctx, map[string]contracts.RouteServerEntry{"active": entry})
			if (err != nil) != (tc.reloadErr != nil) {
				t.Fatalf("reconcile returned %v, reload error = %v", err, tc.reloadErr)
			}
			if reg.Get("removed") != nil || !reflect.DeepEqual(missing, []string{"removed"}) {
				t.Fatalf("removed route or notification incorrect: %v", missing)
			}
			if !reflect.DeepEqual(tasks.pods, tc.wantDeparted) {
				t.Fatalf("departed pods = %v, want %v", tasks.pods, tc.wantDeparted)
			}
			got := reg.routes["active"]
			want := registry.RouteConfig{
				DisplayName:        entry.DisplayName,
				URL:                entry.URL,
				Transport:          entry.Transport,
				Expose:             entry.Expose,
				Enabled:            true,
				CapabilityRevision: entry.CapabilityRevision,
				Headers:            entry.Headers,
				Pods:               entry.Pods,
				Authentication:     entry.Authentication,
				Autoscaling:        entry.Autoscaling,
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("route = %+v, want %+v", got, want)
			}
			if reg.ctx.Value(callerKey{}) != "caller" || (len(tc.wantDeparted) > 0 && tasks.ctx.Value(callerKey{}) != "caller") {
				t.Fatal("reconciliation did not propagate the caller context")
			}
		})
	}
}

type blockedRoutes struct {
	entered chan string
	exited  chan string
}

func (r *blockedRoutes) Get(string) *registry.ServerSnapshot { return nil }
func (r *blockedRoutes) List() []registry.ServerSnapshot     { return nil }
func (r *blockedRoutes) Remove(string)                       {}
func (r *blockedRoutes) Reload(ctx context.Context, id string, _ registry.RouteConfig) error {
	r.entered <- id
	<-ctx.Done()
	r.exited <- id
	return ctx.Err()
}

func TestRouteReconcilerBoundsConnectionsAndJoinsCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := &blockedRoutes{entered: make(chan string, 3), exited: make(chan string, 3)}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			done <- (routeReconciler{registry: reg, concurrency: 2}).reconcile(ctx, map[string]contracts.RouteServerEntry{
				"one": {}, "two": {}, "three": {},
			})
		}()
		synctest.Wait()
		if got := len(reg.entered); got != 2 {
			t.Fatalf("concurrent connection attempts = %d, want 2", got)
		}
		<-reg.entered
		<-reg.entered
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("reconcile returned %v, want canceled", err)
		}
		if len(reg.entered) != 0 || len(reg.exited) != 2 {
			t.Fatalf("queued work started or active work not joined: entered=%d, exited=%d", len(reg.entered), len(reg.exited))
		}
	})
}

func TestRouteReconcilerWithoutTaskStore(t *testing.T) {
	reg := &topologyFixture{servers: map[string]registry.ServerSnapshot{"old": {ID: "old"}}, routes: make(map[string]registry.RouteConfig)}
	routeReconciler{registry: reg}.reconcile(context.Background(), nil)
	if len(reg.servers) != 0 {
		t.Fatal("empty snapshot retained a route")
	}
}

func TestRouteReconcilerRediscoversRestartedChildAtSameURL(t *testing.T) {
	for _, revision := range []string{"first-child", "second-child"} {
		t.Run(revision, func(t *testing.T) {
			entry := contracts.RouteServerEntry{URL: "http://127.0.0.1:9000/mcp", Transport: "http", Expose: true, CapabilityRevision: revision}
			reg := &topologyFixture{
				servers: map[string]registry.ServerSnapshot{"local": {
					ID: "local", Status: registry.StatusConnected,
					Config: registry.RouteConfig{URL: entry.URL, Transport: entry.Transport, Expose: true, Enabled: true, CapabilityRevision: "first-child"},
				}},
				routes: make(map[string]registry.RouteConfig),
			}
			routeReconciler{registry: reg}.reconcile(t.Context(), map[string]contracts.RouteServerEntry{"local": entry})
			_, reloaded := reg.routes["local"]
			if reloaded != (revision == "second-child") {
				t.Fatalf("capability revision %q: reloaded = %v", revision, reloaded)
			}
		})
	}
}
