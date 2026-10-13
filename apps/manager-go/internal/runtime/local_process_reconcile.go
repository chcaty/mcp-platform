package runtime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/mcp-platform/contracts"
)

// Stop terminates the whole process group.
// Reconcile brings the running set of local services in line with the desired
// set in one operation.
//
// Callers must pass the complete desired set: an omitted service is stopped on
// purpose. Reconciling one service at a time would let starting service B make
// service A look obsolete, and it would also stop a healthy service whenever a
// caller only wanted to add another one.
//
// One service failing must not affect the others: its error is recorded for that
// id and every other source is still reconciled. A service that was running and
// fails to restart keeps its last known configuration, so a transient build
// failure does not make a healthy endpoint disappear from the registry.
func (p *LocalProcessProvider) Reconcile(ctx context.Context, sources []LocalProcessSource) ([]LocalProcessSource, error) {
	return p.reconcile(ctx, sources, nil)
}

// ReconcileWithProgress reports each healthy source before preparing the next.
// The callback lets the host publish a ready MCP while slower dependencies for
// other sources are still being installed.
func (p *LocalProcessProvider) ReconcileWithProgress(ctx context.Context, sources []LocalProcessSource, onReady func(LocalProcessSource)) ([]LocalProcessSource, error) {
	return p.reconcile(ctx, sources, onReady)
}

func (p *LocalProcessProvider) reconcile(ctx context.Context, sources []LocalProcessSource, onReady func(LocalProcessSource)) ([]LocalProcessSource, error) {
	desired := make(map[string]LocalProcessSource, len(sources))
	for _, source := range sources {
		if strings.TrimSpace(source.ServiceID) == "" {
			return nil, errors.New("local process service id is required")
		}
		desired[source.ServiceID] = source
	}
	p.mu.Lock()
	p.closing = false
	p.desired = make(map[string]bool, len(desired))
	for id, source := range desired {
		if source.Enabled {
			p.desired[id] = true
		}
	}
	p.mu.Unlock()

	// Stop what is no longer wanted, or was disabled.
	for _, deployment := range p.List() {
		source, wanted := desired[deployment.ID]
		if wanted && source.Enabled {
			continue
		}
		if err := p.Stop(ctx, deployment.ID); err != nil {
			slog.Error("[local-process] could not stop a service that is no longer desired",
				"service", deployment.ID, "error", err)
		}
		if !wanted {
			p.clearReconcileError(deployment.ID)
		}
	}

	active := make([]LocalProcessSource, 0, len(sources))
	for _, source := range sources {
		if !source.Enabled {
			continue
		}
		deployment, err := p.Start(ctx, source.Spec)
		if err != nil {
			p.setReconcileError(source.ServiceID, err)
			slog.Error("[local-process] reconcile failed; other MCP services are unaffected",
				"service", source.ServiceID, "error", err)
			// Keep the configuration a running process published: the endpoint
			// still works, and dropping it would take a healthy service out of
			// the registry because of an unrelated restart failure.
			if current := p.process(source.ServiceID); current != nil {
				source.Spec = current.spec
				source.Spec.ServiceID = source.ServiceID
				source.URL = current.deployment().InternalURL
				active = append(active, source)
			}
			continue
		}
		p.clearReconcileError(source.ServiceID)
		source.URL = deployment.InternalURL
		source.Spec = p.processSpec(source.ServiceID, source.Spec)
		active = append(active, source)
		if onReady != nil {
			onReady(source)
		}
	}
	return active, nil
}

// processSpec is the spec of a running service, falling back to the caller's own
// desired spec when the process is unknown (which can only happen if it exited
// between Start and here).
func (p *LocalProcessProvider) processSpec(serviceID string, desired LocalProcessSpec) LocalProcessSpec {
	if current := p.process(serviceID); current != nil {
		spec := current.spec
		spec.ServiceID = serviceID
		return spec
	}
	return desired
}

// ReconcileError returns the error the last reconcile recorded for a service, or
// nil. The Console shows it next to the service, so an operator can see which
// one failed without reading the Manager log.
func (p *LocalProcessProvider) ReconcileError(serviceID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.reconcileErrors[serviceID]
}

func (p *LocalProcessProvider) setReconcileError(serviceID string, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.reconcileErrors == nil {
		p.reconcileErrors = make(map[string]error)
	}
	p.reconcileErrors[serviceID] = err
}

func (p *LocalProcessProvider) clearReconcileError(serviceID string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.reconcileErrors, serviceID)
}

// Status reports the observed state of a supervised process.
//
// A process this provider does not own any more is resolved from its persisted
// state file, so a status query after a Manager restart still reflects a child
// that outlived it.
func (p *LocalProcessProvider) Status(ctx context.Context, serviceID string) (contracts.DeploymentState, error) {
	serviceID = strings.TrimSpace(serviceID)
	if process := p.process(serviceID); process != nil {
		if !process.alive() {
			return contracts.DeploymentStopped, nil
		}
		if process.currentState() == contracts.DeploymentStarting {
			return contracts.DeploymentStarting, nil
		}
		if p.probe(ctx, fmt.Sprintf("http://127.0.0.1:%d%s", process.port, process.healthPath), 2*time.Second) {
			return contracts.DeploymentHealthy, nil
		}
		return contracts.DeploymentUnhealthy, nil
	}
	state, err := p.readState(serviceID)
	if err != nil || state.PID <= 0 || !processGroupAlive(state.PID) {
		return contracts.DeploymentStopped, nil
	}
	return contracts.DeploymentHealthy, nil
}

// Logs returns the captured output lines of a supervised process.
func (p *LocalProcessProvider) Logs(ctx context.Context, serviceID string, lines int) ([]string, error) {
	serviceID = strings.TrimSpace(serviceID)
	if process := p.process(serviceID); process != nil {
		return process.logs.tail(lines), nil
	}
	if _, err := p.readState(serviceID); err != nil {
		return nil, fmt.Errorf("no supervised process %s", serviceID)
	}
	// The process outlived this provider instance; its captured output did not.
	return nil, nil
}

// List returns every supervised process.
func (p *LocalProcessProvider) List() []contracts.Deployment {
	seen := make(map[string]struct{})
	deployments := make([]contracts.Deployment, 0)

	p.mu.Lock()
	processes := make([]*localProcess, 0, len(p.processes))
	for _, process := range p.processes {
		processes = append(processes, process)
	}
	p.mu.Unlock()

	for _, process := range processes {
		seen[process.spec.ServiceID] = struct{}{}
		deployments = append(deployments, process.deployment())
	}

	entries, err := os.ReadDir(p.root)
	if err != nil {
		return sortDeployments(deployments)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		serviceID := entry.Name()
		if _, ok := seen[serviceID]; ok {
			continue
		}
		state, err := p.readState(serviceID)
		if err != nil || state.PID <= 0 || !processGroupAlive(state.PID) {
			continue
		}
		deployments = append(deployments, state.deployment())
	}
	return sortDeployments(deployments)
}
