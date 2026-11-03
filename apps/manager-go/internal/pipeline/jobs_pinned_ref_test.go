package pipeline

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

func TestPipelineKeepsReviewedCommitOnRetry(t *testing.T) {
	commit := strings.Repeat("a", 40)
	builds := newFakePipelineBuilds()
	builds.triggerErr = errors.New("builder unavailable")
	manager := New(Options{Store: newPipelineTestStore(t), Builds: builds, PollInterval: time.Millisecond})
	cleanupPipelineWork(t, manager)
	first, err := manager.Trigger(context.Background(), TriggerOptions{RepoID: "repo", McpID: "mcp", Ref: commit})
	if err != nil {
		t.Fatal(err)
	}
	waitForPipelineCondition(t, "pinned build failure", func() bool {
		current, err := manager.Get(context.Background(), first.ID)
		return err == nil && current != nil && current.Phase == contracts.PipelineFailed
	})
	retry, err := manager.Retry(context.Background(), first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if first.Ref != commit || retry.Ref != commit {
		t.Fatalf("reviewed commit changed: first=%q retry=%q", first.Ref, retry.Ref)
	}
}

func TestPipelinePassesReviewedCommitToBuild(t *testing.T) {
	commit := strings.Repeat("b", 40)
	builds := newFakePipelineBuilds()
	manager := New(Options{Store: newPipelineTestStore(t), Builds: builds, PollInterval: time.Millisecond})
	cleanupPipelineWork(t, manager)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := manager.Trigger(ctx, TriggerOptions{RepoID: "repo", McpID: "mcp", Ref: commit}); err != nil {
		t.Fatal(err)
	}
	waitForPipelineCondition(t, "pinned build trigger", func() bool {
		builds.mu.Lock()
		defer builds.mu.Unlock()
		return len(builds.triggered) == 1
	})
	builds.mu.Lock()
	defer builds.mu.Unlock()
	if got := builds.triggered[0].Ref; got != commit {
		t.Fatalf("build source ref = %q, want %q", got, commit)
	}
}
