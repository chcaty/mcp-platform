package control

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/mcp-platform/contracts"
)

// Init loads persisted state and registers the configured servers. A failed
// state load must abort startup: publishing routes from empty state could revoke
// access or hide healthy services while the Manager still appears ready.
func (p *ControlPlane) Init(ctx context.Context) error {
	if p.options.Builds != nil {
		p.options.Builds.PauseWork()
	}
	if p.options.Pipelines != nil {
		p.options.Pipelines.PauseWork()
		p.options.Pipelines.SetOnSettled(p.HandlePipelineSettled)
	}
	if p.options.Config != nil {
		if _, err := p.options.Config.Load(ctx); err != nil {
			return fmt.Errorf("load platform config: %w", err)
		}
	}
	steps := []struct {
		name string
		run  func(context.Context) error
	}{
		{"publications", func(ctx context.Context) error {
			if p.options.Publications == nil {
				return nil
			}
			return p.options.Publications.Load(ctx)
		}},
		{"service catalog", func(ctx context.Context) error {
			if p.options.ServiceCatalog == nil {
				return nil
			}
			return p.options.ServiceCatalog.Load(ctx)
		}},
		{"local runtime config", func(ctx context.Context) error {
			if p.options.LocalRuntime == nil {
				return nil
			}
			return p.options.LocalRuntime.Load(ctx)
		}},
		{"repositories", func(ctx context.Context) error {
			if p.options.Catalog == nil {
				return nil
			}
			return p.options.Catalog.Load(ctx)
		}},
		{"gateway snapshot", func(ctx context.Context) error {
			if p.options.Gateway == nil {
				return nil
			}
			return p.options.Gateway.Init(ctx)
		}},
	}
	for _, step := range steps {
		if err := step.run(ctx); err != nil {
			return fmt.Errorf("load %s: %w", step.name, err)
		}
	}

	if p.options.Gateway != nil {
		if snapshot := p.options.Gateway.Current(); snapshot != nil {
			p.mu.Lock()
			p.revision = snapshot.Revision
			p.mu.Unlock()
		}
	}
	if p.options.Deployments != nil {
		if err := p.options.Deployments.PrepareRecovery(ctx); err != nil {
			return fmt.Errorf("prepare deployment recovery: %w", err)
		}
		// PrepareRecovery only marks interrupted records; the desired state is
		// restored by retrying each of them. Without this pass a restart leaves
		// every deployment marked "starting" and the instances are never
		// recreated (mirrors the startup retry loop in the removed apps/manager/src/main.ts).
		if err := p.options.Deployments.RestoreDesiredState(ctx); err != nil {
			slog.Warn("deployment restore did not complete", "error", err)
		}
	}
	if p.options.Pipelines != nil {
		if err := p.options.Pipelines.PrepareRecovery(ctx); err != nil {
			return fmt.Errorf("prepare pipeline recovery: %w", err)
		}
	}
	// Parent recovery closes abandoned child builds before build recovery can
	// dispatch them. Both queues remain paused until routing is initialized.
	if p.options.Builds != nil {
		if err := p.options.Builds.PrepareRecovery(ctx); err != nil {
			return fmt.Errorf("prepare build recovery: %w", err)
		}
	}
	if p.options.Registry != nil {
		config := p.currentConfig()
		if config != nil {
			if err := p.options.Registry.Load(ctx, config); err != nil {
				return err
			}
		}
	}
	p.registerDeploymentRoutes(ctx)
	if err := p.publishRoutesWithoutWaiting(ctx); err != nil {
		return err
	}
	if p.options.Builds != nil {
		if err := p.options.Builds.StartWork(ctx); err != nil {
			return fmt.Errorf("start build dispatch: %w", err)
		}
	}
	if p.options.Pipelines != nil {
		if err := p.options.Pipelines.StartWork(ctx); err != nil {
			p.StopWork()
			return fmt.Errorf("start pipeline dispatch: %w", err)
		}
	}
	return nil
}

// registerDeploymentRoutes re-registers every healthy deployment's gateway
// servers.
//
// A deployment's registration is written by the deployment API handlers, so a
// restart used to leave a healthy instance serving traffic — publishRoutes
// merges DeploymentRoutes into the published snapshot on its own — while missing
// from the route registry that backs GET /api/servers, which is the Console's
// server list. Startup recovery is not an API call, so the registration has to be
// replayed here, after the registry has loaded the operator-configured routes it
// must not disturb.
//
// It only adds. Dropping routes stays with the deployment API: removing every
// id that no deployment currently claims could take out an operator-configured
// route for a deployment that was deleted while the Manager was down.
func (p *ControlPlane) registerDeploymentRoutes(ctx context.Context) {
	if p.options.Deployments == nil || p.options.Registry == nil {
		return
	}
	deployments, err := p.options.Deployments.List(ctx)
	if err != nil {
		slog.Warn("listing deployments for route registration failed", "error", err)
		return
	}
	for _, deployment := range deployments {
		if deployment.State != contracts.DeploymentHealthy || deployment.InternalURL == "" {
			continue
		}
		for _, item := range DeploymentServerConfigs(&deployment) {
			// A deployment that cannot be reached still has to be registered:
			// the registry records it as unreachable, and the Console reports
			// which instance is down instead of the server vanishing.
			if _, err := p.options.Registry.Reload(ctx, item.ID, item.Config); err != nil {
				slog.Warn("re-registering a deployed server failed", "server", item.ID, "error", err)
			}
		}
	}
}

// StopWork signals both queues before waiting for either one. Parent and child
// handlers may depend on each other while exiting.
func (p *ControlPlane) StopWork() {
	if p.options.Pipelines != nil {
		p.options.Pipelines.StopWork()
	}
	if p.options.Builds != nil {
		p.options.Builds.StopWork()
	}
}

// Close releases connections only after workers have finished using them.
func (p *ControlPlane) Close(ctx context.Context) error {
	p.StopWork()
	var failures []error
	if p.options.Pipelines != nil {
		failures = append(failures, p.options.Pipelines.WaitWork(ctx))
	}
	if p.options.Builds != nil {
		failures = append(failures, p.options.Builds.WaitWork(ctx))
	}
	if err := errors.Join(failures...); err != nil {
		return err
	}
	if p.options.Registry != nil {
		if err := p.options.Registry.CloseAll(ctx); err != nil {
			return err
		}
	}
	return nil
}
