// Package control coordinates Manager services and Gateway route publication.
package control

import (
	"sync"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/build"
	"github.com/mcp-platform/manager/internal/deploy"
	"github.com/mcp-platform/manager/internal/foundation/keylock"
	gatewaypublish "github.com/mcp-platform/manager/internal/gateway/publish"
	localhosting "github.com/mcp-platform/manager/internal/hosting/local"
	localprocess "github.com/mcp-platform/manager/internal/hosting/local/process"
	mcpchecks "github.com/mcp-platform/manager/internal/mcp/checks"
	mcpregistry "github.com/mcp-platform/manager/internal/mcp/registry"
	"github.com/mcp-platform/manager/internal/pipeline"
	"github.com/mcp-platform/manager/internal/platform"
	"github.com/mcp-platform/manager/internal/release"
	"github.com/mcp-platform/manager/internal/servicecatalog"
	sourcecatalog "github.com/mcp-platform/manager/internal/source/catalog"
	"github.com/mcp-platform/manager/internal/source/sshkeys"
	auditstore "github.com/mcp-platform/manager/internal/storage/audit"
	configstore "github.com/mcp-platform/manager/internal/storage/config"
	resourcestore "github.com/mcp-platform/manager/internal/storage/resources"
	"github.com/mcp-platform/manager/internal/toolpublication"
)

// Options are the subsystems the control plane composes. Only Config and
// Registry are required; every other field enables one capability and may be
// left nil in a reduced deployment.
type Options struct {
	Config      *configstore.Store
	Registry    *mcpregistry.Registry
	Deployments *deploy.Manager
	Builds      *build.Manager
	Pipelines   *pipeline.Manager
	Catalog     *sourcecatalog.Service
	// LocalSources hosts locally discovered source MCPs. Nil means this Manager
	// does not supervise local services (the git hosting mode).
	LocalSources   *localhosting.Host
	SSHKeys        *sshkeys.Store
	Publications   *toolpublication.Store
	Releases       *release.Store
	ServiceCatalog *servicecatalog.Catalog
	Conformance    *mcpchecks.ConformanceRunner
	LocalRuntime   *localprocess.ConfigStore
	Gateway        *gatewaypublish.Publisher
	Audit          *auditstore.Store
	Learned        *resourcestore.Store
	Hosting        platform.HostingModeInfo
	PlatformRoot   string
	// AutoscalingDefaults are the platform-wide MCP_AUTOSCALING_* values. They
	// are resolved at the composition root and published with each deployment
	// route so the Gateway sizes its admission ceiling against the same target
	// the HPA scales on.
	AutoscalingDefaults *contracts.McpAutoscalingSpec
}

// Plane is the Manager's application core. It owns the platform
// configuration, the gateway registry, and the deploy/build/catalog
// subsystems, and it is the single entry point the HTTP layer talks to.
type Plane struct {
	options Options

	mu       sync.Mutex
	revision int64
	// restoring gates management writes between persistent loading and runtime
	// recovery. A newly composed standalone Plane remains usable by default.
	restoring bool

	// Registration and removal of a route must agree on its desired and live state.
	serverWrites keylock.Lock

	// reconcileMu serialises Reconcile. It has more than one caller (the local
	// source loop and the Gateway-registry change sync), and Reconcile mutates
	// the deployment store and the service catalog before publishing, so
	// overlapping runs would interleave those writes.
	reconcileMu sync.Mutex
	// Pod observations are persisted before publication. Retry a failed
	// publication on the next topology tick even if the pods haven't moved.
	topologyPending bool // guarded by reconcileMu
}

// New composes the subsystems into the application core.
func New(options Options) *Plane {
	return &Plane{options: options}
}

// Config returns the platform configuration store.
func (p *Plane) Config() *configstore.Store { return p.options.Config }

// Registry returns the Manager-side MCP connection and capability registry.
func (p *Plane) Registry() *mcpregistry.Registry { return p.options.Registry }

// Deployments returns the deployment manager, or nil when the hosting mode has
// no managed runtime.
func (p *Plane) Deployments() *deploy.Manager { return p.options.Deployments }

// Builds returns the build manager, or nil when image builds are disabled.
func (p *Plane) Builds() *build.Manager { return p.options.Builds }

// Pipelines returns the build→deploy pipeline manager, or nil.
func (p *Plane) Pipelines() *pipeline.Manager { return p.options.Pipelines }

// LocalSources returns the local source host, or nil.
func (p *Plane) LocalSources() *localhosting.Host { return p.options.LocalSources }

// Catalog returns the repository catalog, or nil.
func (p *Plane) Catalog() *sourcecatalog.Service { return p.options.Catalog }

// SSHKeys returns the deploy-key store, or nil.
func (p *Plane) SSHKeys() *sshkeys.Store { return p.options.SSHKeys }

// Publications returns the tool-publication store, or nil.
func (p *Plane) Publications() *toolpublication.Store {
	return p.options.Publications
}

// Releases retains source-qualified software versions, independent of tool publications.
func (p *Plane) Releases() *release.Store { return p.options.Releases }

// ServiceCatalog returns the unified service catalog, or nil.
func (p *Plane) ServiceCatalog() *servicecatalog.Catalog {
	return p.options.ServiceCatalog
}

// Conformance returns the platform-native MCP check runner, or nil.
func (p *Plane) Conformance() *mcpchecks.ConformanceRunner { return p.options.Conformance }

// LocalRuntime returns the local runtime configuration store, or nil.
func (p *Plane) LocalRuntime() *localprocess.ConfigStore { return p.options.LocalRuntime }

// Hosting describes the resolved hosting mode and its capabilities.
func (p *Plane) Hosting() platform.HostingModeInfo { return p.options.Hosting }

// Revision returns the last gateway route revision this Manager published.
func (p *Plane) Revision() int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.revision
}

func (p *Plane) currentConfig() *contracts.PlatformConfig {
	if p.options.Config == nil {
		return nil
	}
	return p.options.Config.Get()
}
