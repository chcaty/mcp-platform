package document

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

type fileDocumentBackend[T any] struct {
	path   string
	create func() T
}

func (s *fileDocumentBackend[T]) load(_ context.Context) (T, error) {
	var document T
	if s.path == "" {
		return s.create(), nil
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return s.create(), nil
		}
		return document, err
	}
	if err := json.Unmarshal(data, &document); err != nil {
		return document, err
	}
	return document, nil
}

func (s *fileDocumentBackend[T]) persist(_ context.Context, _ T, value T) error {
	if s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	temporary, err := os.CreateTemp(filepath.Dir(s.path), ".state-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(temporary.Name())
	if _, err := temporary.Write(data); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporary.Name(), s.path)
}

func (s *fileDocumentBackend[T]) validateCollection(string) error { return nil }

func (s *fileDocumentBackend[T]) persistEntity(ctx context.Context, value T, _, _ string, _ statestore.EntityChange) error {
	var zero T
	return s.persist(ctx, zero, value)
}
