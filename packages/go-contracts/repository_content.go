package contracts

// Empty content preserves the MCP discovery behavior of existing repositories.
func (s RepositorySpec) DiscoversMCPs() bool {
	return s.Content == "" || s.Content == "mcp" || s.Content == "both"
}

func (s RepositorySpec) DiscoversSkills() bool {
	return s.Content == "skill" || s.Content == "both"
}
