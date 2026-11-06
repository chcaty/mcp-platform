// Package taskstore owns Gateway task record persistence.
package taskstore

import (
	"context"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/routetarget"
)

// Update carries fields to update on a task record.
type Update struct {
	Status    string
	PodID     string
	Result    any
	Error     string
	ExpiresAt string
}

// Store is the interface for platform-hosted task state. Results must be JSON
// serializable; accepted writes and returned reads own detached JSON values.
type Store interface {
	Set(ctx context.Context, record *contracts.TaskRecord) error
	// Get returns (nil, nil) for a missing or expired record.
	Get(ctx context.Context, taskID, sourceServerID string) (*contracts.TaskRecord, error)
	UpdateStatus(ctx context.Context, taskID, sourceServerID string, update Update) error
	CountActiveByServer(ctx context.Context) (map[string]int, error)
	CountActiveByPod(ctx context.Context) (map[routetarget.Replica]int, error)
	// A delayed cleanup may only fail rows last observed at or before this departure.
	FailTasksOnPods(ctx context.Context, sourceServerID string, podIDs []string, departedAt time.Time, errMsg string) (int, error)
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
