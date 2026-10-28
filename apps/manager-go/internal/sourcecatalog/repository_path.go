package sourcecatalog

import (
	"fmt"
	"path/filepath"
	"strings"
)

// removalDirectory validates both the repository identifier and the lexical
// filesystem boundary before either catalog state or a checkout is removed.
func (s *Service) removalDirectory(repoID string) (string, error) {
	if !s.idPattern.MatchString(repoID) || repoID == "" || repoID == "." || repoID == ".." || strings.ContainsAny(repoID, `/\`) || filepath.IsAbs(repoID) {
		return "", &RepositorySpecError{Field: "id", Reason: "must be a single repository directory name matching " + s.idPattern.String()}
	}
	if strings.TrimSpace(s.root) == "" {
		return "", fmt.Errorf("catalog: checkout root is not configured")
	}
	root, err := filepath.Abs(s.root)
	if err != nil {
		return "", fmt.Errorf("resolve checkout root: %w", err)
	}
	directory := filepath.Join(root, repoID)
	relative, err := filepath.Rel(root, directory)
	if err != nil || relative == "." || !filepath.IsLocal(relative) {
		return "", &RepositorySpecError{Field: "id", Reason: "checkout must remain below the repository root"}
	}
	return directory, nil
}
