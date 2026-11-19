package local

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/skill"
)

func TestSkillCacheSharesScansAndReturnsIndependentRecords(t *testing.T) {
	var cache skillCache
	var calls atomic.Int32
	scan := func(context.Context) (skillSnapshot, error) {
		calls.Add(1)
		return skillSnapshot{records: []skill.Record{{Skill: contracts.Skill{Name: "review", Metadata: map[string]string{"team": "internal"}}, Files: []contracts.SkillFile{{Path: "SKILL.md"}}, Digests: map[string]string{"SKILL.md": "digest"}}}}, nil
	}
	var group sync.WaitGroup
	for range 20 {
		group.Go(func() {
			records, _, err := cache.load(t.Context(), t.Context(), scan)
			if err != nil || len(records) != 1 {
				t.Errorf("records=%v err=%v", records, err)
				return
			}
			records[0].Skill.Metadata["team"] = "changed"
			records[0].Files[0].Path = "changed"
			records[0].Digests["SKILL.md"] = "changed"
		})
	}
	group.Wait()
	records, _, err := cache.load(t.Context(), t.Context(), scan)
	if err != nil || calls.Load() != 1 || records[0].Skill.Metadata["team"] != "internal" || records[0].Files[0].Path != "SKILL.md" || records[0].Digests["SKILL.md"] != "digest" {
		t.Fatalf("calls=%d records=%v err=%v", calls.Load(), records, err)
	}
	cache.invalidate()
	_, _, _ = cache.load(t.Context(), t.Context(), scan)
	cache.mu.Lock()
	cache.expires = time.Now().Add(-time.Second)
	cache.mu.Unlock()
	_, _, _ = cache.load(t.Context(), t.Context(), scan)
	if calls.Load() != 3 {
		t.Fatalf("refresh/expiry scans=%d, want 3", calls.Load())
	}
}

func TestSkillCacheCancellationDoesNotCancelOtherReaders(t *testing.T) {
	var cache skillCache
	started, release := make(chan struct{}), make(chan struct{})
	scan := func(ctx context.Context) (skillSnapshot, error) {
		close(started)
		<-release
		return skillSnapshot{records: []skill.Record{}}, ctx.Err()
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { _, _, err := cache.load(ctx, t.Context(), scan); done <- err }()
	<-started
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled reader=%v", err)
	}
	close(release)
	if _, _, err := cache.load(t.Context(), t.Context(), scan); err != nil {
		t.Fatalf("other reader=%v", err)
	}
}

func TestSkillCacheDoesNotRetainFailures(t *testing.T) {
	var cache skillCache
	failure := errors.New("scan failed")
	if _, _, err := cache.load(t.Context(), t.Context(), func(context.Context) (skillSnapshot, error) { return skillSnapshot{}, failure }); !errors.Is(err, failure) {
		t.Fatalf("error=%v", err)
	}
	if _, _, err := cache.load(t.Context(), t.Context(), func(context.Context) (skillSnapshot, error) { return skillSnapshot{}, nil }); err != nil {
		t.Fatal(err)
	}
}

func TestSkillRefreshCannotBeOverwrittenByAnOlderScan(t *testing.T) {
	var cache skillCache
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		_, _, _ = cache.load(t.Context(), t.Context(), func(context.Context) (skillSnapshot, error) {
			close(started)
			<-release
			return skillSnapshot{records: []skill.Record{{Body: "old"}}}, nil
		})
	}()
	<-started
	cache.invalidate()
	_, _, err := cache.load(t.Context(), t.Context(), func(context.Context) (skillSnapshot, error) {
		return skillSnapshot{records: []skill.Record{{Body: "new"}}}, nil
	})
	close(release)
	<-done
	if err != nil {
		t.Fatal(err)
	}
	value, fresh, _ := cache.read()
	if !fresh || value.records[0].Body != "new" {
		t.Fatalf("old scan overwrote refreshed snapshot: %v", value)
	}
}

func TestLocalSkillCachedFilesStillVerifyContents(t *testing.T) {
	root := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("SKILL.md", "---\nname: review\ndescription: Review code\n---\n# Review")
	write("guide.md", "first")
	host := New(Options{Directory: root})
	defer host.cancel()
	records, _, err := host.Skills(t.Context())
	if err != nil || len(records) != 1 {
		t.Fatalf("scan=%v %v", records, err)
	}
	first := records[0]
	write("guide.md", "other") // Same size; content verification must not depend on mtime.
	if _, err := host.ReadSkillFile(t.Context(), first.Skill.ID, first.Skill.Commit, "guide.md"); !errors.Is(err, skill.ErrChanged) {
		t.Fatalf("changed cached file=%v", err)
	}
	records, _, err = host.Skills(t.Context())
	if err != nil || records[0].Skill.Commit == first.Skill.Commit {
		t.Fatalf("changed revision=%v %v", records, err)
	}
	write("SKILL.md", "---\nname: review\ndescription: Review code\n---\n# New")
	records, _, err = host.RefreshSkills(t.Context())
	if err != nil || records[0].Body != "# New" {
		t.Fatalf("forced refresh=%v %v", records, err)
	}
}
