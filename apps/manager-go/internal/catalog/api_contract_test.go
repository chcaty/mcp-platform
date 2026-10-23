package catalog

import (
	"context"

	"github.com/mcp-platform/contracts"
)

// The public API is fixed: other packages compile against exactly these
// signatures, so pin them at compile time.
var (
	_ func(Options) *Service                                                 = New
	_ func() string                                                          = PlatformSecretRef
	_ func(ScanOptions) (ScanResult, error)                                  = Scan
	_ func(string, string, contracts.McpRuntimeSpec) []contracts.McpEndpoint = ResolveEndpoints
	_ func(string) ([]DiscoveredSource, error)                               = DiscoverSources
	_ func(context.Context, SourceWatchOptions) (*SourceWatcher, error)      = WatchSources

	_ func(context.Context) error                                                          = (*Service)(nil).Load
	_ func(context.Context) ([]contracts.CatalogEntryView, error)                          = (*Service)(nil).List
	_ func(context.Context, string) (*contracts.CatalogEntryView, error)                   = (*Service)(nil).Get
	_ func(context.Context, string) (*CatalogEntry, error)                                 = (*Service)(nil).Entry
	_ func(context.Context, contracts.RepositorySpec) (*contracts.CatalogEntryView, error) = (*Service)(nil).Put
	_ func(context.Context, string) error                                                  = (*Service)(nil).Remove
	_ func(context.Context, []string) error                                                = (*Service)(nil).Sync
	_ func(string) string                                                                  = (*Service)(nil).CheckoutDirectory
	_ func(context.Context, string, string) (*contracts.CatalogMcp, error)                 = (*Service)(nil).FindMCP
	_ func() error                                                                         = (*SourceWatcher)(nil).Close

	_ = CatalogDocument{Version: 0, Repositories: nil, Checkouts: nil}
	_ = CatalogEntry{Spec: contracts.RepositorySpec{}, Checkout: nil, Mcps: nil, Error: ""}
	_ = Options{Root: "", Store: nil, RepositoryIDPattern: nil}
	_ = ScanOptions{RepoID: "", Commit: "", Root: "", DefaultImageNamespace: ""}
	_ = ScanIssue{Path: "", Message: ""}
	_ = ScanResult{Mcps: nil, Issues: nil}
	_ = DiscoveredSource{ID: "", Directory: "", ManifestPath: "", DisplayName: ""}
	_ = SourceWatchOptions{Root: "", Interval: 0, OnChange: nil}
)
