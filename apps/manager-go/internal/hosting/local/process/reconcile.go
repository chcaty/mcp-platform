package process

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/mcp-platform/contracts"
	"golang.org/x/sync/errgroup"
)

const maxConcurrentStarts = 4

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
func (p *Supervisor) Reconcile(ctx context.Context, sources []Source) ([]Source, error) {
	return p.reconcile(ctx, sources, nil)
}

// ReconcileWithProgress starts independent sources concurrently and reports each
// healthy source immediately. Callbacks run serially in readiness order; the
// returned sources retain their input order.
func (p *Supervisor) ReconcileWithProgress(ctx context.Context, sources []Source, onReady func(Source)) ([]Source, error) {
	return p.reconcile(ctx, sources, onReady)
}

func (p *Supervisor) reconcile(ctx context.Context, sources []Source, onReady func(Source)) ([]Source, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	desired := make(map[string]Source, len(sources))
	for _, source := range sources {
		if strings.TrimSpace(source.ServiceID) == "" {
			return nil, errors.New("local process service id is required")
		}
		desired[source.ServiceID] = source
	}
	p.mu.Lock()
	if p.closing {
		p.mu.Unlock()
		return nil, errors.New("local process supervisor is closed")
	}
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

	results := make([]*Source, len(sources))
	var starts errgroup.Group
	starts.SetLimit(maxConcurrentStarts)
	var progress sync.Mutex
	for i, source := range sources {
		if ctx.Err() != nil {
			break
		}
		if !source.Enabled {
			continue
		}
		starts.Go(func() error {
			// Admission can wait for a slot: canceled work must not start after
			// that wait. Ordinary service failures do not cancel other starts.
			if ctx.Err() != nil {
				return nil
			}
			active, ready := p.reconcileSource(ctx, source)
			results[i] = active
			if ready && onReady != nil {
				progress.Lock()
				if ctx.Err() == nil {
					onReady(*active)
				}
				progress.Unlock()
			}
			return nil
		})
	}
	// Start reaps failed or canceled candidates before returning. Wait for all
	// admitted work so neither child cleanup nor publication can outlive us.
	_ = starts.Wait()
	active := make([]Source, 0, len(sources))
	for _, source := range results {
		if source != nil {
			active = append(active, *source)
		}
	}
	return active, ctx.Err()
}

func (p *Supervisor) reconcileSource(ctx context.Context, source Source) (*Source, bool) {
	var deployment contracts.Deployment
	err := source.PreparationError
	if err == nil {
		deployment, err = p.Start(ctx, source.Spec)
	}
	if err != nil {
		p.setReconcileError(source.ServiceID, err)
		slog.Error("[local-process] reconcile failed; other MCP services are unaffected",
			"service", source.ServiceID, "error", err)
		// Preserve the configuration of a live child when preparation or
		// validation failed before replacing it.
		if current := p.process(source.ServiceID); current != nil && current.alive() {
			source = current.source()
			return &source, false
		}
		return nil, false
	}
	p.clearReconcileError(source.ServiceID)
	source.URL = deployment.InternalURL
	if current := p.process(source.ServiceID); current != nil {
		source = current.source()
	}
	return &source, true
}

// ReconcileError returns the error the last reconcile recorded for a service, or
// nil. The Console shows it next to the service, so an operator can see which
// one failed without reading the Manager log.
func (p *Supervisor) ReconcileError(serviceID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.reconcileErrors[serviceID]
}

func (p *Supervisor) setReconcileError(serviceID string, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.reconcileErrors == nil {
		p.reconcileErrors = make(map[string]error)
	}
	p.reconcileErrors[serviceID] = err
}

func (p *Supervisor) clearReconcileError(serviceID string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.reconcileErrors, serviceID)
}

// Status reports the observed state of a supervised process.
//
// A process this provider does not own any more is resolved from its persisted
// state file, so a status query after a Manager restart still reflects a child
// that outlived it.
func (p *Supervisor) Status(ctx context.Context, serviceID string) (contracts.DeploymentState, error) {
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
	if os.IsNotExist(err) {
		return contracts.DeploymentStopped, nil
	}
	if err != nil {
		return contracts.DeploymentError, err
	}
	owned, err := recoveredAlive(state)
	if err != nil {
		return contracts.DeploymentError, err
	}
	if !owned {
		return contracts.DeploymentStopped, nil
	}
	if p.probe(ctx, fmt.Sprintf("http://127.0.0.1:%d%s", state.Port, state.HealthPath), 2*time.Second) {
		return contracts.DeploymentHealthy, nil
	}
	return contracts.DeploymentUnhealthy, nil
}

// Logs returns the captured output lines of a supervised process.
func (p *Supervisor) Logs(ctx context.Context, serviceID string, lines int) ([]string, error) {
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
func (p *Supervisor) List() []contracts.Deployment {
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
		if err != nil {
			continue
		}
		if owned, _ := recoveredAlive(state); !owned {
			continue
		}
		deployments = append(deployments, state.deployment())
	}
	return sortDeployments(deployments)
}
