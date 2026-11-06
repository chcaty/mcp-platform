package process

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/foundation/ctxwait"
)

// Start launches the process in its own process group and waits for the health
// probe to answer.
//
// Starting an already-running process whose resolved command, directory and port
// are unchanged is a no-op that returns the live deployment, so a repeated
// reconcile does not churn a healthy child.
func (p *Supervisor) Start(ctx context.Context, spec Spec) (contracts.Deployment, error) {
	serviceID := strings.TrimSpace(spec.ServiceID)
	if serviceID == "" {
		return contracts.Deployment{}, errors.New("local process service id is required")
	}
	if len(spec.Command) == 0 || strings.TrimSpace(spec.Command[0]) == "" {
		return contracts.Deployment{}, fmt.Errorf("local process %s has an empty start command", serviceID)
	}
	var deployment contracts.Deployment
	err := p.locks.RunContext(ctx, serviceID, func() error {
		var startErr error
		deployment, startErr = p.startLocked(ctx, spec)
		return startErr
	})
	return deployment, err
}

// startLocked starts (or reuses) one service. The caller must hold the service
// lock.
func (p *Supervisor) startLocked(ctx context.Context, spec Spec) (contracts.Deployment, error) {
	if err := ctx.Err(); err != nil {
		return contracts.Deployment{}, err
	}
	p.mu.Lock()
	closing := p.closing
	p.mu.Unlock()
	if closing {
		return contracts.Deployment{}, errors.New("local process supervisor is closed")
	}
	serviceID := strings.TrimSpace(spec.ServiceID)
	directory := strings.TrimSpace(spec.Directory)
	if directory == "" {
		directory = "."
	}
	absoluteDirectory, err := filepath.Abs(directory)
	if err != nil {
		return contracts.Deployment{}, fmt.Errorf("resolving local process directory %q: %w", directory, err)
	}
	runtimeDirectory := filepath.Join(p.root, serviceID)
	if err := os.MkdirAll(runtimeDirectory, 0o755); err != nil {
		return contracts.Deployment{}, fmt.Errorf("creating runtime directory for %s: %w", serviceID, err)
	}

	existing := p.process(serviceID)
	port, releasePort, err := p.reserveStartPort(serviceID, spec.Port, existing)
	if err != nil {
		return contracts.Deployment{}, err
	}
	defer releasePort()
	command, args, extraEnv, err := p.resolveStart(ctx, spec, absoluteDirectory, runtimeDirectory, port)
	if err != nil {
		return contracts.Deployment{}, err
	}
	healthPath := strings.TrimSpace(spec.HealthPath)
	if healthPath == "" {
		healthPath = defaultHealthPath
	}
	environment := p.environment(spec, extraEnv, absoluteDirectory, port)

	// An identical live child is already doing the work: reuse it.
	if existing != nil && existing.alive() &&
		existing.spec.SourceRevision == spec.SourceRevision &&
		existing.command == command && existing.port == port && existing.directory == absoluteDirectory &&
		equalStrings(existing.args, args) && equalStrings(existing.environment, environment) &&
		existing.healthPath == healthPath && existing.mcpPath == spec.MCPPath {
		slog.Info("[local-process] reusing healthy process", "service", serviceID, "port", port)
		return existing.deployment(), nil
	}
	if err := ctx.Err(); err != nil {
		return contracts.Deployment{}, err
	}
	// Any other live child of this id is replaced.
	if err := p.stopLocked(ctx, serviceID); err != nil {
		return contracts.Deployment{}, err
	}

	process := &localProcess{
		owner:       uuid.NewString(),
		spec:        spec,
		command:     command,
		args:        args,
		environment: environment,
		directory:   absoluteDirectory,
		port:        port,
		healthPath:  healthPath,
		mcpPath:     spec.MCPPath,
		startedAt:   time.Now().UTC(),
		logs:        newLineBuffer(localLogCapacity),
		done:        make(chan struct{}),
		state:       contracts.DeploymentStarting,
	}

	// exec.Cmd is used deliberately, not exec.CommandContext: the supervised
	// process must outlive the context that requested its start.
	cmd := exec.Command(command, args...)
	cmd.Dir = absoluteDirectory
	cmd.Env = append(append([]string(nil), environment...), processOwnerEnv+"="+process.owner)
	// Its own process group, so the whole tree can be signalled at once.
	setProcessGroup(cmd)
	// Stdout/Stderr are io.Writers rather than pipes: exec drains them in
	// goroutines it waits for, so a full pipe buffer can never block the child,
	// and the writer itself only appends to a bounded buffer.
	writer := newLineWriter(process.logs)
	cmd.Stdout = writer
	cmd.Stderr = writer
	cmd.Stdin = nil

	if err := cmd.Start(); err != nil {
		return contracts.Deployment{}, fmt.Errorf("starting %s (%s): %w", serviceID, command, err)
	}
	process.pid = cmd.Process.Pid
	process.handle = cmd.Process
	go func() {
		// Wait reaps the child and, because Stdout/Stderr are io.Writers rather
		// than pipes, also waits for the copy goroutines to drain them.
		_ = cmd.Wait()
		close(process.done)
	}()

	p.setProcess(serviceID, process)
	healthURL := fmt.Sprintf("http://127.0.0.1:%d%s", port, healthPath)
	if err := p.waitUntilHealthy(ctx, process, healthURL); err != nil {
		// A failed gate must not leak a process: tear the whole group down and
		// reap the candidate before returning, even when the caller canceled.
		return contracts.Deployment{}, errors.Join(err, p.stopLocked(context.Background(), serviceID))
	}
	if p.abandonStart(serviceID) {
		// A shutdown or a newer reconcile overtook this start. Publish nothing:
		// the child must not outlive the decision that replaced it.
		err := fmt.Errorf("local process %s start was cancelled by supervisor shutdown", serviceID)
		return contracts.Deployment{}, errors.Join(err, p.stopLocked(context.Background(), serviceID))
	}
	process.setState(contracts.DeploymentHealthy)
	deployment := process.deployment()
	if err := p.writeState(serviceID, deployment, process); err != nil {
		slog.Warn("[local-process] could not persist process state", "service", serviceID, "error", err)
	}
	slog.Info("[local-process] process is healthy", "service", serviceID, "port", port,
		"url", deployment.InternalURL)
	return deployment, nil
}

// StopAll stops every supervised process and refuses new starts.
//
// Without it a Manager shutdown left every child running: they keep their ports
// bound, so the next Manager cannot start the same services, and nothing is left
// that knows their process groups.
func (p *Supervisor) StopAll(ctx context.Context) error {
	p.mu.Lock()
	p.closing = true
	p.desired = map[string]bool{}
	p.reconcileErrors = map[string]error{}
	p.mu.Unlock()

	running := make([]string, 0, len(p.List()))
	for _, deployment := range p.List() {
		running = append(running, deployment.ID)
	}
	var failures []error
	for _, serviceID := range running {
		if err := p.Stop(ctx, serviceID); err != nil {
			failures = append(failures, fmt.Errorf("stop %s: %w", serviceID, err))
		}
	}
	return errors.Join(failures...)
}

// abandonStart reports whether the start of serviceID was overtaken.
func (p *Supervisor) abandonStart(serviceID string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.closing || !p.desired[serviceID]
}

// Stop terminates the whole process group.
//
// Stopping a service that is not running is not an error: reconcile stops the
// services it no longer wants, and a process that already exited is exactly the
// state it was aiming for.
func (p *Supervisor) Stop(ctx context.Context, serviceID string) error {
	serviceID = strings.TrimSpace(serviceID)
	if serviceID == "" {
		return errors.New("local process service id is required")
	}
	return p.locks.RunContext(ctx, serviceID, func() error {
		return p.stopLocked(ctx, serviceID)
	})
}

// stopLocked terminates one process group. The caller must hold the service
// lock.
func (p *Supervisor) stopLocked(ctx context.Context, serviceID string) error {
	process := p.removeProcess(serviceID)
	if process == nil {
		// A child from a previous provider instance: its pid lives in the state
		// file.
		state, err := p.readState(serviceID)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return fmt.Errorf("reading local process %s: %w", serviceID, err)
		}
		if err := stopRecovered(ctx, state); err != nil {
			return fmt.Errorf("stopping local process %s: %w", serviceID, err)
		}
		return p.removeState(serviceID)
	}
	pid := process.pid
	if err := stopRecovered(ctx, localProcessState{ServiceID: serviceID, PID: pid, Owner: process.owner, running: process.handle}); err != nil {
		p.setProcess(serviceID, process)
		return fmt.Errorf("stopping local process %s: %w", serviceID, err)
	}
	// Wait for the child to be reaped, but never past the context.
	timer := time.NewTimer(localStopGrace + 2*time.Second)
	defer timer.Stop()
	select {
	case <-process.done:
	case <-timer.C:
		slog.Warn("[local-process] process did not exit after SIGKILL", "service", serviceID, "pid", pid)
	case <-ctx.Done():
	}
	process.setState(contracts.DeploymentStopped)
	return p.removeState(serviceID)
}

// waitUntilHealthy polls the health URL until the child answers, exits or the
// start timeout expires.
func (p *Supervisor) waitUntilHealthy(ctx context.Context, process *localProcess, url string) error {
	serviceID := process.spec.ServiceID
	deadline := time.Now().Add(p.startTimeout)
	for time.Now().Before(deadline) {
		if !process.alive() {
			return fmt.Errorf("%s exited before its health check passed", serviceID)
		}
		if ctx.Err() != nil {
			return fmt.Errorf("%s start cancelled: %w", serviceID, ctx.Err())
		}
		if p.probe(ctx, url, 2*time.Second) {
			// Confirm the child survives the probe: a process that answered once
			// and crashed immediately must not be reported healthy.
			if !ctxwait.Sleep(ctx, 250*time.Millisecond) {
				return fmt.Errorf("%s start cancelled: %w", serviceID, ctx.Err())
			}
			if !process.alive() {
				return fmt.Errorf("%s exited while its health check was being verified", serviceID)
			}
			return nil
		}
		if !ctxwait.Sleep(ctx, localPollInterval) {
			return fmt.Errorf("%s start cancelled: %w", serviceID, ctx.Err())
		}
	}
	return fmt.Errorf("%s health check timed out after %s: %s", serviceID, p.startTimeout, url)
}
