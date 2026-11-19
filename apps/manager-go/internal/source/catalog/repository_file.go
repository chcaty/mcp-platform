package catalog

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/mcp-platform/contracts"
)

// RepositoryFile is the operator-owned source of repository definitions.
type RepositoryFile struct {
	Version      int                        `json:"version"`
	Repositories []contracts.RepositorySpec `json:"repositories"`
}

// ReadRepositoryFile parses a strict JSON document. Credentials remain Secret
// references; the document must never contain a plaintext Git token or key.
func ReadRepositoryFile(path string) (RepositoryFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return RepositoryFile{}, fmt.Errorf("read repositories file: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var file RepositoryFile
	if err := decoder.Decode(&file); err != nil {
		return RepositoryFile{}, fmt.Errorf("decode repositories file: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return RepositoryFile{}, fmt.Errorf("repositories file must contain one JSON document")
	}
	if file.Version != 1 || file.Repositories == nil {
		return RepositoryFile{}, fmt.Errorf("repositories file requires version 1 and a repositories array")
	}
	return file, nil
}

// ApplyDeclared atomically makes the file the authoritative repository list.
// Old checkout directories are deliberately retained: changing a declaration
// must not delete source data that an operator might need to inspect or restore.
func (s *Service) ApplyDeclared(ctx context.Context, specs []contracts.RepositorySpec) error {
	if !s.declared {
		return fmt.Errorf("repository file mode is not enabled")
	}
	next := make(map[string]contracts.RepositorySpec, len(specs))
	for _, spec := range specs {
		normalized, _, err := s.normalizeRepositorySpec(spec)
		if err != nil {
			return fmt.Errorf("repository %q: %w", spec.ID, err)
		}
		if _, exists := next[normalized.ID]; exists {
			return fmt.Errorf("duplicate repository id %q", normalized.ID)
		}
		next[normalized.ID] = normalized
	}
	_, err := s.mutate(ctx, func(document *Document) error {
		document.Repositories = next
		for id := range document.Checkouts {
			spec, exists := next[id]
			if !exists || !spec.Enabled || !sameRepositorySpec(document.Checkouts[id].Spec, spec) {
				delete(document.Checkouts, id)
			}
		}
		return nil
	})
	return err
}

func sameRepositorySpec(left, right contracts.RepositorySpec) bool {
	if left.ID != right.ID || left.URL != right.URL || left.Ref != right.Ref ||
		left.Auth != right.Auth || left.Username != right.Username ||
		left.SecretRef != right.SecretRef || left.Enabled != right.Enabled || left.Content != right.Content {
		return false
	}
	if left.MCPSelection == nil || right.MCPSelection == nil {
		return left.MCPSelection == nil && right.MCPSelection == nil
	}
	if len(left.MCPSelection.MCPIDs) != len(right.MCPSelection.MCPIDs) {
		return false
	}
	for i := range left.MCPSelection.MCPIDs {
		if left.MCPSelection.MCPIDs[i] != right.MCPSelection.MCPIDs[i] {
			return false
		}
	}
	return true
}
