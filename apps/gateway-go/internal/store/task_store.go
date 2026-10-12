// Package store implements shared state stores for tasks and learned resources.
package store

import (
	"context"
	"sync"
	"time"

	"github.com/mcp-platform/contracts"
)

// TaskStoreUpdate carries fields to update on a task record.
type TaskStoreUpdate struct {
	Status    string
	PodID     string
	Result    any
	Error     string
	ExpiresAt string
}

// TaskStore is the interface for platform-hosted task state.
type TaskStore interface {
	Set(ctx context.Context, record *contracts.TaskRecord) error
	Get(ctx context.Context, taskID, sourceServerID string) (*contracts.TaskRecord, error)
	UpdateStatus(ctx context.Context, taskID, sourceServerID string, update TaskStoreUpdate) error
	CountActiveByServer(ctx context.Context) (map[string]int, error)
	CountActiveByPod(ctx context.Context) (map[string]int, error)
	FailTasksOnPods(ctx context.Context, podIDs []string, errMsg string) (int, error)
	FailTasksForServer(ctx context.Context, sourceServerID, errMsg string) (int, error)
	Cleanup(ctx context.Context) (int, error)
	Close() error
	// Shared reports whether records written by one Gateway replica are visible
	// to every other replica.
	//
	// Cluster-wide task counts and old tokens need shared rows. New tokens carry
	// their replica and storage key, so routing does not depend on row visibility.
	Shared() bool
}

// MemoryTaskStore is an in-memory task store for single-node development.
type MemoryTaskStore struct {
	mu      sync.RWMutex
	records map[string]*contracts.TaskRecord
}

// NewMemoryTaskStore creates an in-memory task store.
func NewMemoryTaskStore() *MemoryTaskStore {
	return &MemoryTaskStore{
		records: make(map[string]*contracts.TaskRecord),
	}
}

func taskKey(taskID, sourceServerID string) string {
	return sourceServerID + "\x00" + taskID
}

func (s *MemoryTaskStore) Set(_ context.Context, record *contracts.TaskRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := taskKey(record.TaskID, record.SourceServerID)
	existing, ok := s.records[key]
	if ok && !contracts.IsActiveTaskStatus(existing.Status) {
		return nil // terminal result is authoritative
	}
	cp := *record
	s.records[key] = &cp
	return nil
}

func (s *MemoryTaskStore) Get(_ context.Context, taskID, sourceServerID string) (*contracts.TaskRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	record, ok := s.records[taskKey(taskID, sourceServerID)]
	if !ok {
		return nil, nil
	}
	exp, err := time.Parse(time.RFC3339Nano, record.ExpiresAt)
	if err == nil && exp.Before(time.Now()) {
		return nil, nil // expired
	}
	cp := *record
	return &cp, nil
}

func (s *MemoryTaskStore) UpdateStatus(_ context.Context, taskID, sourceServerID string, update TaskStoreUpdate) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.records[taskKey(taskID, sourceServerID)]
	if !ok {
		return nil
	}
	if contracts.IsTerminalTaskStatus(record.Status) && contracts.NormalizeTaskStatus(record.Status) != contracts.NormalizeTaskStatus(update.Status) {
		return nil
	}
	record.Status = update.Status
	if update.PodID != "" {
		record.PodID = update.PodID
	}
	if update.Result != nil {
		record.Result = update.Result
	}
	if update.Error != "" {
		record.Error = update.Error
	}
	if update.ExpiresAt != "" {
		record.ExpiresAt = update.ExpiresAt
	}
	record.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	return nil
}

func (s *MemoryTaskStore) CountActiveByServer(_ context.Context) (map[string]int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	now := time.Now()
	counts := make(map[string]int)
	for _, r := range s.records {
		if !contracts.IsActiveTaskStatus(r.Status) {
			continue
		}
		exp, err := time.Parse(time.RFC3339Nano, r.ExpiresAt)
		if err == nil && exp.Before(now) {
			continue
		}
		counts[r.SourceServerID]++
	}
	return counts, nil
}

func (s *MemoryTaskStore) CountActiveByPod(_ context.Context) (map[string]int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	now := time.Now()
	counts := make(map[string]int)
	for _, r := range s.records {
		if !contracts.IsActiveTaskStatus(r.Status) || r.PodID == "" {
			continue
		}
		exp, err := time.Parse(time.RFC3339Nano, r.ExpiresAt)
		if err == nil && exp.Before(now) {
			continue
		}
		counts[r.PodID]++
	}
	return counts, nil
}

func (s *MemoryTaskStore) FailTasksOnPods(_ context.Context, podIDs []string, errMsg string) (int, error) {
	if len(podIDs) == 0 {
		return 0, nil
	}
	targets := make(map[string]bool, len(podIDs))
	for _, id := range podIDs {
		targets[id] = true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	failed := 0
	for _, r := range s.records {
		if !contracts.IsActiveTaskStatus(r.Status) || !targets[r.PodID] {
			continue
		}
		r.Status = contracts.TaskStatusFailed
		r.Error = errMsg
		r.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		failed++
	}
	return failed, nil
}

func (s *MemoryTaskStore) FailTasksForServer(_ context.Context, sourceServerID, errMsg string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	failed := 0
	for _, r := range s.records {
		if !contracts.IsActiveTaskStatus(r.Status) || r.SourceServerID != sourceServerID {
			continue
		}
		r.Status = contracts.TaskStatusFailed
		r.Error = errMsg
		r.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		failed++
	}
	return failed, nil
}

func (s *MemoryTaskStore) Cleanup(ctx context.Context) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	removed := 0
	for key, r := range s.records {
		if err := ctx.Err(); err != nil {
			return removed, err
		}
		if removed >= 500 {
			break
		}
		exp, err := time.Parse(time.RFC3339Nano, r.ExpiresAt)
		if err != nil || exp.Before(now) {
			delete(s.records, key)
			removed++
		}
	}
	return removed, nil
}

func (s *MemoryTaskStore) Close() error { return nil }

// Shared always reports false: the records live in this process only, so a poll
// served by another Gateway replica finds no record at all.
func (s *MemoryTaskStore) Shared() bool { return false }
