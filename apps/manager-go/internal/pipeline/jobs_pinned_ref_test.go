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

func TestRetryUsesResolvedCommitOfOwnedBuild(t *testing.T) {
	commit := strings.Repeat("c", 40)
	for _, tc := range []struct {
		name, repo string
	}{
		{"failed on resolved default branch", "repo"},
		{"foreign child must not supply a revision", "other"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			store := newPipelineTestStore(t)
			builds := newFakePipelineBuilds()
			manager := New(Options{Store: store, Builds: builds})
			manager.PauseWork()
			cleanupPipelineWork(t, manager)
			if _, err := store.Load(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := store.Mutate(ctx, func(d *Document) error {
				d.Pipelines["p"] = Record{Pipeline: contracts.Pipeline{ID: "p", BuildID: "child", RepoID: "repo", McpID: "svc", Phase: contracts.PipelineFailed}}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			builds.jobs["child"] = &contracts.BuildJob{ID: "child", RepoID: tc.repo, McpID: "svc", Commit: commit, Phase: contracts.BuildFailed}
			retry, err := manager.Retry(ctx, "p")
			if tc.repo != "repo" {
				if !errors.Is(err, errChildMismatch) || retry != nil {
					t.Fatalf("foreign child: retry=%+v err=%v", retry, err)
				}
				return
			}
			if err != nil || retry == nil || retry.Ref != commit || retry.BuildID == "child" {
				t.Fatalf("retry=%+v err=%v, want a fresh build of %s", retry, err, commit)
			}
		})
	}
}
