package build

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"testing"

	"github.com/mcp-platform/contracts"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
)

func TestHistoryPageFiltersBeforePaginationAndDeterministicTies(t *testing.T) {
	store := docstore.NewFile("", func() Document {
		return Document{Jobs: map[string]contracts.BuildJob{
			"5": {ID: "5", RepoID: "other", McpID: "allowed", CreatedAt: "2026"},
			"4": {ID: "4", RepoID: "repo", McpID: "denied", CreatedAt: "2026"},
			"3": {ID: "3", RepoID: "repo", McpID: "allowed", CreatedAt: "2026"},
			"2": {ID: "2", RepoID: "repo", McpID: "allowed", CreatedAt: "2026"},
			"1": {ID: "1", RepoID: "repo", McpID: "allowed", CreatedAt: "2025"},
		}}
	}, nil)
	m := New(Options{Store: store})
	page, err := m.ListPage(context.Background(), "repo", "", 1, 1, func(id string) bool { return id == "allowed" })
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 1 || page[0].ID != "2" {
		t.Fatalf("page=%+v", page)
	}
	job, err := m.Job(context.Background(), "3")
	if err != nil || job == nil {
		t.Fatalf("job=%+v %v", job, err)
	}
	job.McpID = "changed"
	again, _ := m.Job(context.Background(), "3")
	if again.McpID != "allowed" {
		t.Fatal("aliased selected job")
	}
	all, err := m.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, job := range all {
		ids = append(ids, job.ID)
	}
	if !reflect.DeepEqual(ids, []string{"5", "4", "3", "2", "1"}) {
		t.Fatalf("list order=%v", ids)
	}
	empty, err := m.ListPage(context.Background(), "repo", "", 5, 100, nil)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("empty=%+v %v", empty, err)
	}
	for _, params := range [][2]int{{0, 0}, {1001, 0}, {10, -1}, {10, 10001}} {
		if _, err := m.ListPage(context.Background(), "", "", params[0], params[1], nil); err == nil {
			t.Fatalf("accepted %v", params)
		}
	}
}

func TestHistoryPageStopsAuthorizationAfterCancellation(t *testing.T) {
	store := docstore.NewFile("", func() Document {
		return Document{Jobs: map[string]contracts.BuildJob{
			"one":   {ID: "one", McpID: "allowed"},
			"two":   {ID: "two", McpID: "allowed"},
			"three": {ID: "three", McpID: "allowed"},
		}}
	}, nil)
	m := New(Options{Store: store})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	visited := 0
	page, err := m.ListPage(ctx, "", "", 1, 0, func(string) bool {
		visited++
		cancel()
		return true
	})
	if !errors.Is(err, context.Canceled) || page != nil || visited != 1 {
		t.Fatalf("canceled page=%+v err=%v visited=%d", page, err, visited)
	}
}
func BenchmarkHistoryRead(b *testing.B) {
	for _, size := range []int{1000, 10000, 100000} {
		b.Run(fmt.Sprintf("%d", size), func(b *testing.B) {
			jobs := make(map[string]contracts.BuildJob, size)
			for i := 0; i < size; i++ {
				id := fmt.Sprintf("job-%09d", i)
				jobs[id] = contracts.BuildJob{ID: id, RepoID: fmt.Sprintf("repo-%d", i%10), McpID: "mcp", CreatedAt: fmt.Sprintf("%09d", i), ImageRepository: "registry.example.test/mcp", Tag: "latest", Phase: contracts.BuildDone}
			}
			store := docstore.NewFile("", func() Document { return Document{Jobs: jobs} }, nil)
			m := New(Options{Store: store})
			ctx := context.Background()
			if _, err := store.Load(ctx); err != nil {
				b.Fatal(err)
			}
			b.Run("baseline_get", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if store.Get().Jobs["job-000000000"].ID == "" {
						b.Fatal("missing")
					}
				}
			})
			b.Run("projected_get", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if job, err := m.Job(ctx, "job-000000000"); err != nil || job == nil {
						b.Fatalf("job %v", err)
					}
				}
			})
			b.Run("baseline_list", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					document := store.Get()
					items := make([]contracts.BuildJob, 0, len(document.Jobs))
					for _, job := range document.Jobs {
						items = append(items, job)
					}
					sortJobs(items)
				}
			})
			b.Run("filtered_page_50", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					page, err := m.ListPage(ctx, "repo-0", "", 50, 0, nil)
					if err != nil || len(page) != 50 {
						b.Fatalf("page %v", err)
					}
				}
			})
		})
	}
}

func sortJobs(jobs []contracts.BuildJob) {
	sort.Slice(jobs, func(i, j int) bool { return newerJob(jobs[i], jobs[j]) })
}
