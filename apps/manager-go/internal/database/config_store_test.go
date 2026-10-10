package database

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mcp-platform/contracts"
)

// ---------------------------------------------------------------------------
// fakePG: a minimal in-memory PostgreSQL server.
//
// The stores under test talk to PostgreSQL through *pgxpool.Pool, which is a
// concrete type with no injection point, so the only way to exercise the
// database paths without a live server is to speak the wire protocol. This fake
// accepts pgx connections over an in-memory pipe (net.Pipe — no sockets, no
// network) and answers the handful of statements the stores issue.
//
// It runs the client in pgx.QueryExecModeSimpleProtocol mode, so every
// statement arrives as one Query ('Q') message with the arguments interpolated
// by pgx's own sanitizer (a []byte argument becomes the bytea literal
// '\x<hex>'). That keeps the fake to a few message types while still running the
// production Go code unchanged.
// ---------------------------------------------------------------------------

type fakePG struct {
	mu     sync.Mutex
	config []byte // mcp_platform.platform_config.payload (the shared column)
	// legacyConfig seeds the `config` column an earlier Go build used, so the
	// compatibility read can be exercised.
	legacyConfig []byte
	tables       map[string]map[string][]byte // table -> id -> jsonb payload
	queries      []string                     // every statement received, in order
	fail         error                        // when set, every statement fails
	failReads    error                        // reads fail while writes remain available
}

func newFakePG() *fakePG {
	return &fakePG{tables: map[string]map[string][]byte{}}
}

// pool returns a pgx pool whose every connection dials the fake server.
func (f *fakePG) pool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	// An IP literal host keeps pgconn from resolving a name before DialFunc is
	// called; DialFunc itself never opens a socket.
	config, err := pgxpool.ParseConfig("postgres://mcp:mcp@127.0.0.1:5432/mcp_platform?sslmode=disable")
	if err != nil {
		t.Fatalf("parse pool config: %v", err)
	}
	config.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	config.ConnConfig.DialFunc = func(_ context.Context, _, _ string) (net.Conn, error) {
		client, server := net.Pipe()
		go f.serve(server)
		return client, nil
	}
	config.MaxConns = 16
	pool, err := pgxpool.NewWithConfig(context.Background(), config)
	if err != nil {
		t.Fatalf("create fake pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// db returns the *DB wrapper the stores expect.
func (f *fakePG) db(t *testing.T) *DB {
	t.Helper()
	return &DB{Pool: f.pool(t)}
}

func (f *fakePG) recorded() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.queries...)
}

func (f *fakePG) storedConfig() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]byte(nil), f.config...)
}

func (f *fakePG) setConfig(payload []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.config = append([]byte(nil), payload...)
}

// setLegacyConfig seeds the `config` column an earlier Go build wrote, so the
// compatibility read can be exercised.
func (f *fakePG) setLegacyConfig(payload []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.legacyConfig = append([]byte(nil), payload...)
}

func (f *fakePG) seed(table, id string, payload []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.tables[table] == nil {
		f.tables[table] = map[string][]byte{}
	}
	f.tables[table][id] = append([]byte(nil), payload...)
}

// --- wire protocol ---

func (f *fakePG) serve(conn net.Conn) {
	defer conn.Close()
	reader := bufio.NewReader(conn)

	// StartupMessage, possibly preceded by SSLRequest / GSSENCRequest.
	for {
		header := make([]byte, 4)
		if _, err := io.ReadFull(reader, header); err != nil {
			return
		}
		length := int(binary.BigEndian.Uint32(header))
		if length < 8 || length > 1<<20 {
			return
		}
		body := make([]byte, length-4)
		if _, err := io.ReadFull(reader, body); err != nil {
			return
		}
		code := binary.BigEndian.Uint32(body[:4])
		if code == 80877103 || code == 80877104 { // SSLRequest, GSSENCRequest
			if _, err := conn.Write([]byte{'N'}); err != nil {
				return
			}
			continue
		}
		break
	}

	if err := f.sendStartup(conn); err != nil {
		return
	}

	for {
		messageType, err := reader.ReadByte()
		if err != nil {
			return
		}
		header := make([]byte, 4)
		if _, err := io.ReadFull(reader, header); err != nil {
			return
		}
		length := int(binary.BigEndian.Uint32(header))
		if length < 4 || length > 1<<22 {
			return
		}
		body := make([]byte, length-4)
		if _, err := io.ReadFull(reader, body); err != nil {
			return
		}
		switch messageType {
		case 'Q':
			if err := f.answer(conn, strings.TrimRight(string(body), "\x00")); err != nil {
				return
			}
		case 'X': // Terminate
			return
		case 'H', 'S': // Flush, Sync: nothing to answer
		default:
			// The extended protocol is not used in SimpleProtocol mode.
		}
	}
}

func (f *fakePG) sendStartup(conn net.Conn) error {
	var out []byte
	out = append(out, pgMessage('R', int32Body(0))...) // AuthenticationOk
	for _, status := range [][2]string{
		{"server_version", "15.0"},
		{"client_encoding", "UTF8"},
		{"standard_conforming_strings", "on"},
		{"integer_datetimes", "on"},
		{"TimeZone", "UTC"},
		{"DateStyle", "ISO, MDY"},
	} {
		out = append(out, pgMessage('S', append(cstringBytes(status[0]), cstringBytes(status[1])...))...)
	}
	// BackendKeyData carries a process id and a secret key (two int32 values).
	backendKey := append(int32Body(1234), int32Body(5678)...)
	out = append(out, pgMessage('K', backendKey)...)
	out = append(out, pgMessage('Z', []byte{'I'})...) // ReadyForQuery
	_, err := conn.Write(out)
	return err
}

func (f *fakePG) answer(conn net.Conn, query string) error {
	columns, rows, tag, err := f.plan(query)
	if err != nil {
		if _, writeErr := conn.Write(pgMessage('E', errorBody(err))); writeErr != nil {
			return writeErr
		}
		_, writeErr := conn.Write(pgMessage('Z', []byte{'I'}))
		return writeErr
	}

	var out []byte
	if columns != nil {
		out = append(out, pgMessage('T', rowDescription(columns))...)
		for _, row := range rows {
			out = append(out, pgMessage('D', dataRow(row))...)
		}
	}
	out = append(out, pgMessage('C', cstringBytes(tag))...)
	out = append(out, pgMessage('Z', []byte{'I'})...)
	_, err = conn.Write(out)
	return err
}

var (
	selectPayloadSQL = regexp.MustCompile(`(?is)^select\s+payload\s+from\s+mcp_platform\.platform_config\b`)
	selectConfigSQL  = regexp.MustCompile(`(?is)^select\s+config\s+from\s+mcp_platform\.platform_config\b`)
	selectRowsSQL    = regexp.MustCompile(`(?is)^select\s+id,\s*payload\s+from\s+([A-Za-z_][\w.]*)`)
	insertConfigSQL  = regexp.MustCompile(`(?is)^insert\s+into\s+mcp_platform\.platform_config\b`)
	insertRowsSQL    = regexp.MustCompile(`(?is)^insert\s+into\s+([A-Za-z_][\w.]*)\s*\(\s*id\s*,\s*payload`)
	deleteRowsSQL    = regexp.MustCompile(`(?is)^delete\s+from\s+([A-Za-z_][\w.]*)\s+where\s+id\s*=\s*'((?:[^']|'')*)'`)
	insertIDSQL      = regexp.MustCompile(`(?is)values\s*\(\s*'((?:[^']|'')*)'`)
	byteaLiteral     = regexp.MustCompile(`'\\x([0-9a-fA-F]*)'`)
	sqlStringLiteral = regexp.MustCompile(`'((?:[^']|'')*)'`)
)

// firstQueryContaining returns the first recorded statement containing the
// fragment, or "" when none does.
func firstQueryContaining(queries []string, fragment string) string {
	for _, query := range queries {
		if strings.Contains(strings.ToLower(query), fragment) {
			return query
		}
	}
	return ""
}

// pgColumn describes one result column the fake sends back.
type pgColumn struct {
	name   string
	oid    uint32
	format int16
}

// plan applies the statement to the fake's state and returns the rows to send.
func (f *fakePG) plan(query string) ([]pgColumn, [][][]byte, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, query)
	if f.fail != nil {
		return nil, nil, "", f.fail
	}

	normalized := strings.Join(strings.Fields(query), " ")
	lower := strings.ToLower(normalized)
	if f.failReads != nil && strings.HasPrefix(lower, "select") {
		return nil, nil, "", f.failReads
	}
	switch {
	case lower == "begin" || lower == "commit" || lower == "rollback":
		return nil, nil, strings.ToUpper(lower), nil

	case selectPayloadSQL.MatchString(normalized):
		columns := []pgColumn{{name: "payload", oid: 17, format: 1}} // bytea, binary
		if len(f.config) == 0 {
			return columns, nil, "SELECT 0", nil
		}
		return columns, [][][]byte{{f.config}}, "SELECT 1", nil

	case selectConfigSQL.MatchString(normalized):
		// The legacy column only exists on a database an earlier Go build
		// created. Unless a test seeds it, the schema has no such column and the
		// lookup finds nothing.
		columns := []pgColumn{{name: "config", oid: 17, format: 1}} // bytea, binary
		if len(f.legacyConfig) == 0 {
			return columns, nil, "SELECT 0", nil
		}
		return columns, [][][]byte{{f.legacyConfig}}, "SELECT 1", nil

	case selectRowsSQL.MatchString(normalized):
		table := selectRowsSQL.FindStringSubmatch(normalized)[1]
		ids := make([]string, 0, len(f.tables[table]))
		for id := range f.tables[table] {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		rows := make([][][]byte, 0, len(ids))
		for _, id := range ids {
			rows = append(rows, [][]byte{[]byte(id), f.tables[table][id]})
		}
		columns := []pgColumn{
			{name: "id", oid: 25, format: 0},      // text
			{name: "payload", oid: 17, format: 1}, // bytea, binary
		}
		return columns, rows, fmt.Sprintf("SELECT %d", len(rows)), nil

	case insertConfigSQL.MatchString(normalized):
		payload, err := byteaPayload(normalized)
		if err != nil {
			return nil, nil, "", err
		}
		f.config = payload
		return nil, nil, "INSERT 0 1", nil

	case insertRowsSQL.MatchString(normalized):
		table := insertRowsSQL.FindStringSubmatch(normalized)[1]
		idMatch := insertIDSQL.FindStringSubmatch(normalized)
		if idMatch == nil {
			return nil, nil, "", errors.New("fake pg: no id literal in insert")
		}
		payload, err := byteaPayload(normalized)
		if err != nil {
			return nil, nil, "", err
		}
		if f.tables[table] == nil {
			f.tables[table] = map[string][]byte{}
		}
		f.tables[table][unescapeSQLLiteral(idMatch[1])] = payload
		return nil, nil, "INSERT 0 1", nil

	case deleteRowsSQL.MatchString(normalized):
		match := deleteRowsSQL.FindStringSubmatch(normalized)
		delete(f.tables[match[1]], unescapeSQLLiteral(match[2]))
		return nil, nil, "DELETE 1", nil

	case strings.HasPrefix(lower, "select"), lower == ";", lower == "":
		return nil, nil, "SELECT 0", nil
	}
	return nil, nil, "OK", nil
}

func TestConfigStoreReadFailureDoesNotInitializeDefaults(t *testing.T) {
	fake := newFakePG()
	original := []byte(`{"mcpServers":{"protected":{"url":"http://protected/mcp"}},"accessGrants":[]}`)
	fake.setConfig(original)
	fake.failReads = errors.New("injected read outage")
	store := NewConfigStore(fake.db(t))
	if _, err := store.Load(context.Background()); err == nil {
		t.Fatal("read failure was treated as initialization")
	}
	if string(fake.storedConfig()) != string(original) {
		t.Fatal("read failure overwrote persisted configuration")
	}
	if got := firstQueryContaining(fake.recorded(), "insert into"); got != "" {
		t.Fatalf("unexpected write after failed read: %s", got)
	}
}

// byteaPayload extracts the JSON payload the client embedded in the statement.
//
// pgx renders a parameter in SimpleProtocol according to its dynamic Go type,
// and both renderings reach the same jsonb column legitimately:
//
//   - a []byte (e.g. config_store.go's json.Marshal result) becomes a bytea
//     literal '\x7b22...' and is accepted for a jsonb column;
//   - a json.RawMessage (state_store.go's per-entity payload) falls through
//     pgx's default renderer and becomes a plain SQL string literal holding the
//     JSON text.
//
// The fake therefore accepts either form rather than pinning one, because both
// are valid against the real column type. Bytea is preferred when present;
// otherwise the payload is the LAST string literal in the statement (the first
// one is the id).
func byteaPayload(query string) ([]byte, error) {
	if match := byteaLiteral.FindStringSubmatch(query); match != nil {
		return hex.DecodeString(match[1])
	}
	matches := sqlStringLiteral.FindAllStringSubmatch(query, -1)
	if len(matches) == 0 {
		return nil, fmt.Errorf("fake pg: no payload literal in %q", query)
	}
	return []byte(unescapeSQLLiteral(matches[len(matches)-1][1])), nil
}

func unescapeSQLLiteral(value string) string {
	return strings.ReplaceAll(value, "''", "'")
}

func pgMessage(messageType byte, body []byte) []byte {
	out := make([]byte, 0, len(body)+5)
	out = append(out, messageType)
	out = binary.BigEndian.AppendUint32(out, uint32(len(body)+4))
	return append(out, body...)
}

func int32Body(value int32) []byte {
	return binary.BigEndian.AppendUint32(nil, uint32(value))
}

func cstringBytes(value string) []byte {
	return append([]byte(value), 0)
}

func rowDescription(columns []pgColumn) []byte {
	body := binary.BigEndian.AppendUint16(nil, uint16(len(columns)))
	for _, column := range columns {
		body = append(body, cstringBytes(column.name)...)
		body = binary.BigEndian.AppendUint32(body, 0)          // table OID
		body = binary.BigEndian.AppendUint16(body, 0)          // column attribute number
		body = binary.BigEndian.AppendUint32(body, column.oid) // type OID
		body = binary.BigEndian.AppendUint16(body, ^uint16(0)) // type length: variable
		body = binary.BigEndian.AppendUint32(body, ^uint32(0)) // type modifier
		body = binary.BigEndian.AppendUint16(body, uint16(column.format))
	}
	return body
}

func dataRow(values [][]byte) []byte {
	body := binary.BigEndian.AppendUint16(nil, uint16(len(values)))
	for _, value := range values {
		body = binary.BigEndian.AppendUint32(body, uint32(len(value)))
		body = append(body, value...)
	}
	return body
}

func errorBody(err error) []byte {
	var body []byte
	body = append(body, 'S')
	body = append(body, cstringBytes("ERROR")...)
	body = append(body, 'C')
	body = append(body, cstringBytes("42P01")...)
	body = append(body, 'M')
	body = append(body, cstringBytes(err.Error())...)
	return append(body, 0)
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func newFakeConfigStore(t *testing.T) (*ConfigStore, *fakePG) {
	t.Helper()
	fake := newFakePG()
	return NewConfigStore(fake.db(t)), fake
}

func mustLoadConfig(t *testing.T, store *ConfigStore) *contracts.PlatformConfig {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	config, err := store.Load(ctx)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if config == nil {
		t.Fatal("Load returned a nil config")
	}
	return config
}

func mustSetServer(t *testing.T, store *ConfigStore, id string, server contracts.McpServerConfig) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := store.SetServer(ctx, id, server); err != nil {
		t.Fatalf("SetServer(%q): %v", id, err)
	}
}

func testServer(displayName string) contracts.McpServerConfig {
	return contracts.McpServerConfig{
		DisplayName: displayName,
		Transport:   "http",
		URL:         "http://" + strings.ToLower(displayName) + ".mcp.svc:8080",
		Enabled:     true,
		Expose:      true,
	}
}

// lastPersistedConfig decodes the platform_config payload of the most recent
// write, i.e. exactly the bytes the store sent to PostgreSQL.
func lastPersistedConfig(t *testing.T, fake *fakePG) *contracts.PlatformConfig {
	t.Helper()
	payload := fake.storedConfig()
	if len(payload) == 0 {
		t.Fatal("no platform_config row was written")
	}
	var config contracts.PlatformConfig
	if err := json.Unmarshal(payload, &config); err != nil {
		t.Fatalf("persisted payload is not valid JSON: %v (%s)", err, payload)
	}
	return &config
}

// ---------------------------------------------------------------------------
// ConfigStore: defaults and loading
// ---------------------------------------------------------------------------

// TestConfigStoreGetReturnsNonNilDefault covers the in-memory default before any
// load: Get must never return nil, and every map/slice must be usable.
func TestConfigStoreGetReturnsNonNilDefault(t *testing.T) {
	store := NewConfigStore(nil) // no database: only the in-memory default is reachable

	config := store.Get()
	if config == nil {
		t.Fatal("Get returned nil before Load")
	}
	if config.MCPServers == nil {
		t.Error("default config has a nil MCPServers map")
	}
	if config.DownstreamAuth == nil {
		t.Error("default config has a nil DownstreamAuth map")
	}
	if len(config.AccessGrants) != 1 {
		t.Fatalf("default accessGrants = %d entries, want 1", len(config.AccessGrants))
	}
	grant := config.AccessGrants[0]
	if grant.SubjectType != "authenticated" || grant.SubjectID != "*" || grant.ServerID != "*" {
		t.Errorf("unexpected default grant: %+v", grant)
	}
	if len(grant.Actions) != 2 || grant.Actions[0] != "discover" || grant.Actions[1] != "call" {
		t.Errorf("unexpected default grant actions: %v", grant.Actions)
	}
	want := contracts.ClaimMapping{
		Username: "preferred_username",
		Email:    "email",
		TenantID: "tenant_id",
		Groups:   "groups",
		Roles:    "realm_access.roles",
	}
	if config.ClaimMapping != want {
		t.Errorf("default claimMapping = %+v, want %+v", config.ClaimMapping, want)
	}

	// The default is built per call, so mutating one result cannot leak into the
	// next (this is the behaviour TS `get()` guarantees with structuredClone).
	config.MCPServers["injected"] = testServer("Injected")
	if _, present := store.Get().MCPServers["injected"]; present {
		t.Error("a mutation of the returned default leaked into the store")
	}
}

// TestConfigStoreLoadCreatesDefaultWhenNoRow mirrors config-store.ts:30-50: an
// empty platform_config table makes Load persist the default and return it.
func TestConfigStoreLoadCreatesDefaultWhenNoRow(t *testing.T) {
	store, fake := newFakeConfigStore(t)

	config := mustLoadConfig(t, store)
	if len(config.MCPServers) != 0 || len(config.AccessGrants) != 1 {
		t.Errorf("unexpected default config: %+v", config)
	}

	queries := fake.recorded()
	if len(queries) == 0 || !strings.HasPrefix(strings.ToUpper(strings.TrimSpace(queries[0])), "SELECT") {
		t.Fatalf("expected a SELECT first, got %v", queries)
	}
	insert := firstQueryContaining(queries, "insert into mcp_platform.platform_config")
	if insert == "" {
		t.Fatalf("expected the default config to be persisted, got %v", queries)
	}
	if !strings.Contains(insert, "ON CONFLICT (id) DO UPDATE") {
		t.Errorf("default save must upsert, got %q", insert)
	}
	if !strings.Contains(insert, "payload") || strings.Contains(insert, "(id, config,") {
		t.Errorf("default save must write the shared `payload` column, got %q", insert)
	}

	persisted := lastPersistedConfig(t, fake)
	if len(persisted.AccessGrants) != 1 || persisted.AccessGrants[0].SubjectType != "authenticated" {
		t.Errorf("persisted default is wrong: %+v", persisted)
	}

	// A second Load on a fresh store reads the row back.
	reloaded := NewConfigStore(fake.db(t))
	if got := mustLoadConfig(t, reloaded); len(got.AccessGrants) != 1 {
		t.Errorf("reloaded config lost the default grants: %+v", got)
	}
}

// TestConfigStoreLoadReadsExistingRow checks the row path, including the nil-map
// normalisation Load performs (config_store.go:45-50).
func TestConfigStoreLoadReadsExistingRow(t *testing.T) {
	fake := newFakePG()
	fake.setConfig([]byte(`{
		"mcpServers": {"weather": {"displayName":"Weather","transport":"http","url":"http://w:8080","enabled":true,"expose":true}},
		"downstreamAuth": {"weather": {"type":"bearer","secretRef":"env:WEATHER_TOKEN"}},
		"accessGrants": [{"subjectType":"user","subjectId":"u1","serverId":"weather","actions":["call"]}],
		"claimMapping": {"username":"preferred_username","email":"email","tenantId":"tenant_id","groups":"groups","roles":"roles"}
	}`))
	store := NewConfigStore(fake.db(t))

	config := mustLoadConfig(t, store)
	if len(config.MCPServers) != 1 || config.MCPServers["weather"].DisplayName != "Weather" {
		t.Errorf("mcpServers not loaded: %+v", config.MCPServers)
	}
	if config.MCPServers["weather"].Transport != "http" || !config.MCPServers["weather"].Enabled {
		t.Errorf("server fields not loaded: %+v", config.MCPServers["weather"])
	}
	if auth := config.DownstreamAuth["weather"]; auth == nil || auth.Type != "bearer" || auth.SecretRef != "env:WEATHER_TOKEN" {
		t.Errorf("downstreamAuth not loaded: %+v", config.DownstreamAuth)
	}
	if len(config.AccessGrants) != 1 || config.AccessGrants[0].SubjectID != "u1" {
		t.Errorf("accessGrants not loaded: %+v", config.AccessGrants)
	}
	// Reading an existing row must not write.
	for _, query := range fake.recorded() {
		if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(query)), "INSERT") {
			t.Errorf("Load rewrote an existing row: %q", query)
		}
	}

	// A row without the optional maps must be normalised to empty, not nil.
	fake.setConfig([]byte(`{"accessGrants":[],"claimMapping":{"username":"u","email":"e","tenantId":"t","groups":"g","roles":"r"}}`))
	sparse := NewConfigStore(fake.db(t))
	sparseConfig := mustLoadConfig(t, sparse)
	if sparseConfig.MCPServers == nil {
		t.Error("Load left MCPServers nil for a row without the key")
	}
	if sparseConfig.DownstreamAuth == nil {
		t.Error("Load left DownstreamAuth nil for a row without the key")
	}
}

// ---------------------------------------------------------------------------
// ConfigStore: CRUD
// ---------------------------------------------------------------------------

// TestConfigStoreSetServerInsertThenUpdate covers the insert/update pair and
// asserts that a second write for the same id does not disturb other entities.
func TestConfigStoreSetServerInsertThenUpdate(t *testing.T) {
	store, fake := newFakeConfigStore(t)
	mustLoadConfig(t, store)
	// Load itself persists the default row; count only the writes that follow.
	afterLoad := len(fake.recorded())

	mustSetServer(t, store, "weather", testServer("Weather"))
	mustSetServer(t, store, "github", testServer("GitHub"))

	config := store.Get()
	if len(config.MCPServers) != 2 {
		t.Fatalf("expected 2 servers, got %+v", config.MCPServers)
	}
	if config.MCPServers["weather"].DisplayName != "Weather" {
		t.Errorf("weather not stored: %+v", config.MCPServers["weather"])
	}

	// Update: only the named entity changes.
	updated := testServer("Weather v2")
	updated.Headers = map[string]string{"X-Tenant": "acme"}
	mustSetServer(t, store, "weather", updated)

	config = store.Get()
	if got := config.MCPServers["weather"].DisplayName; got != "Weather v2" {
		t.Errorf("update did not land: %q", got)
	}
	if got := config.MCPServers["weather"].Headers["X-Tenant"]; got != "acme" {
		t.Errorf("update lost headers: %q", got)
	}
	if len(config.MCPServers) != 2 {
		t.Errorf("update changed the entity count: %+v", config.MCPServers)
	}
	if got := config.MCPServers["github"].DisplayName; got != "GitHub" {
		t.Errorf("update clobbered an unrelated entity: %q", got)
	}

	// Every write went to the single-row upsert, and the row's updated_at is
	// refreshed by the statement (the TS store does the same, config-store.ts:107).
	writes := 0
	for _, query := range fake.recorded()[afterLoad:] {
		if strings.Contains(strings.ToLower(query), "insert into mcp_platform.platform_config") {
			writes++
			if !strings.Contains(query, "updated_at = now()") {
				t.Errorf("upsert does not refresh updated_at: %q", query)
			}
		}
	}
	// Three SetServer calls above: weather, github, weather again.
	if writes != 3 {
		t.Errorf("expected 3 upserts, got %d", writes)
	}

	persisted := lastPersistedConfig(t, fake)
	if len(persisted.MCPServers) != 2 || persisted.MCPServers["weather"].DisplayName != "Weather v2" {
		t.Errorf("persisted document is stale: %+v", persisted.MCPServers)
	}
	if persisted.MCPServers["github"].DisplayName != "GitHub" {
		t.Error("persisted document lost an unrelated entity")
	}
}

// TestConfigStoreDeleteServer removes a server together with its downstream
// authentication and its access grants (config_store.go:83-103).
func TestConfigStoreDeleteServer(t *testing.T) {
	store, fake := newFakeConfigStore(t)
	mustLoadConfig(t, store)
	mustSetServer(t, store, "weather", testServer("Weather"))
	mustSetServer(t, store, "github", testServer("GitHub"))

	ctx := context.Background()
	if err := store.SetDownstreamAuth(ctx, "weather", &contracts.DownstreamAuthentication{Type: "bearer", SecretRef: "env:W"}); err != nil {
		t.Fatalf("SetDownstreamAuth: %v", err)
	}
	if err := store.SetAccessGrants(ctx, []contracts.AccessGrant{
		{SubjectType: "user", SubjectID: "u1", ServerID: "weather", Actions: []string{"call"}},
		{SubjectType: "user", SubjectID: "u2", ServerID: "github", Actions: []string{"call"}},
		{SubjectType: "authenticated", SubjectID: "*", ServerID: "*", Actions: []string{"discover"}},
	}); err != nil {
		t.Fatalf("SetAccessGrants: %v", err)
	}

	if err := store.DeleteServer(ctx, "weather"); err != nil {
		t.Fatalf("DeleteServer(weather): %v", err)
	}

	config := store.Get()
	if _, present := config.MCPServers["weather"]; present {
		t.Error("DeleteServer left the server behind")
	}
	if _, present := config.DownstreamAuth["weather"]; present {
		t.Error("DeleteServer left the downstream authentication behind")
	}
	for _, grant := range config.AccessGrants {
		if grant.ServerID == "weather" {
			t.Errorf("DeleteServer left a grant for the removed server: %+v", grant)
		}
	}
	if len(config.AccessGrants) != 2 {
		t.Errorf("expected 2 remaining grants, got %+v", config.AccessGrants)
	}
	if _, present := config.MCPServers["github"]; !present {
		t.Error("DeleteServer removed an unrelated server")
	}

	persisted := lastPersistedConfig(t, fake)
	if _, present := persisted.MCPServers["weather"]; present {
		t.Error("persisted document still contains the deleted server")
	}

	// Deleting a missing id is a no-op, not an error.
	before := len(store.Get().MCPServers)
	if err := store.DeleteServer(ctx, "does-not-exist"); err != nil {
		t.Fatalf("DeleteServer(missing): %v", err)
	}
	if got := len(store.Get().MCPServers); got != before {
		t.Errorf("deleting a missing id changed the document: %d != %d", got, before)
	}
}

// TestConfigStoreDeleteServerBeforeLoadIsNoop pins the one db-free early return
// (config_store.go:85-88): with no loaded document there is nothing to delete,
// and the nil pool must not be touched.
func TestConfigStoreDeleteServerBeforeLoadIsNoop(t *testing.T) {
	store := NewConfigStore(nil)
	if err := store.DeleteServer(context.Background(), "weather"); err != nil {
		t.Fatalf("DeleteServer on an unloaded store: %v", err)
	}
}

// TestConfigStoreSetAccessGrantsReplacesList checks the wholesale replacement
// semantics and the round-trip through the database.
func TestConfigStoreSetAccessGrantsReplacesList(t *testing.T) {
	store, fake := newFakeConfigStore(t)
	mustLoadConfig(t, store)

	grants := []contracts.AccessGrant{
		{SubjectType: "group", SubjectID: "platform-eng", ServerID: "weather", Actions: []string{"discover", "call"}},
		{SubjectType: "role", SubjectID: "mcp-admin", ServerID: "*", Actions: []string{"manage"}},
	}
	if err := store.SetAccessGrants(context.Background(), grants); err != nil {
		t.Fatalf("SetAccessGrants: %v", err)
	}
	got := store.Get().AccessGrants
	if len(got) != 2 || got[0].SubjectType != "group" || got[1].Actions[0] != "manage" {
		t.Fatalf("grants not applied: %+v", got)
	}

	// Replacement, not merge: the packaged default must be gone.
	for _, grant := range got {
		if grant.SubjectType == "authenticated" && grant.SubjectID == "*" {
			t.Error("SetAccessGrants merged instead of replacing")
		}
	}

	persisted := lastPersistedConfig(t, fake)
	if len(persisted.AccessGrants) != 2 || persisted.AccessGrants[0].SubjectID != "platform-eng" {
		t.Errorf("persisted grants are wrong: %+v", persisted.AccessGrants)
	}
	if got[0].Actions[0] != "discover" || got[0].Actions[1] != "call" {
		t.Errorf("action order changed: %v", got[0].Actions)
	}
}

// TestConfigStoreSetDownstreamAuthRoundTrip covers the
// map[string]*contracts.DownstreamAuthentication typing, the persisted
// secretRef, and the nil/cleared case.
func TestConfigStoreSetDownstreamAuthRoundTrip(t *testing.T) {
	store, fake := newFakeConfigStore(t)
	mustLoadConfig(t, store)
	ctx := context.Background()

	bearer := &contracts.DownstreamAuthentication{Type: "bearer", SecretRef: "env:WEATHER_TOKEN"}
	apiKey := &contracts.DownstreamAuthentication{Type: "api-key", SecretRef: "file:/run/secrets/github", Header: "X-API-Key"}
	if err := store.SetDownstreamAuth(ctx, "weather", bearer); err != nil {
		t.Fatalf("SetDownstreamAuth(weather): %v", err)
	}
	if err := store.SetDownstreamAuth(ctx, "github", apiKey); err != nil {
		t.Fatalf("SetDownstreamAuth(github): %v", err)
	}

	auths := store.Get().DownstreamAuth
	if len(auths) != 2 {
		t.Fatalf("expected 2 auth entries, got %+v", auths)
	}
	if auths["weather"] == nil || auths["weather"].SecretRef != "env:WEATHER_TOKEN" {
		t.Errorf("bearer auth not stored: %+v", auths["weather"])
	}
	if auths["github"] == nil || auths["github"].Header != "X-API-Key" || auths["github"].Type != "api-key" {
		t.Errorf("api-key auth not stored: %+v", auths["github"])
	}

	// The persisted JSON must carry the camelCase secretRef the Console and the
	// Gateway read.
	payload := fake.storedConfig()
	if !strings.Contains(string(payload), `"secretRef":"file:/run/secrets/github"`) {
		t.Errorf("persisted payload lost secretRef: %s", payload)
	}
	persisted := lastPersistedConfig(t, fake)
	if persisted.DownstreamAuth["github"] == nil || persisted.DownstreamAuth["github"].Header != "X-API-Key" {
		t.Errorf("persisted downstreamAuth is wrong: %+v", persisted.DownstreamAuth)
	}

	// nil clears the entry (config_store.go:127-131, config-store.ts:90-95).
	if err := store.SetDownstreamAuth(ctx, "weather", nil); err != nil {
		t.Fatalf("SetDownstreamAuth(nil): %v", err)
	}
	auths = store.Get().DownstreamAuth
	if _, present := auths["weather"]; present {
		t.Error("SetDownstreamAuth(nil) did not clear the entry")
	}
	if _, present := auths["github"]; !present {
		t.Error("SetDownstreamAuth(nil) cleared an unrelated entry")
	}
	if persisted := lastPersistedConfig(t, fake); persisted.DownstreamAuth["weather"] != nil {
		t.Error("the cleared entry is still in the persisted document")
	}

	// Setting auth on a store whose document has no auth map at all.
	sparse := NewConfigStore(fake.db(t))
	sparseConfig, err := sparse.Load(ctx)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	sparseConfig.DownstreamAuth = nil // simulate a legacy row without the key
	if err := sparse.SetDownstreamAuth(ctx, "weather", bearer); err != nil {
		t.Fatalf("SetDownstreamAuth on a nil map: %v", err)
	}
	if sparse.Get().DownstreamAuth["weather"] == nil {
		t.Error("SetDownstreamAuth did not initialise a nil map")
	}
}

// ---------------------------------------------------------------------------
// ConfigStore: wire shape
// ---------------------------------------------------------------------------

// TestConfigStoreWireShapeUsesConsoleCamelCaseKeys is the breaking-change guard:
// the Console is unchanged, so the persisted document must keep the exact
// camelCase keys the TypeScript store wrote. A rename here silently breaks the
// Console and the Gateway.
func TestConfigStoreWireShapeUsesConsoleCamelCaseKeys(t *testing.T) {
	config := &contracts.PlatformConfig{
		MCPServers: map[string]contracts.McpServerConfig{
			"http-server": {
				DisplayName: "HTTP Server",
				Transport:   "http",
				URL:         "http://s:8080",
				Headers:     map[string]string{"X-Tenant": "acme"},
				Authentication: &contracts.DownstreamAuthentication{
					Type: "api-key", SecretRef: "env:TOKEN", Header: "X-API-Key",
				},
				Enabled: true,
				Expose:  true,
			},
			"stdio-server": {
				DisplayName: "Stdio Server",
				Transport:   "stdio",
				Command:     "node",
				Args:        []string{"server.js"},
				Cwd:         "/srv",
				Env:         map[string]string{"NODE_ENV": "production"},
				Enabled:     false,
				Expose:      false,
			},
		},
		DownstreamAuth: map[string]*contracts.DownstreamAuthentication{
			"http-server": {Type: "bearer", SecretRef: "env:TOKEN"},
		},
		Playground: map[string]contracts.ServerPlaygroundConfig{
			"http-server": {Tools: map[string]struct {
				FileInputs map[string]contracts.PlaygroundFileInput `json:"fileInputs,omitempty"`
			}{"upload": {FileInputs: map[string]contracts.PlaygroundFileInput{
				"file": {Encoding: "base64", Accept: []string{"application/pdf"}, MaxSize: 1024, FilenameArgument: "name"},
			}}}},
		},
		AccessGrants: []contracts.AccessGrant{
			{SubjectType: "authenticated", SubjectID: "*", ServerID: "*", Actions: []string{"discover", "call"}},
		},
		ClaimMapping: contracts.ClaimMapping{
			Username: "preferred_username", Email: "email", TenantID: "tenant_id",
			Groups: "groups", Roles: "realm_access.roles",
			Department: &contracts.DepartmentClaimMapping{Source: "wecom_department_ids", Strategy: "priority", PriorityIDs: []int{7}, OnNoMatch: "omit"},
		},
	}

	// This is exactly the call ConfigStore.save makes.
	encoded, err := json.Marshal(config)
	if err != nil {
		t.Fatalf("marshal platform config: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("unmarshal platform config: %v", err)
	}

	required := []string{"mcpServers", "downstreamAuth", "playground", "accessGrants", "claimMapping"}
	for _, key := range required {
		if _, present := decoded[key]; !present {
			t.Errorf("platform config is missing the camelCase key %q: %s", key, encoded)
		}
	}
	claimMapping, _ := decoded["claimMapping"].(map[string]any)
	for _, key := range []string{"username", "email", "tenantId", "groups", "roles", "department"} {
		if _, present := claimMapping[key]; !present {
			t.Errorf("claimMapping is missing %q: %v", key, claimMapping)
		}
	}
	servers, _ := decoded["mcpServers"].(map[string]any)
	httpServer, _ := servers["http-server"].(map[string]any)
	for _, key := range []string{"displayName", "transport", "url", "headers", "authentication", "enabled", "expose"} {
		if _, present := httpServer[key]; !present {
			t.Errorf("http server is missing %q: %v", key, httpServer)
		}
	}
	auth, _ := httpServer["authentication"].(map[string]any)
	for _, key := range []string{"type", "secretRef", "header"} {
		if _, present := auth[key]; !present {
			t.Errorf("authentication is missing %q: %v", key, auth)
		}
	}
	stdioServer, _ := servers["stdio-server"].(map[string]any)
	for _, key := range []string{"command", "args", "cwd", "env"} {
		if _, present := stdioServer[key]; !present {
			t.Errorf("stdio server is missing %q: %v", key, stdioServer)
		}
	}
	grant, _ := decoded["accessGrants"].([]any)[0].(map[string]any)
	for _, key := range []string{"subjectType", "subjectId", "serverId", "actions"} {
		if _, present := grant[key]; !present {
			t.Errorf("access grant is missing %q: %v", key, grant)
		}
	}

	// And no snake_case spelling may appear as a *key* anywhere. (Matching the
	// quoted key plus its colon avoids false positives from values such as the
	// default claim name "tenant_id".)
	for _, forbidden := range []string{
		"mcp_servers", "access_grants", "claim_mapping", "downstream_auth",
		"display_name", "secret_ref", "subject_type", "subject_id", "server_id",
		"file_inputs", "tenant_id", "priority_ids", "on_no_match",
	} {
		if strings.Contains(string(encoded), `"`+forbidden+`":`) {
			t.Errorf("platform config uses the snake_case key %q: %s", forbidden, encoded)
		}
	}

	// The same guard on a document that actually went through the store.
	store, fake := newFakeConfigStore(t)
	mustLoadConfig(t, store)
	mustSetServer(t, store, "weather", testServer("Weather"))
	if err := store.SetDownstreamAuth(context.Background(), "weather", &contracts.DownstreamAuthentication{Type: "bearer", SecretRef: "env:W"}); err != nil {
		t.Fatalf("SetDownstreamAuth: %v", err)
	}
	persisted := string(fake.storedConfig())
	for _, key := range []string{`"mcpServers"`, `"downstreamAuth"`, `"accessGrants"`, `"claimMapping"`, `"displayName"`, `"transport"`, `"enabled"`, `"expose"`, `"secretRef"`} {
		if !strings.Contains(persisted, key) {
			t.Errorf("persisted document is missing %s: %s", key, persisted)
		}
	}
}

// ---------------------------------------------------------------------------
// ConfigStore: concurrency
// ---------------------------------------------------------------------------

// TestConfigStoreConcurrentSetServerIsSafe is the ConfigStore concurrency
// contract: N goroutines mutating distinct servers concurrently, every write
// lands, the document is not corrupted, and -race is quiet.
//
// It used to have to run the burst in a child process because the store
// mutated the live MCPServers map under a shallow struct copy, so a concurrent
// marshal raced a concurrent write and killed the process with "concurrent map
// iteration and map write". The store now serialises persistence and hands out
// deep copies, so the burst runs in-process and the contract is asserted
// directly.
func TestConfigStoreConcurrentSetServerIsSafe(t *testing.T) {
	concurrentSetServerBurst(t)
}

// concurrentSetServerBurst mutates distinct servers from N goroutines while
// reading the document back. It crashes the process on the current code; the
// assertions after the burst are the contract the fix must satisfy.
func concurrentSetServerBurst(t *testing.T) {
	store, fake := newFakeConfigStore(t)
	mustLoadConfig(t, store)

	const writers = 32
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	var wait sync.WaitGroup
	errs := make(chan error, writers*2)
	for i := 0; i < writers; i++ {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			id := fmt.Sprintf("server-%02d", index)
			if err := store.SetServer(ctx, id, testServer(id)); err != nil {
				errs <- fmt.Errorf("SetServer(%s): %w", id, err)
				return
			}
			// A concurrent reader must never observe a partially built document.
			for _, server := range store.Get().MCPServers {
				if server.Transport != "http" && server.Transport != "" {
					errs <- fmt.Errorf("reader observed a corrupt entry: %+v", server)
					return
				}
			}
		}(i)
	}
	wait.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("%v", err)
	}

	config := store.Get()
	if len(config.MCPServers) != writers {
		t.Errorf("expected %d servers after concurrent writes, got %d", writers, len(config.MCPServers))
	}
	for i := 0; i < writers; i++ {
		id := fmt.Sprintf("server-%02d", i)
		server, present := config.MCPServers[id]
		if !present {
			t.Errorf("write for %s was lost", id)
			continue
		}
		if server.DisplayName != id || !server.Enabled || !server.Expose || server.URL == "" {
			t.Errorf("entry %s is incomplete: %+v", id, server)
		}
	}
	if !json.Valid(fake.storedConfig()) {
		t.Errorf("persisted payload is not valid JSON: %s", fake.storedConfig())
	}
	var persisted contracts.PlatformConfig
	if err := json.Unmarshal(fake.storedConfig(), &persisted); err != nil {
		t.Fatalf("decode persisted configuration: %v", err)
	}
	if !reflect.DeepEqual(persisted.MCPServers, config.MCPServers) {
		t.Fatal("concurrent writes diverged between persisted and live servers")
	}
}

// TestConfigStoreGetIsADeepCopy matches the TypeScript contract:
// config-store.ts returns `structuredClone(this.value)`, so a caller cannot
// reach into the store's state. Get() must share no map, slice or pointer with
// the live document — otherwise a caller iterating the result races the next
// SetServer and crashes the process.
func TestConfigStoreGetIsADeepCopy(t *testing.T) {
	store, _ := newFakeConfigStore(t)
	mustLoadConfig(t, store)
	mustSetServer(t, store, "weather", testServer("Weather"))

	config := store.Get()
	config.MCPServers["injected"] = testServer("Injected")
	config.AccessGrants[0].SubjectType = "mutated"
	config.DownstreamAuth["injected"] = &contracts.DownstreamAuthentication{Type: "bearer", SecretRef: "env:X"}

	after := store.Get()
	if _, present := after.MCPServers["injected"]; present {
		t.Error("Get() hands out the live mcpServers map")
	}
	if after.AccessGrants[0].SubjectType == "mutated" {
		t.Error("Get() hands out the live accessGrants slice")
	}
	if _, present := after.DownstreamAuth["injected"]; present {
		t.Error("Get() hands out the live downstreamAuth map")
	}
	if server, present := after.MCPServers["weather"]; !present || server.DisplayName != "Weather" {
		t.Errorf("Get() lost the real entry: %+v", after.MCPServers)
	}
}

// TestConfigStoreSaveErrorIsPropagated checks that a database failure surfaces
// to the caller without changing the last committed in-memory value.
func TestConfigStoreSaveErrorIsPropagated(t *testing.T) {
	store, fake := newFakeConfigStore(t)
	mustLoadConfig(t, store)

	fake.mu.Lock()
	fake.fail = errors.New("injected database failure")
	fake.mu.Unlock()

	err := store.SetServer(context.Background(), "weather", testServer("Weather"))
	if err == nil {
		t.Fatal("SetServer must report a database failure")
	}
	if !strings.Contains(err.Error(), "injected database failure") {
		t.Errorf("unexpected error: %v", err)
	}

	// Persistence failure must not expose the rejected configuration.
	if _, present := store.Get().MCPServers["weather"]; present {
		t.Error("failed mutation became visible in memory")
	}
}

// TestConfigStoreLoadReadsLegacyConfigColumn covers a database an earlier Go
// build created: the row lives in `config`, and reading it must not report an
// empty platform configuration (which the Console shows as "no servers").
func TestConfigStoreLoadReadsLegacyConfigColumn(t *testing.T) {
	store, fake := newFakeConfigStore(t)

	legacy := contracts.PlatformConfig{
		MCPServers: map[string]contracts.McpServerConfig{
			"legacy-1": {DisplayName: "Legacy", Transport: "http", URL: "http://legacy/mcp", Enabled: true, Expose: true},
		},
		DownstreamAuth: map[string]*contracts.DownstreamAuthentication{},
		AccessGrants:   []contracts.AccessGrant{{SubjectType: "authenticated", SubjectID: "*", ServerID: "*", Actions: []string{"discover"}}},
	}
	payload, err := json.Marshal(legacy)
	if err != nil {
		t.Fatalf("marshal legacy config: %v", err)
	}
	fake.setLegacyConfig(payload)

	config := mustLoadConfig(t, store)
	if _, ok := config.MCPServers["legacy-1"]; !ok {
		t.Fatalf("legacy `config` column was not read: %+v", config.MCPServers)
	}

	// The next write migrates the row to the shared column name.
	if err := store.SetServer(context.Background(), "legacy-1", contracts.McpServerConfig{
		DisplayName: "Legacy", Transport: "http", URL: "http://legacy/mcp", Enabled: true, Expose: true,
	}); err != nil {
		t.Fatalf("SetServer: %v", err)
	}
	insert := firstQueryContaining(fake.recorded(), "insert into mcp_platform.platform_config")
	if !strings.Contains(insert, "(id, payload,") {
		t.Fatalf("write did not target the shared `payload` column: %q", insert)
	}
	if strings.Contains(insert, "(id, config,") {
		t.Fatalf("write still targets the legacy `config` column: %q", insert)
	}
}
