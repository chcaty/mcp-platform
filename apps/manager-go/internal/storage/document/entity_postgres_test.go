package document

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

type managerSQLResult struct {
	sql      string
	affected int64
	err      error
}
type managerSQLTrace struct {
	mu      sync.Mutex
	results []managerSQLResult
}
type managerSQLKey struct{}

func (t *managerSQLTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	return context.WithValue(ctx, managerSQLKey{}, data.SQL)
}
func (t *managerSQLTrace) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	sql, _ := ctx.Value(managerSQLKey{}).(string)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.results = append(t.results, managerSQLResult{sql: sql, affected: data.CommandTag.RowsAffected(), err: data.Err})
}
func (t *managerSQLTrace) reset() { t.mu.Lock(); defer t.mu.Unlock(); t.results = nil }
func (t *managerSQLTrace) snapshot() []managerSQLResult {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]managerSQLResult(nil), t.results...)
}
func managerSQLCounts(results []managerSQLResult) (statements, writes int, rows int64) {
	statements = len(results)
	for _, result := range results {
		sql := strings.ToUpper(strings.TrimSpace(result.sql))
		if strings.HasPrefix(sql, "INSERT") || strings.HasPrefix(sql, "DELETE") || strings.HasPrefix(sql, "UPDATE") {
			writes++
			rows += result.affected
		}
	}
	return
}

type managerPGFixture struct {
	store         *Store[entityTestDoc]
	pool          *pgxpool.Pool
	trace         *managerSQLTrace
	schema, table string
}

func managerPostgresFixture(t testing.TB, size int) managerPGFixture {
	t.Helper()
	dsn := os.Getenv("MANAGER_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("MANAGER_TEST_POSTGRES_DSN is not set (use a disposable PostgreSQL database)")
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	trace := &managerSQLTrace{}
	config.ConnConfig.Tracer = trace
	config.ConnConfig.RuntimeParams["client_encoding"] = "UTF8"
	// Count logical executed SQL and server command tags using production's
	// default extended protocol; Parse/Describe protocol frames are not SQL
	// statements and are not reported as database round-trip measurements.
	config.MaxConns = 4
	pool, err := pgxpool.NewWithConfig(context.Background(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	schema := pgx.Identifier{fmt.Sprintf("manager_entity_%d", time.Now().UnixNano())}.Sanitize()
	table := schema + ".entities"
	ctx := context.Background()
	if _, err := pool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Errorf("remove disposable schema: %v", err)
		}
	})
	if _, err := pool.Exec(ctx, "CREATE TABLE "+table+" (id text PRIMARY KEY, payload jsonb NOT NULL, updated_at timestamptz NOT NULL DEFAULT now())"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO "+table+` (id,payload) SELECT 'job-'||lpad(i::text,8,'0'),jsonb_build_object('name','job-'||lpad(i::text,8,'0'),'count',0,'nested',jsonb_build_object('key',jsonb_build_array(repeat('x',256)))) FROM generate_series(0,$1-1) i`, size); err != nil {
		t.Fatal(err)
	}
	create := func() entityTestDoc {
		return entityTestDoc{Version: 1, Items: map[string]entityTestItem{}, Other: map[string]entityTestItem{}}
	}
	store := NewPostgres(pool, []Table{{Table: table, MapKey: "Items"}}, "", create, nil)
	if err := statestore.EnsureLoaded(ctx, store); err != nil {
		t.Fatal(err)
	}
	trace.reset()
	return managerPGFixture{store: store, pool: pool, trace: trace, schema: schema, table: table}
}
func assertManagerSQL(t *testing.T, trace *managerSQLTrace, wantStatements, wantWrites int, wantRows int64) {
	t.Helper()
	results := trace.snapshot()
	statements, writes, rows := managerSQLCounts(results)
	if statements != wantStatements || writes != wantWrites || rows != wantRows {
		t.Fatalf("SQL=%d statements/%d writes/%d affected rows; want %d/%d/%d: %+v", statements, writes, rows, wantStatements, wantWrites, wantRows, results)
	}
	for _, result := range results {
		if result.err != nil {
			t.Fatalf("SQL failed: %s: %v", result.sql, result.err)
		}
	}
}
func TestManagerEntityPostgresStatementsAndRows(t *testing.T) {
	for _, size := range []int{1000, 10000} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			fixture := managerPostgresFixture(t, size)
			store, trace := fixture.store, fixture.trace
			ctx := context.Background()
			id := "job-00000000"
			if _, err := store.Mutate(ctx, func(doc *entityTestDoc) error { item := doc.Items[id]; item.Count++; doc.Items[id] = item; return nil }); err != nil {
				t.Fatal(err)
			}
			assertManagerSQL(t, trace, 3, 1, 1)
			t.Logf("history=%d baseline changed: statements=3 writes=1 affected=1", size)
			trace.reset()
			if _, err := updateEntityTestItem(ctx, store, id, func(item *entityTestItem) (*entityTestItem, error) { item.Count++; return item, nil }); err != nil {
				t.Fatal(err)
			}
			assertManagerSQL(t, trace, 3, 1, 1)
			t.Logf("history=%d entity changed: statements=3 writes=1 affected=1", size)
			trace.reset()
			if _, err := store.Mutate(ctx, func(*entityTestDoc) error { return nil }); err != nil {
				t.Fatal(err)
			}
			assertManagerSQL(t, trace, 2, 0, 0)
			trace.reset()
			if _, err := updateEntityTestItem(ctx, store, id, func(item *entityTestItem) (*entityTestItem, error) { return item, nil }); err != nil {
				t.Fatal(err)
			}
			assertManagerSQL(t, trace, 0, 0, 0)
			t.Logf("history=%d no-op: baseline statements=2; entity statements=0; affected=0", size)
			var stored int
			if err := fixture.pool.QueryRow(ctx, "SELECT (payload->>'count')::int FROM "+fixture.table+" WHERE id=$1", id).Scan(&stored); err != nil || stored != 2 {
				t.Fatalf("durable count=%d %v", stored, err)
			}
			trace.reset()
			if _, err := updateEntityTestItem(ctx, store, id, func(*entityTestItem) (*entityTestItem, error) { return nil, nil }); err != nil {
				t.Fatal(err)
			}
			assertManagerSQL(t, trace, 3, 1, 1)
			trace.reset()
			if _, err := updateEntityTestItem(ctx, store, id, func(*entityTestItem) (*entityTestItem, error) { return nil, nil }); err != nil {
				t.Fatal(err)
			}
			assertManagerSQL(t, trace, 0, 0, 0)
			trace.reset()
			if _, err := updateEntityTestItem(ctx, store, id, func(item *entityTestItem) (*entityTestItem, error) {
				if item != nil {
					t.Fatal("delete survived")
				}
				return &entityTestItem{Name: "recreated", Count: 3}, nil
			}); err != nil {
				t.Fatal(err)
			}
			assertManagerSQL(t, trace, 3, 1, 1)
			backend := store.backend.(*pgDocumentBackend[entityTestDoc])
			fresh := NewPostgres(fixture.pool, backend.tables, "", backend.create, nil)
			reloaded, err := fresh.Load(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if len(reloaded.Items) != size || reloaded.Items[id].Name != "recreated" {
				t.Fatalf("reload count=%d selected=%+v", len(reloaded.Items), reloaded.Items[id])
			}
		})
	}
}
func TestManagerEntityPostgresFailureAtomicity(t *testing.T) {
	fixture := managerPostgresFixture(t, 10)
	store := fixture.store
	ctx := context.Background()
	id := "job-00000000"
	if _, err := fixture.pool.Exec(ctx, "ALTER TABLE "+fixture.table+" ADD CHECK ((payload->>'name') <> 'reject-statement')"); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.pool.Exec(ctx, "CREATE FUNCTION "+fixture.schema+`.reject_commit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.payload->>'name'='reject-commit' THEN RAISE EXCEPTION 'injected commit rejection'; END IF; RETURN NEW; END $$`); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.pool.Exec(ctx, "CREATE CONSTRAINT TRIGGER reject_commit AFTER INSERT OR UPDATE ON "+fixture.table+" DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION "+fixture.schema+".reject_commit()"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"reject-statement", "reject-commit"} {
		t.Run(name, func(t *testing.T) {
			fixture.trace.reset()
			if _, err := updateEntityTestItem(ctx, store, id, func(item *entityTestItem) (*entityTestItem, error) {
				item.Name = name
				item.Nested["key"][0] = "failed"
				return item, nil
			}); err == nil {
				t.Fatal("expected PostgreSQL rejection")
			}
			if got := store.Get().Items[id]; got.Name != id || got.Nested["key"][0] == "failed" {
				t.Fatalf("failure changed cache: %+v", got)
			}
			var durableName string
			if err := fixture.pool.QueryRow(ctx, "SELECT payload->>'name' FROM "+fixture.table+" WHERE id=$1", id).Scan(&durableName); err != nil || durableName != id {
				t.Fatalf("failure changed durable record: %q %v", durableName, err)
			}
			if _, err := updateEntityTestItem(ctx, store, "job-00000001", func(item *entityTestItem) (*entityTestItem, error) { item.Count++; return item, nil }); err != nil {
				t.Fatal(err)
			}
			if err := fixture.pool.QueryRow(ctx, "SELECT payload->>'name' FROM "+fixture.table+" WHERE id=$1", id).Scan(&durableName); err != nil || durableName != id {
				t.Fatalf("later write resurrected failure: %q %v", durableName, err)
			}
		})
	}
}
func TestManagerEntityPostgresConcurrentUpdates(t *testing.T) {
	fixture := managerPostgresFixture(t, 1000)
	ctx := context.Background()
	store := fixture.store
	old, err := store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	for index := 0; index < 4; index++ {
		id := fmt.Sprintf("job-%08d", index)
		workers.Add(1)
		go func() {
			defer workers.Done()
			for n := 0; n < 10; n++ {
				if _, err := updateEntityTestItem(ctx, store, id, func(item *entityTestItem) (*entityTestItem, error) {
					item.Count++
					item.Nested["key"][0] = fmt.Sprint(item.Count)
					return item, nil
				}); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	workers.Add(1)
	go func() {
		defer workers.Done()
		for n := 0; n < 20; n++ {
			if _, err := statestore.ReadProjection(ctx, store, func(doc entityTestDoc) entityTestItem { return doc.Items["job-00000000"] }); err != nil {
				t.Error(err)
			}
		}
	}()
	workers.Wait()
	for index := 0; index < 4; index++ {
		id := fmt.Sprintf("job-%08d", index)
		if store.Get().Items[id].Count != 10 || old.Items[id].Count != 0 {
			t.Fatalf("lost update/stale snapshot changed: %s", id)
		}
		var count int
		if err := fixture.pool.QueryRow(ctx, "SELECT (payload->>'count')::int FROM "+fixture.table+" WHERE id=$1", id).Scan(&count); err != nil || count != 10 {
			t.Fatalf("durable count=%d %v", count, err)
		}
	}
}
