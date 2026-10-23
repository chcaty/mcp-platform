package control

import (
	"sync"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/build"
	"github.com/mcp-platform/manager/internal/catalog"
	"github.com/mcp-platform/manager/internal/database"
	"github.com/mcp-platform/manager/internal/gatewaycontrol"
	"github.com/mcp-platform/manager/internal/localmcp"
	"github.com/mcp-platform/manager/internal/localsources"
	"github.com/mcp-platform/manager/internal/mcpchecks"
	"github.com/mcp-platform/manager/internal/pipeline"
	"github.com/mcp-platform/manager/internal/platform"
	"github.com/mcp-platform/manager/internal/runtime"
	"github.com/mcp-platform/manager/internal/servicecatalog"
	"github.com/mcp-platform/manager/internal/sshkeys"
	"github.com/mcp-platform/manager/internal/toolpublication"
)

// PlaneOptions are the subsystems the control plane composes. Only Config and
// Registry are required; every other field enables one capability and may be
// left nil in a reduced deployment.
type PlaneOptions struct {
	Config      *database.ConfigStore
	Registry    *Registry
	Deployments *runtime.DeploymentManager
	Builds      *build.Manager
	Pipelines   *pipeline.Manager
	Catalog     *catalog.Service
	// LocalSources hosts locally discovered source MCPs. Nil means this Manager
	// does not supervise local services (the git hosting mode).
	LocalSources   *localsources.Host
	SSHKeys        *sshkeys.SSHKeyStore
	Publications   *toolpublication.Store
	ServiceCatalog *servicecatalog.Catalog
	Conformance    *mcpchecks.ConformanceRunner
	LocalRuntime   *localmcp.ConfigStore
	Gateway        *gatewaycontrol.Publisher
	Audit          *database.AuditStore
	Learned        *database.LearnedResourceStore
	Hosting        platform.HostingModeInfo
	PlatformRoot   string
	// AutoscalingDefaults are the platform-wide MCP_AUTOSCALING_* values. They
	// are resolved at the composition root and published with each deployment
	// route so the Gateway sizes its admission ceiling against the same target
	// the HPA scales on.
	AutoscalingDefaults *contracts.McpAutoscalingSpec
}

// ControlPlane is the Manager's application core. It owns the platform
// configuration, the gateway registry, and the deploy/build/catalog
// subsystems, and it is the single entry point the HTTP layer talks to.
type ControlPlane struct {
	options PlaneOptions

	mu       sync.Mutex
	revision int64

	// reconcileMu serialises Reconcile. It has more than one caller (the local
	// source loop and the Gateway-registry change sync), and Reconcile mutates
	// the deployment store and the service catalog before publishing, so
	// overlapping runs would interleave those writes.
	reconcileMu sync.Mutex
}

// NewControlPlane composes the subsystems into the application core.
func NewControlPlane(options PlaneOptions) *ControlPlane {
	return &ControlPlane{options: options}
}

// Config returns the platform configuration store.
func (p *ControlPlane) Config() *database.ConfigStore { return p.options.Config }

// Registry returns the gateway capability registry.
func (p *ControlPlane) Registry() *Registry { return p.options.Registry }

// Deployments returns the deployment manager, or nil when the hosting mode has
// no managed runtime.
func (p *ControlPlane) Deployments() *runtime.DeploymentManager { return p.options.Deployments }

// Builds returns the build manager, or nil when image builds are disabled.
func (p *ControlPlane) Builds() *build.Manager { return p.options.Builds }

// Pipelines returns the build→deploy pipeline manager, or nil.
func (p *ControlPlane) Pipelines() *pipeline.Manager { return p.options.Pipelines }

// LocalSources returns the local source host, or nil.
func (p *ControlPlane) LocalSources() *localsources.Host { return p.options.LocalSources }

// Catalog returns the repository catalog, or nil.
func (p *ControlPlane) Catalog() *catalog.Service { return p.options.Catalog }

// SSHKeys returns the deploy-key store, or nil.
func (p *ControlPlane) SSHKeys() *sshkeys.SSHKeyStore { return p.options.SSHKeys }

// Publications returns the tool-publication store, or nil.
func (p *ControlPlane) Publications() *toolpublication.Store {
	return p.options.Publications
}

// ServiceCatalog returns the unified service catalog, or nil.
func (p *ControlPlane) ServiceCatalog() *servicecatalog.Catalog {
	return p.options.ServiceCatalog
}

// Conformance returns the platform-native MCP check runner, or nil.
func (p *ControlPlane) Conformance() *mcpchecks.ConformanceRunner { return p.options.Conformance }

// LocalRuntime returns the local runtime configuration store, or nil.
func (p *ControlPlane) LocalRuntime() *localmcp.ConfigStore { return p.options.LocalRuntime }

// Hosting describes the resolved hosting mode and its capabilities.
func (p *ControlPlane) Hosting() platform.HostingModeInfo { return p.options.Hosting }

// Revision returns the last gateway route revision this Manager published.
func (p *ControlPlane) Revision() int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.revision
}

func (p *ControlPlane) currentConfig() *contracts.PlatformConfig {
	if p.options.Config == nil {
		return nil
	}
	return p.options.Config.Get()
}
