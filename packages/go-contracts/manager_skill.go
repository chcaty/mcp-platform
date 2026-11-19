package contracts

// Skill is a source-qualified Agent Skill discovered at an immutable commit.
type Skill struct {
	ID            string            `json:"id"`
	Source        string            `json:"source"`
	RepoID        string            `json:"repoId"`
	Path          string            `json:"path"`
	Commit        string            `json:"commit"`
	Name          string            `json:"name"`
	Description   string            `json:"description"`
	License       string            `json:"license,omitempty"`
	Compatibility string            `json:"compatibility,omitempty"`
	AllowedTools  string            `json:"allowedTools,omitempty"`
	Metadata      map[string]string `json:"metadata,omitempty"`
}

type SkillFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

type SkillDetail struct {
	Skill Skill       `json:"skill"`
	Body  string      `json:"body"`
	Files []SkillFile `json:"files"`
}

type SkillFileContent struct {
	Path      string `json:"path"`
	MediaType string `json:"mediaType"`
	Content   string `json:"content"`
	Encoding  string `json:"encoding"`
}

type SkillList struct {
	Items   []Skill               `json:"items"`
	Total   int                   `json:"total"`
	Offset  int                   `json:"offset"`
	Limit   int                   `json:"limit"`
	Sources []string              `json:"sources"`
	Issues  []RepositoryScanIssue `json:"issues,omitempty"`
}
