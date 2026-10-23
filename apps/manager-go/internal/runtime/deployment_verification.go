package runtime

import (
	"context"
	"strings"

	"github.com/mcp-platform/contracts"
)

// RecordVerification persists a Gateway check only while the checked image is
// still the healthy deployment. A later deploy cannot inherit stale results.
func (m *DeploymentManager) RecordVerification(ctx context.Context, id, image string, verification contracts.DeploymentVerification) (*contracts.Deployment, error) {
	recorded := false
	updated, err := m.mutateDeployment(ctx, id, func(current *contracts.Deployment) (*contracts.Deployment, error) {
		if current == nil || current.Image != image || current.State != contracts.DeploymentHealthy {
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
	m.appendOperationLog(id, "[verify] "+verification.Status+": "+strings.Join(parts, ", "))
	return updated, nil
}
