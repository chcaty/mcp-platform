package document

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

type pgDocumentBackend[T any] struct {
	pool      *pgxpool.Pool
	tables    []Table
	seedFile  string
	create    func() T
	normalize func(T) T
}

func (s *pgDocumentBackend[T]) load(ctx context.Context) (T, error) {
	document := s.create()
	pointer := any(&document)
	foundAnyRow := false

	for _, table := range s.tables {
		rows, err := s.pool.Query(ctx, fmt.Sprintf("SELECT id, payload FROM %s", table.Table))
		if err != nil {
			return document, fmt.Errorf("load %s: %w", table.Table, err)
		}
		entities := make(map[string]json.RawMessage)
		for rows.Next() {
			var id string
			var payload []byte
			if err := rows.Scan(&id, &payload); err != nil {
				rows.Close()
				return document, err
			}
			entities[id] = payload
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return document, err
		}
		if len(entities) > 0 {
			foundAnyRow = true
		}
		if err := setCollectionEntities(pointer, table.MapKey, entities); err != nil {
			return document, err
		}
	}

	if !foundAnyRow && s.seedFile != "" {
		// Legacy JSON file present but database empty: import once.
		data, err := os.ReadFile(s.seedFile)
		if err == nil {
			var parsed T
			if err := json.Unmarshal(data, &parsed); err != nil {
				return document, err
			}
			normalized := s.normalize(parsed)
			if err := s.persistDocument(ctx, any(&normalized), map[string]map[string]json.RawMessage{}); err != nil {
				return document, err
			}
			return normalized, nil
		} else if !os.IsNotExist(err) {
			return document, fmt.Errorf("read legacy state seed %s: %w", s.seedFile, err)
		}
	}
	return document, nil
}

// persistDocument upserts the entities whose value changed and deletes the ones
// that disappeared, all in one transaction.
func (s *pgDocumentBackend[T]) persistDocument(ctx context.Context, document any, previous map[string]map[string]json.RawMessage) error {
	after, err := s.collections(document)
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	for _, table := range s.tables {
		before := previous[table.MapKey]
		current := after[table.MapKey]
		for id, payload := range current {
			if existing, ok := before[id]; ok && string(existing) == string(payload) {
				continue
			}
			if _, err := tx.Exec(ctx, fmt.Sprintf(
				`INSERT INTO %s (id, payload, updated_at) VALUES ($1, $2, now())
				 ON CONFLICT (id) DO UPDATE SET payload = EXCLUDED.payload, updated_at = now()`, table.Table),
				id, payload); err != nil {
				return err
			}
		}
		for id := range before {
			if _, ok := current[id]; ok {
				continue
			}
			if _, err := tx.Exec(ctx, fmt.Sprintf("DELETE FROM %s WHERE id = $1", table.Table), id); err != nil {
				return err
			}
		}
	}
	return tx.Commit(ctx)
}

func (s *pgDocumentBackend[T]) collections(document any) (map[string]map[string]json.RawMessage, error) {
	result := make(map[string]map[string]json.RawMessage, len(s.tables))
	for _, table := range s.tables {
		entities, err := collectionEntities(document, table.MapKey)
		if err != nil {
			return nil, err
		}
		result[table.MapKey] = entities
	}
	return result, nil
}

func (s *pgDocumentBackend[T]) persist(ctx context.Context, previous, next T) error {
	before, err := s.collections(&previous)
	if err != nil {
		return err
	}
	return s.persistDocument(ctx, &next, before)
}

func (s *pgDocumentBackend[T]) entityTable(collection string) (string, error) {
	table := ""
	for _, candidate := range s.tables {
		if candidate.MapKey == collection {
			if table != "" {
				return "", fmt.Errorf("multiple PostgreSQL tables for collection %s", collection)
			}
			table = candidate.Table
		}
	}
	if table == "" {
		return "", fmt.Errorf("no PostgreSQL table for collection %s", collection)
	}
	return table, nil
}

func (s *pgDocumentBackend[T]) validateCollection(collection string) error {
	_, err := s.entityTable(collection)
	return err
}

func (s *pgDocumentBackend[T]) persistEntity(ctx context.Context, _ T, collection, id string, change statestore.EntityChange) error {
	table, err := s.entityTable(collection)
	if err != nil {
		return err
	}
	var payload []byte
	if change.Present {
		payload, err = json.Marshal(change.Value)
		if err != nil {
			return err
		}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if change.Present {
		_, err = tx.Exec(ctx, fmt.Sprintf(`INSERT INTO %s (id, payload, updated_at) VALUES ($1, $2, now())
   ON CONFLICT (id) DO UPDATE SET payload = EXCLUDED.payload, updated_at = now()`, table), id, payload)
	} else {
		_, err = tx.Exec(ctx, fmt.Sprintf("DELETE FROM %s WHERE id = $1", table), id)
	}
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}
