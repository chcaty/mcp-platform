package taskstore

import (
	"context"
	"sync"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/routetarget"
)

// Memory is an in-memory task store for single-node development.
type Memory struct {
	mu      sync.RWMutex
	records map[string]*contracts.TaskRecord
}

// NewMemory creates an in-memory task store.
func NewMemory() *Memory {
	return &Memory{
		records: make(map[string]*contracts.TaskRecord),
	}
}

func taskKey(taskID, sourceServerID string) string {
	return sourceServerID + "\x00" + taskID
}

func (s *Memory) Set(_ context.Context, record *contracts.TaskRecord) error {
	cp, err := cloneTaskRecord(*record)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := taskKey(cp.TaskID, cp.SourceServerID)
	existing, ok := s.records[key]
	if ok && !contracts.IsActiveTaskStatus(existing.Status) {
		return nil // terminal result is authoritative
	}
	s.records[key] = &cp
	return nil
}

func (s *Memory) Get(_ context.Context, taskID, sourceServerID string) (*contracts.TaskRecord, error) {
	s.mu.RLock()
	record, ok := s.records[taskKey(taskID, sourceServerID)]
	if !ok {
		s.mu.RUnlock()
		return nil, nil
	}
	exp, err := time.Parse(time.RFC3339Nano, record.ExpiresAt)
	if err == nil && exp.Before(time.Now()) {
		s.mu.RUnlock()
		return nil, nil // expired
	}
	cp := *record
	s.mu.RUnlock()
	// Published results are immutable; copy the detached snapshot outside the
	// lock so serializing a large result never blocks status updates.
	cloned, err := cloneTaskRecord(cp)
	if err != nil {
		return nil, err
	}
	return &cloned, nil
}

func (s *Memory) UpdateStatus(_ context.Context, taskID, sourceServerID string, update Update) error {
	result, err := cloneTaskRecord(contracts.TaskRecord{Result: update.Result})
	if err != nil {
		return err
	}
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
		record.Result = result.Result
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

func (s *Memory) CountActiveByServer(_ context.Context) (map[string]int, error) {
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

func (s *Memory) CountActiveByPod(_ context.Context) (map[routetarget.Replica]int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	now := time.Now()
	counts := make(map[routetarget.Replica]int)
	for _, r := range s.records {
		if !contracts.IsActiveTaskStatus(r.Status) || r.PodID == "" {
			continue
		}
		exp, err := time.Parse(time.RFC3339Nano, r.ExpiresAt)
		if err == nil && exp.Before(now) {
			continue
		}
		counts[routetarget.Replica{ServerID: r.SourceServerID, PodID: r.PodID}]++
	}
	return counts, nil
}

func (s *Memory) FailTasksOnPods(_ context.Context, sourceServerID string, podIDs []string, departedAt time.Time, errMsg string) (int, error) {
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
		if !contracts.IsActiveTaskStatus(r.Status) || r.SourceServerID != sourceServerID || !targets[r.PodID] {
			continue
		}
		updated, err := time.Parse(time.RFC3339Nano, r.UpdatedAt)
		if err != nil || updated.After(departedAt) {
			continue
		}
		r.Status = contracts.TaskStatusFailed
		r.Error = errMsg
		r.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		failed++
	}
	return failed, nil
}

func (s *Memory) FailTasksForServer(_ context.Context, sourceServerID, errMsg string) (int, error) {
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

func (s *Memory) Cleanup(ctx context.Context) (int, error) {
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

func (s *Memory) Close() error { return nil }

// Shared always reports false: the records live in this process only, so a poll
// served by another Gateway replica finds no record at all.
func (s *Memory) Shared() bool { return false }
