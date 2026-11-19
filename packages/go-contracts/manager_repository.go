package contracts

// --- Repository ---

// RepositoryAuth is the Git authentication profile of a repository.
type RepositoryAuth string

const (
	RepositoryAuthHTTPSToken RepositoryAuth = "https-token"
	RepositoryAuthSSHKey     RepositoryAuth = "ssh-key"
)

// RepositorySpec is a registered Git repository.
type RepositorySpec struct {
	ID           string         `json:"id"`
	DisplayName  string         `json:"displayName,omitempty"`
	URL          string         `json:"url"`
	Auth         RepositoryAuth `json:"auth"`
	Username     string         `json:"username,omitempty"`
	SecretRef    string         `json:"secretRef,omitempty"`
	Ref          string         `json:"ref"`
	Enabled      bool           `json:"enabled"`
	Content      string         `json:"content,omitempty"`
	MCPSelection *MCPSelection  `json:"mcpSelection,omitempty"`
}

// MCPSelection limits a monorepo checkout and scan to explicitly assigned MCP
// directories. MCP ids are also used as cone-mode sparse-checkout paths.
type MCPSelection struct {
	MCPIDs []string `json:"mcpIds"`
}

// RepositoryCheckout describes the local checkout of a repository.
type RepositoryCheckout struct {
	Directory string                `json:"directory,omitempty"`
	RepoID    string                `json:"repoId,omitempty"`
	Ref       string                `json:"ref,omitempty"`
	Commit    string                `json:"commit,omitempty"`
	SyncedAt  string                `json:"syncedAt,omitempty"`
	Error     string                `json:"error,omitempty"`
	Mcps      []CatalogMcp          `json:"mcps,omitempty"`
	Skills    []Skill               `json:"skills,omitempty"`
	Issues    []RepositoryScanIssue `json:"issues,omitempty"`
}

// RepositoryScanIssue is one problem the repository scan reported back to the
// Manager, with the path inside the repository it refers to.
type RepositoryScanIssue struct {
	Subdir  string `json:"subdir"`
	Message string `json:"message"`
}

// CatalogEntryView is the API view of one registered repository.
type CatalogEntryView struct {
	Spec     RepositorySpec      `json:"spec"`
	Checkout *RepositoryCheckout `json:"checkout,omitempty"`
}
