package local

import (
	"log/slog"
	"sort"

	localprocess "github.com/mcp-platform/manager/internal/hosting/local/process"
	"github.com/mcp-platform/manager/internal/platform/envoverrides"
)

// prepare resolves per-service environment changes only after discovery has
// established that the configuration is valid. Failed sources retain their old
// child through the supervisor's existing preparation-error path.
func (h *Host) prepare(plan discoveryPlan) []localprocess.Source {
	ids := make([]string, 0, len(plan.sources))
	for id := range plan.sources {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	desired := make([]localprocess.Source, 0, len(ids))
	for _, id := range ids {
		source := plan.sources[id]
		spec := localprocess.Spec{
			ServiceID:      id,
			Command:        source.Deployment.StartCommand,
			Directory:      source.Deployment.Directory,
			Env:            source.Deployment.Env,
			EnvFile:        source.Deployment.EnvFile,
			InheritEnv:     source.Deployment.InheritEnv,
			Port:           source.Deployment.RequestedPort,
			HealthPath:     source.HealthPath,
			MCPPath:        source.MCPPath,
			SourceRevision: source.SourceRevision,
		}
		if plan.errors[id] == nil && h.overrides != nil {
			if overrides := h.overrides.Get(id); overrides != nil && len(*overrides) > 0 {
				source.EnvOverrides = *overrides
				resolved, err := envoverrides.Apply(spec.Env, *overrides)
				if err != nil {
					plan.errors[id] = err
					slog.Error("[source-discovery] environment overrides could not be applied", "service", id, "error", err)
				} else {
					spec.Env = resolved
				}
			}
		}
		plan.sources[id] = source
		desired = append(desired, localprocess.Source{
			ServiceID: id, Spec: spec, Enabled: true, PreparationError: plan.errors[id],
		})
	}
	return desired
}
