package local

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	localprocess "github.com/mcp-platform/manager/internal/hosting/local/process"
	mcpsource "github.com/mcp-platform/manager/internal/source"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
)

func TestRuntimeConfigCommitReloadsWithoutSourceChange(t *testing.T) {
	h := newRecoveryHarness(t)
	store := localprocess.NewConfigStore(docstore.NewFile(filepath.Join(t.TempDir(), "overrides.json"), localprocess.DefaultConfig, localprocess.NormalizeConfig))
	if err := store.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	h.host.overrides = store
	h.writeService(t, "alpha", "alpha", "first")
	h.writeService(t, "beta", "beta", "first")
	h.reconcile(t)
	alpha, beta := h.route(t, "alpha"), h.route(t, "beta")
	synced := make(chan struct{}, 16)
	h.host.onSynced = func(map[string]mcpsource.LocalService, map[string]contracts.McpServerConfig) {
		select {
		case synced <- struct{}{}:
		default:
		}
	}
	watcher := h.host.StartReconcileLoop(t.Context())
	if watcher == nil {
		t.Fatal("watcher did not start")
	}
	select {
	case <-synced:
	case <-time.After(10 * time.Second):
		t.Fatal("initial reconcile did not reach publication")
	}
	requestCtx, requestCancel := context.WithCancel(t.Context())
	if err := store.Set(requestCtx, "alpha", contracts.DeploymentEnvOverrides{"RECOVERY_VERSION": {Kind: "literal", Value: "updated"}}); err != nil {
		requestCancel()
		t.Fatal(err)
	}
	requestCancel()
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	for h.host.Routes()["alpha"].CapabilityRevision == alpha.CapabilityRevision {
		select {
		case <-synced:
		case <-deadline.C:
			t.Fatal("committed override was not applied without a source edit")
		}
	}
	if h.host.Routes()["beta"].CapabilityRevision != beta.CapabilityRevision {
		t.Fatal("updating alpha restarted beta")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	h.host.Stop(ctx)
	select {
	case <-h.host.loopDone:
	default:
		t.Fatal("Stop returned before config worker cleanup")
	}
	// A late store write is still valid storage work, but must not revive children.
	if err := store.Set(t.Context(), "alpha", nil); err != nil {
		t.Fatal(err)
	}
	state, err := h.provider.Status(t.Context(), "alpha")
	if err != nil || state != contracts.DeploymentStopped {
		t.Fatalf("late commit revived child: %s %v", state, err)
	}
}

func TestRuntimeConfigApplicationRetriesPublicationWithoutAnotherEdit(t *testing.T) {
	root := t.TempDir()
	writeHostedSource(t, root, "alpha")
	store := localprocess.NewConfigStore(docstore.NewFile(filepath.Join(t.TempDir(), "overrides.json"), localprocess.DefaultConfig, localprocess.NormalizeConfig))
	if err := store.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	initial, failed, recovered := make(chan struct{}, 1), make(chan struct{}, 1), make(chan struct{}, 1)
	var block atomic.Bool
	var updated atomic.Bool
	supervisor := &reconcileSupervisor{reconcile: func(_ context.Context, sources []localprocess.Source) ([]localprocess.Source, error) {
		updated.Store(sources[0].Spec.Env["MODE"] == "new")
		sources[0].URL = "http://127.0.0.1:9000/mcp"
		return sources, nil
	}}
	host := New(Options{Directory: root, Supervisor: supervisor, Overrides: store, Publish: func(context.Context) error {
		if block.Load() {
			select {
			case failed <- struct{}{}:
			default:
			}
			return errors.New("Gateway unavailable")
		}
		if updated.Load() {
			select {
			case recovered <- struct{}{}:
			default:
			}
		} else {
			select {
			case initial <- struct{}{}:
			default:
			}
		}
		return nil
	}})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		host.Stop(ctx)
	})
	if host.StartReconcileLoop(t.Context()) == nil {
		t.Fatal("watcher did not start")
	}
	select {
	case <-initial:
	case <-time.After(5 * time.Second):
		t.Fatal("initial publication missing")
	}
	block.Store(true)
	if err := store.Set(t.Context(), "alpha", contracts.DeploymentEnvOverrides{"MODE": {Kind: "literal", Value: "new"}}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-failed:
	case <-time.After(5 * time.Second):
		t.Fatal("saved config did not request publication")
	}
	block.Store(false)
	select {
	case <-recovered:
	case <-time.After(5 * time.Second):
		t.Fatal("failed application was not retried without another edit")
	}
}
