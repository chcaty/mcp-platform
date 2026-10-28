package control

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/mcp-platform/contracts"
)

// HandlePipelineSettled publishes the finished deployment, updates its registry
// entries, and records the background action. Publication and audit failures are
// returned so the pipeline manager can report incomplete terminal work.
func (p *Plane) HandlePipelineSettled(ctx context.Context, pipeline contracts.Pipeline, deployment *contracts.Deployment) error {
	var failures []error
	if err := p.PublishRoutes(ctx); err != nil {
		failures = append(failures, fmt.Errorf("publish routes: %w", err))
	}
	p.SyncDeploymentServers(ctx, deployment, nil)
	if store := p.options.Audit; store != nil {
		target := pipeline.RepoID + "/" + pipeline.McpID
		if pipeline.Tag != "" {
			target += "@" + pipeline.Tag
		}
		event := &contracts.AuditEvent{
			Timestamp:      time.Now().UTC().Format(time.RFC3339),
			RequestID:      pipeline.ID,
			Subject:        "pipeline:" + pipeline.ID,
			Username:       "pipeline:" + pipeline.ID,
			Action:         "pipeline.finish",
			ServerID:       pipeline.McpID,
			Target:         target,
			Allowed:        pipeline.Phase == contracts.PipelineDone,
			Error:          pipeline.Error,
			Authentication: &contracts.AuthenticationAudit{Mode: "manager-system", Result: "accepted"},
		}
		if err := store.Write(ctx, event); err != nil {
			failures = append(failures, fmt.Errorf("audit pipeline.finish: %w", err))
		}
	}
	return errors.Join(failures...)
}
