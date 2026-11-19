package catalog

import (
	"maps"
	"slices"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/skill"
)

// projectEntry separates retained sync history from currently usable sources.
// Every reader applies the current repository configuration, including while a
// sync is pending or canceled. Returned values do not alias persisted state.
func projectEntry(document Document, spec contracts.RepositorySpec) Entry {
	history, synced := document.Checkouts[spec.ID]
	entry := Entry{Spec: cloneRepositorySpec(spec), Error: history.Error, Mcps: make(map[string]contracts.CatalogMcp)}
	if history.Checkout != nil {
		checkout := *history.Checkout
		checkout.RepoID = spec.ID
		checkout.Ref = history.Spec.Ref
		checkout.Issues = slices.Clone(checkout.Issues)
		// MCPs have one authoritative collection: Entry.Mcps.
		checkout.Mcps = nil
		checkout.Skills = nil
		entry.Checkout = &checkout
	}
	if !synced || !spec.Enabled || history.Spec.URL != spec.URL || history.Spec.Ref != spec.Ref {
		return entry
	}
	if spec.DiscoversSkills() && history.Spec.DiscoversSkills() {
		entry.Skills = skill.CloneRecords(history.Skills)
	}
	if !spec.DiscoversMCPs() {
		return entry
	}
	selection, err := parseSelectedMCPs(spec.MCPSelection)
	if err != nil {
		// Persisted invalid configuration must never broaden the source set.
		return entry
	}
	for id, mcp := range history.Mcps {
		if selection.IncludesSubdir(mcp.Subdir) {
			entry.Mcps[id] = cloneCatalogMcp(mcp)
		}
	}
	return entry
}

func cloneRepositorySpec(spec contracts.RepositorySpec) contracts.RepositorySpec {
	if spec.MCPSelection != nil {
		spec.MCPSelection = &contracts.MCPSelection{MCPIDs: slices.Clone(spec.MCPSelection.MCPIDs)}
	}
	return spec
}

func cloneCatalogMcp(mcp contracts.CatalogMcp) contracts.CatalogMcp {
	mcp.Metadata = contracts.CloneMCPMetadata(mcp.Metadata)
	mcp.Build.BuildArgs = maps.Clone(mcp.Build.BuildArgs)
	mcp.ImageTags = slices.Clone(mcp.ImageTags)
	mcp.Endpoints = slices.Clone(mcp.Endpoints)
	if mcp.Development != nil {
		development := *mcp.Development
		development.StartCommand = slices.Clone(development.StartCommand)
		development.InheritEnv = slices.Clone(development.InheritEnv)
		development.Env = maps.Clone(development.Env)
		mcp.Development = &development
	}
	mcp.Runtime.Env = maps.Clone(mcp.Runtime.Env)
	mcp.Runtime.Endpoints = slices.Clone(mcp.Runtime.Endpoints)
	if mcp.Runtime.Docker != nil {
		docker := *mcp.Runtime.Docker
		docker.Volumes = maps.Clone(docker.Volumes)
		docker.Labels = maps.Clone(docker.Labels)
		if docker.Resources != nil {
			resources := *docker.Resources
			docker.Resources = &resources
		}
		mcp.Runtime.Docker = &docker
	}
	if mcp.Runtime.Autoscaling != nil {
		autoscaling := *mcp.Runtime.Autoscaling
		mcp.Runtime.Autoscaling = &autoscaling
	}
	return mcp
}
