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
