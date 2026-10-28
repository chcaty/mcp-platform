package source

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/mcp-platform/contracts"
)

// sourceRevisionIgnoredDirectories are never meaningful build inputs for
// update detection; traversing them is expensive and cannot change the digest.
// Build outputs such as dist/build stay included: some Dockerfiles copy them.
var sourceRevisionIgnoredDirectories = map[string]bool{
	".git": true, ".venv": true, ".venv-app": true, ".pnpm-store": true,
	"node_modules": true, "__pycache__": true, ".pytest_cache": true,
	".mypy_cache": true, ".ruff_cache": true, ".next": true, ".cache": true,
	"coverage": true,
}

// sourceRevisionConfig is the manifest part of the persisted source fingerprint.
// Field order is preserved so existing deployments retain comparable revisions.
type sourceRevisionConfig struct {
	Build           contracts.McpBuildSpec   `json:"build"`
	Runtime         contracts.McpRuntimeSpec `json:"runtime"`
	ImageRepository string                   `json:"imageRepository"`
	ImageTags       []string                 `json:"imageTags,omitempty"`
}

// buildContextRevision hashes only the files that can enter this MCP's Docker
// build context, then folds in the effective manifest. The Git checkout
// metadata is deliberately excluded: Docker source checks are about build
// inputs, not history.
func buildContextRevision(directory string, effectiveConfig sourceRevisionConfig) (string, error) {
	digest := sha256.New()
	if err := hashBuildContext(digest, directory, ""); err != nil {
		return "", err
	}
	encoded, err := json.Marshal(effectiveConfig)
	if err != nil {
		return "", err
	}
	// Runtime-only manifest changes also require a redeploy even when the chosen
	// Docker context is a child directory that does not contain the manifest.
	digest.Write([]byte("config\x00"))
	digest.Write(encoded)
	return hex.EncodeToString(digest.Sum(nil)), nil
}

// hashBuildContext walks one build-context directory in name order.
func hashBuildContext(digest hash.Hash, directory, prefix string) error {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return err
	}
	// os.ReadDir already returns entries in filename order.
	for _, entry := range entries {
		name := entry.Name()
		relative := name
		if prefix != "" {
			relative = prefix + "/" + name
		}
		absolute := filepath.Join(directory, name)
		switch {
		case entry.IsDir():
			if sourceRevisionIgnoredDirectories[name] {
				continue
			}
			digest.Write([]byte("d\x00" + relative + "\x00"))
			if err := hashBuildContext(digest, absolute, relative); err != nil {
				return err
			}
		case entry.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(absolute)
			if err != nil {
				return err
			}
			digest.Write([]byte("l\x00" + relative + "\x00" + target + "\x00"))
		case entry.Type().IsRegular():
			digest.Write([]byte("f\x00" + relative + "\x00"))
			file, err := os.Open(absolute)
			if err != nil {
				return err
			}
			// Stream large build assets instead of allocating one buffer per file.
			_, copyErr := io.Copy(digest, file)
			closeErr := file.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
			digest.Write([]byte("\x00"))
		}
	}
	return nil
}
