package gitrepo

import (
	"os"
	"path/filepath"
	"strings"
)

// materializedMarker records the commit and selection the worktree currently
// holds.
//
// It lives beside the object store rather than in it: it describes this
// checkout's worktree, not the repository's content. Without it every sync would
// rewrite a whole worktree to reach the state it is already in.
//
// The selection is part of the key, not just the commit: turning mcpSelection on
// or off changes what the worktree must contain while the commit stays the same,
// and a marker keyed on the commit alone would leave the previous selection in
// place.
const materializedMarker = "mcp-materialized"

// markerPath is where a checkout records the commit its worktree holds.
func markerPath(directory string) string {
	return filepath.Join(directory, ".git", materializedMarker)
}

// readMarker returns the commit the worktree was last materialised at.
func readMarker(directory string) (string, error) {
	data, err := os.ReadFile(markerPath(directory))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

// writeMarker records the worktree state the checkout now holds.
func writeMarker(directory, state string) error {
	return os.WriteFile(markerPath(directory), []byte(state+"\n"), 0o644)
}
