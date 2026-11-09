package deploy

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/foundation/imageref"
	"github.com/mcp-platform/manager/internal/foundation/jsonvalue"
	"github.com/mcp-platform/manager/internal/runtime"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

// defaultPodsRefreshInterval throttles opportunistic replica reads.
const defaultPodsRefreshInterval = 5 * time.Second

// invalidateObservations requires observationMu and advances the per-instance
// epoch. Epochs also order concurrent observations, including topology reads.
func (m *Manager) invalidateObservations(id string) uint64 {
	if m.observationEpoch == nil {
		m.observationEpoch = make(map[string]uint64)
	}
	if m.activeOperations == nil {
		m.activeOperations = make(map[string]bool)
	}
	m.observationEpoch[id]++
	return m.observationEpoch[id]
}

func (m *Manager) beginObservation(ctx context.Context, id string) (contracts.Deployment, uint64, bool, error) {
	m.observationMu.Lock()
	defer m.observationMu.Unlock()
	if m.activeOperations[id] {
		return contracts.Deployment{}, 0, false, nil
	}
	deployment, err := m.Get(ctx, id)
	if err != nil {
		return contracts.Deployment{}, 0, false, err
	}
	if deployment == nil || deployment.State == contracts.DeploymentStopped {
		return contracts.Deployment{}, 0, false, nil
	}
	return *deployment, m.invalidateObservations(id), true, nil
}

// commitObservation never lets an observation started before a deploy, retry,
// rollback, removal, or newer observation overwrite that operation's result.
func (m *Manager) commitObservation(ctx context.Context, id string, epoch uint64, update func(*contracts.Deployment)) (bool, error) {
	m.observationMu.Lock()
	defer m.observationMu.Unlock()
	if m.activeOperations[id] || m.observationEpoch[id] != epoch {
		return false, nil
	}
	changed := false
	_, err := m.mutateDeployment(ctx, id, func(current *contracts.Deployment) (*contracts.Deployment, error) {
		if current == nil || current.State == contracts.DeploymentStopped {
			return current, nil
		}
		previous, cloneErr := jsonvalue.Clone(*current)
		if cloneErr != nil {
			return nil, cloneErr
		}
		update(current)
		changed = !reflect.DeepEqual(previous, *current)
		if changed {
			current.UpdatedAt = deploymentTimestamp()
		}
		return current, nil
	})
	return changed && err == nil, err
}

// Reconcile preserves last-known-good routing when the runtime API is unknown.
// Only a successful observation can replace its status, addresses, and replicas.
func (m *Manager) Reconcile(ctx context.Context) error {
	if err := statestore.EnsureLoaded(ctx, m.store); err != nil {
		return err
	}
	var failures []error
	for _, id := range sortedDeploymentIDs(m.store.Get()) {
		deployment, epoch, ok, readErr := m.beginObservation(ctx, id)
		if readErr != nil {
			return readErr
		}
		if !ok {
			continue
		}
		observation, observationErr := m.observe(ctx, deployment)
		_, err := m.commitObservation(ctx, id, epoch, func(current *contracts.Deployment) {
			if observationErr != nil {
				// Keep the last known state and routing data; Error makes degradation
				// visible without withdrawing a healthy route during an API outage.
				current.Error = "runtime observation failed: " + observationErr.Error()
			} else if !observationMatches(deployment, observation) {
				if current.State != contracts.DeploymentError || current.Error == "" {
					current.Error = "runtime image or configuration does not match the recorded deployment"
				}
				current.State = contracts.DeploymentError
				current.InternalURL, current.ContainerID, current.Pods = "", "", nil
			} else {
				current.State = contracts.DeploymentState(observation.Status)
				current.Error = ""
				if observation.Status == runtime.StatusMissing {
					current.State = contracts.DeploymentError
					current.Error = "runtime instance is missing"
				} else if observation.Status != runtime.StatusHealthy && observation.Status != runtime.StatusStarting {
					current.Error = "runtime instance is " + string(observation.Status)
				}
				current.InternalURL = observation.InternalURL
				current.ContainerID = observation.ContainerID
				if !sameDeploymentPods(current.Pods, observation.Pods) {
					current.Pods = observation.Pods
				}
				if observation.Status == runtime.StatusMissing || observation.Status == runtime.StatusError {
					current.InternalURL, current.ContainerID, current.Pods = "", "", nil
				}
			}
		})
		if err != nil {
			return err
		}
		if observationErr != nil {
			failures = append(failures, fmt.Errorf("observing %s: %w", id, observationErr))
		}
	}
	return errors.Join(failures...)
}

func observationMatches(deployment contracts.Deployment, observation runtime.Observation) bool {
	if observation.Image != "" && observation.Image != deployment.Image &&
		observation.Image != imageref.WithDigest(deployment.Image, deployment.Digest) {
		return false
	}
	return observation.ConfigRevision == "" || deployment.Runtime == nil ||
		observation.ConfigRevision == deploymentConfigRevisionHash(deployment.Image, *deployment.Runtime)
}

func (m *Manager) observe(ctx context.Context, deployment contracts.Deployment) (runtime.Observation, error) {
	if observer, ok := m.driver.(runtime.Observer); ok && deployment.Runtime != nil {
		return observer.Observe(ctx, deployment.ID, *deployment.Runtime)
	}
	status, err := m.driver.Status(ctx, deployment.ID)
	observation := runtime.Observation{Status: status, InternalURL: deployment.InternalURL, ContainerID: deployment.ContainerID, Pods: deployment.Pods}
	if err != nil || status == runtime.StatusMissing || status == runtime.StatusError {
		return observation, err
	}
	if deployment.Runtime != nil {
		observation.Pods, err = m.driver.ListPods(ctx, deployment.ID, *deployment.Runtime)
	}
	return observation, err
}

// RefreshPods re-reads the replica set from the driver and persists it. The
// read is throttled to one opportunistic pass every 5 seconds, mirroring the
// TypeScript implementation; a throttled call is a no-op.
func (m *Manager) RefreshPods(ctx context.Context) error {
	_, err := m.refreshPods(ctx, false, defaultPodsRefreshInterval)
	return err
}

// RefreshPodsForced re-reads the replica set, bypassing the publish-path
// throttle, and reports whether it changed.
//
// The throttle exists so a burst of publishes does not become one runtime API
// call each; a periodic topology tick exists precisely to observe a change that
// no publish triggered, so it must not be suppressed by a publish that happened
// a moment earlier.
func (m *Manager) RefreshPodsForced(ctx context.Context) (bool, error) {
	return m.refreshPods(ctx, true, defaultPodsRefreshInterval)
}

// refreshPods is the internal implementation of RefreshPods. It returns true
// only when a deployment's replica list actually changed, so a periodic caller
// can republish only on real topology movement. `force` bypasses the throttle.
func (m *Manager) refreshPods(ctx context.Context, force bool, minInterval time.Duration) (bool, error) {
	if err := statestore.EnsureLoaded(ctx, m.store); err != nil {
		return false, err
	}
	now := time.Now()
	m.podsMu.Lock()
	if !force && now.Sub(m.podsRefreshedAt) < minInterval {
		m.podsMu.Unlock()
		return false, nil
	}
	m.podsRefreshedAt = now
	m.podsMu.Unlock()

	changed := false
	for _, id := range sortedDeploymentIDs(m.store.Get()) {
		deployment, epoch, ok, readErr := m.beginObservation(ctx, id)
		if readErr != nil {
			return false, readErr
		}
		if !ok {
			continue
		}
		var pods []contracts.DeploymentPod
		if deployment.Runtime != nil && deployment.InternalURL != "" {
			var err error
			pods, err = m.driver.ListPods(ctx, id, *deployment.Runtime)
			if err != nil {
				slog.Warn("listing replicas failed", "deployment", id, "error", err)
				continue
			}
		}
		if sameDeploymentPods(deployment.Pods, pods) {
			continue
		}
		applied, err := m.commitObservation(ctx, id, epoch, func(current *contracts.Deployment) { current.Pods = pods })
		if err != nil {
			return false, err
		}
		changed = changed || applied
	}
	return changed, nil
}

// sameDeploymentPods reports whether two replica lists describe the same
// routable topology. Only podId/url/status are compared and order is ignored,
// so a provider that reorders its listing never triggers a snapshot revision
// bump. Mirrors samePods.
func sameDeploymentPods(left, right []contracts.DeploymentPod) bool {
	if len(left) == 0 && len(right) == 0 {
		return true
	}
	if len(left) != len(right) {
		return false
	}
	keys := make(map[string]struct{}, len(left))
	for _, pod := range left {
		keys[deploymentPodKey(pod)] = struct{}{}
	}
	for _, pod := range right {
		if _, ok := keys[deploymentPodKey(pod)]; !ok {
			return false
		}
	}
	return true
}

func deploymentPodKey(pod contracts.DeploymentPod) string {
	return pod.PodID + "\x00" + pod.URL + "\x00" + string(pod.Status)
}
