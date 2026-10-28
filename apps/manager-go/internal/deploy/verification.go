package deploy

import (
	"context"
	"reflect"
	"strings"

	"github.com/mcp-platform/contracts"
)

// RecordVerification persists a Gateway check only while the checked deployment
// is still current. Redeploying the same image must not inherit stale results.
func (m *Manager) RecordVerification(ctx context.Context, checked contracts.Deployment, verification contracts.DeploymentVerification) (*contracts.Deployment, error) {
	recorded := false
	updated, err := m.mutateDeployment(ctx, checked.ID, func(current *contracts.Deployment) (*contracts.Deployment, error) {
		if current == nil || current.State != contracts.DeploymentHealthy ||
			current.Image != checked.Image || current.UpdatedAt != checked.UpdatedAt ||
			current.InternalURL != checked.InternalURL || current.ContainerID != checked.ContainerID ||
			!reflect.DeepEqual(current.Runtime, checked.Runtime) {
			return current, nil
		}
		current.Verification = &verification
		recorded = true
		return current, nil
	})
	if err != nil || !recorded {
		return updated, err
	}
	parts := make([]string, 0, len(verification.Endpoints))
	for _, endpoint := range verification.Endpoints {
		part := endpoint.ServerID + "=" + endpoint.Status
		if endpoint.Error != "" {
			part += " (" + endpoint.Error + ")"
		}
		parts = append(parts, part)
	}
	m.appendOperationLog(checked.ID, "[verify] "+verification.Status+": "+strings.Join(parts, ", "))
	return updated, nil
}
