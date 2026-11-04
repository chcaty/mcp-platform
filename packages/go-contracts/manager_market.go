package contracts

// MarketOrigin identifies a catalog source without exposing its credentials or
// host filesystem layout. Commit describes the current source checkout only.
type MarketOrigin struct {
	Type         string `json:"type"`
	RepoID       string `json:"repoId,omitempty"`
	McpID        string `json:"mcpId,omitempty"`
	Subdir       string `json:"subdir,omitempty"`
	Commit       string `json:"commit,omitempty"`
	DeploymentID string `json:"deploymentId,omitempty"`
}

// MarketInstance describes an existing managed deployment. Its fixed revision
// is independent of a repository's current checkout.
type MarketInstance struct {
	ID          string          `json:"id"`
	State       DeploymentState `json:"state"`
	Commit      string          `json:"commit,omitempty"`
	ImageDigest string          `json:"imageDigest,omitempty"`
	ServiceIDs  []string        `json:"serviceIds"`
}

// MarketCapabilities counts distinct names observed through associated routes.
// Known means at least one route has a capability snapshot; counts are not a
// promise about unconnected routes or the repository's current source revision.
type MarketCapabilities struct {
	Known           bool `json:"known"`
	Tools           int  `json:"tools"`
	Apps            int  `json:"apps"`
	PlaygroundTools int  `json:"playgroundTools"`
	Resources       int  `json:"resources"`
	Prompts         int  `json:"prompts"`
}

// MarketService describes one existing route whose source ownership has been
// established. Disconnected routes remain available for diagnostics, while
// capabilities are reported only for a currently connected route.
type MarketService struct {
	ID            string                  `json:"id"`
	ObservedState McpServiceObservedState `json:"observedState"`
	Capabilities  MarketCapabilities      `json:"capabilities"`
}

// MarketEntry is a read-only source listing, not a published software release.
// ID is a stable source-qualified directory key; McpID retains the existing MCP
// business identity and must not be replaced by the directory key in grants.
type MarketEntry struct {
	ID              string             `json:"id"`
	McpID           string             `json:"mcpId"`
	DisplayName     string             `json:"displayName"`
	Metadata        *MCPMetadata       `json:"metadata,omitempty"`
	Origins         []MarketOrigin     `json:"origins"`
	ServiceIDs      []string           `json:"serviceIds"`
	Services        []MarketService    `json:"services"`
	DeploymentCount int                `json:"deploymentCount"`
	Instances       []MarketInstance   `json:"instances"`
	ObservedState   string             `json:"observedState"`
	Capabilities    MarketCapabilities `json:"capabilities"`
	Conflicts       []string           `json:"conflicts"`
}

// MarketList contains a filtered, paged directory and the complete facet
// values available in the current unfiltered source catalog.
type MarketList struct {
	Items      []MarketEntry `json:"items"`
	Total      int           `json:"total"`
	Offset     int           `json:"offset"`
	Limit      int           `json:"limit"`
	Categories []string      `json:"categories"`
	Sources    []string      `json:"sources"`
}
