package runtime

import (
	"context"
	"log/slog"
	"time"

	"github.com/mcp-platform/contracts"
)

// defaultPodsRefreshInterval throttles opportunistic replica reads.
const defaultPodsRefreshInterval = 5 * time.Second

// Reconcile refreshes the observed state of every non-stopped deployment from
// the driver. The runtime driver is authoritative: a deployment persisted as
// healthy may have stopped while the platform was down.
func (m *DeploymentManager) Reconcile(ctx context.Context) error {
	if _, err := m.store.Load(ctx); err != nil {
		return err
	}
	document := m.store.Get()
	for _, id := range sortedDeploymentIDs(document) {
		deployment := document.Deployments[id]
		if deployment.State == contracts.DeploymentStopped {
			continue
		}
		status, err := m.driver.Status(ctx, id)
		if err != nil {
			status = StatusMissing
		}
		if _, err := m.store.Mutate(ctx, func(document *DeploymentsDocument) error {
			current, ok := document.Deployments[id]
			if !ok || current.State == contracts.DeploymentStopped {
				return nil
			}
			if status == StatusMissing {
				current.State = contracts.DeploymentError
				current.Error = "runtime instance is missing"
				current.InternalURL = ""
				current.ContainerID = ""
			} else {
				current.State = contracts.DeploymentState(status)
				if status == StatusHealthy || status == StatusStarting {
					current.Error = ""
				} else {
					current.Error = "runtime instance is " + string(status)
				}
				if status == StatusError {
					current.InternalURL = ""
					current.ContainerID = ""
				}
			}
			current.UpdatedAt = deploymentTimestamp()
			document.Deployments[id] = current
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}

// RefreshPods re-reads the replica set from the driver and persists it. The
// read is throttled to one opportunistic pass every 5 seconds, mirroring the
// TypeScript implementation; a throttled call is a no-op.
func (m *DeploymentManager) RefreshPods(ctx context.Context) error {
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
func (m *DeploymentManager) RefreshPodsForced(ctx context.Context) (bool, error) {
	return m.refreshPods(ctx, true, defaultPodsRefreshInterval)
}

// refreshPods is the internal implementation of RefreshPods. It returns true
// only when a deployment's replica list actually changed, so a periodic caller
// can republish only on real topology movement. `force` bypasses the throttle.
func (m *DeploymentManager) refreshPods(ctx context.Context, force bool, minInterval time.Duration) (bool, error) {
	if _, err := m.store.Load(ctx); err != nil {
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

	document := m.store.Get()
	// observed[id] == nil (with the key present) means "clear the list"; a
	// missing key means "no information, keep the last published list".
	observed := make(map[string][]contracts.DeploymentPod)
	ids := sortedDeploymentIDs(document)
	for _, id := range ids {
		deployment := document.Deployments[id]
		if deployment.State == contracts.DeploymentStopped {
			continue
		}
		// An instance without a runtime spec or a live address has no replicas
		// to publish; recording an explicit clear drops a stale list.
		if deployment.Runtime == nil || deployment.InternalURL == "" {
			observed[id] = nil
			continue
		}
		// An empty listing means "no information", never "no replicas": it must
		// not clear a published list and destroy in-flight work.
		pods, err := m.driver.ListPods(ctx, id, *deployment.Runtime)
		if err != nil {
			slog.Warn("listing replicas failed", "deployment", id, "error", err)
			continue
		}
		if len(pods) > 0 {
			observed[id] = pods
		}
	}

	changed := make([]string, 0)
	for _, id := range ids {
		observedPods, ok := observed[id]
		if !ok {
			continue
		}
		if sameDeploymentPods(document.Deployments[id].Pods, observedPods) {
			continue
		}
		changed = append(changed, id)
	}
	if len(changed) == 0 {
		return false, nil
	}
	if _, err := m.store.Mutate(ctx, func(document *DeploymentsDocument) error {
		for _, id := range changed {
			current, ok := document.Deployments[id]
			if !ok {
				continue
			}
			pods := observed[id]
			if pods == nil {
				current.Pods = nil
			} else {
				current.Pods = pods
			}
			document.Deployments[id] = current
		}
		return nil
	}); err != nil {
		return false, err
	}
	return true, nil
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
