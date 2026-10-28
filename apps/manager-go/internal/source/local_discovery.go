package source

// LocalDiscovery separates usable services from directories that could not be
// read or validated. An absent service without a failure was explicitly removed.
type LocalDiscovery struct {
	Services []LocalService
	Failures []LocalFailure
}

// LocalFailure identifies a failed source location without inventing an MCP id.
// A manifest boundary hides descendants, including previously discovered MCPs.
type LocalFailure struct {
	Directory         string
	Err               error
	CoversDescendants bool
}
