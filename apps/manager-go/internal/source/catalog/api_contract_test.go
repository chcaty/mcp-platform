package catalog

import (
	"context"

	"github.com/mcp-platform/contracts"
	mcpsource "github.com/mcp-platform/manager/internal/source"
)

// The public API is fixed: other packages compile against exactly these
// signatures, so pin them at compile time.
var (
	_ func(Options) *Service                                                    = New
	_ func() string                                                             = PlatformSecretRef
	_ func(mcpsource.ScanOptions) (mcpsource.ScanResult, error)                 = mcpsource.Scan
	_ func(string, string, contracts.McpRuntimeSpec) []contracts.McpEndpoint    = mcpsource.ResolveEndpoints
	_ func(string) ([]mcpsource.LocalService, error)                            = mcpsource.DiscoverLocal
	_ func(context.Context, mcpsource.WatchOptions) (*mcpsource.Watcher, error) = mcpsource.Watch

	_ func(context.Context) error                                                          = (*Service)(nil).Load
	_ func(context.Context) ([]contracts.CatalogEntryView, error)                          = (*Service)(nil).List
	_ func(context.Context, string) (*contracts.CatalogEntryView, error)                   = (*Service)(nil).Get
	_ func(context.Context, string) (*Entry, error)                                        = (*Service)(nil).Entry
	_ func(context.Context, contracts.RepositorySpec) (*contracts.CatalogEntryView, error) = (*Service)(nil).Put
	_ func(context.Context, string) error                                                  = (*Service)(nil).Remove
	_ func(context.Context, []string) error                                                = (*Service)(nil).Sync
	_ func(string) string                                                                  = (*Service)(nil).CheckoutDirectory
	_ func(context.Context, string, string) (*contracts.CatalogMcp, error)                 = (*Service)(nil).FindMCP
	_ func() error                                                                         = (*mcpsource.Watcher)(nil).Close

	_ = Document{Version: 0, Repositories: nil, Checkouts: nil}
	_ = Entry{Spec: contracts.RepositorySpec{}, Checkout: nil, Mcps: nil, Error: ""}
	_ = Options{Root: "", Store: nil, RepositoryIDPattern: nil}
	_ = mcpsource.ScanOptions{RepoID: "", Commit: "", Root: "", DefaultImageNamespace: ""}
	_ = mcpsource.ScanIssue{Path: "", Message: ""}
	_ = mcpsource.ScanResult{Mcps: nil, Issues: nil}
	_ = mcpsource.LocalService{ID: "", Directory: "", ManifestPath: "", DisplayName: ""}
	_ = mcpsource.WatchOptions{Root: "", Interval: 0, OnChange: nil}
)
