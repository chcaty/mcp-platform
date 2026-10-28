package document

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

func entityBenchmarkDocument(size int) entityTestDoc {
	document := entityTestDoc{Version: 1, Items: make(map[string]entityTestItem, size), Other: map[string]entityTestItem{}}
	for n := 0; n < size; n++ {
		id := fmt.Sprintf("job-%08d", n)
		document.Items[id] = entityTestItem{Name: id, Nested: map[string][]string{"key": {strings.Repeat("x", 256)}}}
	}
	return document
}
func benchmarkEntityMutation(b *testing.B, store *Store[entityTestDoc], optimized bool) {
	b.Helper()
	ctx := context.Background()
	id := "job-00000000"
	b.ReportAllocs()
	for b.Loop() {
		var err error
		if optimized {
			_, err = updateEntityTestItem(ctx, store, id, func(item *entityTestItem) (*entityTestItem, error) { item.Count++; return item, nil })
		} else {
			_, err = store.Mutate(ctx, func(doc *entityTestDoc) error { item := doc.Items[id]; item.Count++; doc.Items[id] = item; return nil })
		}
		if err != nil {
			b.Fatal(err)
		}
	}
}
func BenchmarkDocumentMutation(b *testing.B) {
	for _, backend := range []string{"Memory", "JSON"} {
		b.Run(backend, func(b *testing.B) {
			for _, size := range []int{1000, 10000, 100000} {
				b.Run(fmt.Sprint(size), func(b *testing.B) {
					for _, optimized := range []bool{false, true} {
						name := "bulk"
						if optimized {
							name = "entity"
						}
						b.Run(name, func(b *testing.B) {
							document := entityBenchmarkDocument(size)
							path := ""
							if backend == "JSON" {
								path = filepath.Join(b.TempDir(), "state.json")
							}
							store := NewFile(path, func() entityTestDoc { return document }, nil)
							if err := statestore.EnsureLoaded(context.Background(), store); err != nil {
								b.Fatal(err)
							}
							benchmarkEntityMutation(b, store, optimized)
						})
					}
				})
			}
		})
	}
}
func BenchmarkPostgresEntityMutation(b *testing.B) {
	for _, size := range []int{1000, 10000, 100000} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			fixture := managerPostgresFixture(b, size)
			for _, optimized := range []bool{false, true} {
				name := "bulk"
				if optimized {
					name = "entity"
				}
				b.Run(name, func(b *testing.B) {
					fixture.trace.reset()
					benchmarkEntityMutation(b, fixture.store, optimized)
					statements, _, rows := managerSQLCounts(fixture.trace.snapshot())
					b.ReportMetric(float64(statements)/float64(b.N), "sql/op")
					b.ReportMetric(float64(rows)/float64(b.N), "rows/op")
				})
			}
		})
	}
}
