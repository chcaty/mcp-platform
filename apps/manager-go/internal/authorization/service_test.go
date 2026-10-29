package authorization

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	docstore "github.com/mcp-platform/manager/internal/storage/document"
)

func newTestService(t *testing.T) *Service {
	t.Helper()
	s := New(docstore.NewFile("", CreateDefault, NormalizeDocument))
	s.now = func() time.Time { return time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC) }
	if err := s.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	return s
}

func validInput() CreateInput {
	return CreateInput{Name: "Deployment bot", MCPIDs: []string{"demo"}, Permissions: []string{PermissionDeploy}}
}

func TestCreatePersistsOnlyHashAndReturnsDetachedRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "authorization-codes.json")
	s := New(docstore.NewFile(path, CreateDefault, NormalizeDocument))
	if err := s.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	input := validInput()
	input.MCPIDs = []string{"second", "demo", "demo"}
	input.Permissions = []string{PermissionPublish, PermissionDeploy, PermissionDeploy}
	expires := time.Now().Add(time.Hour)
	input.ExpiresAt = &expires
	record, code, err := s.Create(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(code)
	if err != nil || len(raw) != 32 {
		t.Fatal("authorization code must encode 32 random bytes")
	}
	if record.ID == "" || !record.Enabled || record.CreatedAt.IsZero() {
		t.Fatalf("incomplete record: %#v", record)
	}
	if !slices.Equal(record.MCPIDs, []string{"demo", "second"}) || !slices.Equal(record.Permissions, []string{PermissionDeploy, PermissionPublish}) {
		t.Fatalf("permissions not normalized: %#v", record)
	}
	persisted, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(persisted), code) || !strings.Contains(string(persisted), "codeHash") {
		t.Fatal("persistent document must store the hash without the raw code")
	}
	public, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(public), code) || strings.Contains(string(public), "codeHash") {
		t.Fatal("public record must contain no credential material")
	}
	input.MCPIDs[0] = "untrusted"
	record.MCPIDs[0] = "untrusted"
	record.Permissions[0] = PermissionPublish
	expires = time.Now().Add(-time.Hour)
	grant, err := s.Authenticate(t.Context(), code)
	if err != nil || grant == nil || !grant.Allows("demo", PermissionDeploy) || grant.AllowsMCP("untrusted") {
		t.Fatalf("caller changed persisted scope: grant=%#v err=%v", grant, err)
	}

	reopened := New(docstore.NewFile(path, CreateDefault, NormalizeDocument))
	if err := reopened.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	grant, err = reopened.Authenticate(t.Context(), code)
	if err != nil || grant == nil {
		t.Fatalf("persisted code cannot authenticate after restart: grant=%#v err=%v", grant, err)
	}
	listed, err := reopened.List(t.Context())
	if err != nil || len(listed) != 1 {
		t.Fatalf("List() = %#v, %v", listed, err)
	}
	listed[0].MCPIDs[0] = "untrusted"
	again, err := reopened.Authenticate(t.Context(), code)
	if err != nil || again == nil || again.AllowsMCP("untrusted") {
		t.Fatal("list result shares persisted permission memory")
	}
}

func TestAuthenticateRechecksRevocationAndExpiry(t *testing.T) {
	s := newTestService(t)
	start := s.now()
	expires := start.Add(time.Hour)
	input := validInput()
	input.ExpiresAt = &expires
	record, code, err := s.Create(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	assertAuthenticated := func(want bool) {
		t.Helper()
		grant, err := s.Authenticate(t.Context(), code)
		if err != nil || (grant != nil) != want {
			t.Fatalf("Authenticate() accepted=%v err=%v, want %v", grant != nil, err, want)
		}
	}
	assertAuthenticated(true)
	if _, err := s.SetEnabled(t.Context(), record.ID, false); err != nil {
		t.Fatal(err)
	}
	assertAuthenticated(false)
	if _, err := s.SetEnabled(t.Context(), record.ID, true); err != nil {
		t.Fatal(err)
	}
	assertAuthenticated(true)
	s.now = func() time.Time { return expires }
	assertAuthenticated(false)
	s.now = func() time.Time { return start }
	if err := s.Delete(t.Context(), record.ID); err != nil {
		t.Fatal(err)
	}
	assertAuthenticated(false)
	if _, err := s.SetEnabled(t.Context(), record.ID, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetEnabled(deleted) = %v, want ErrNotFound", err)
	}
}

func TestAuthenticateRejectsMissingMalformedAndUnknownCodes(t *testing.T) {
	s := newTestService(t)
	_, code, err := s.Create(t.Context(), validInput())
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{"", "*", "Bearer " + code, " " + code, code + " ", code + "=", strings.Repeat("a", 42), strings.Repeat("b", 43)} {
		if grant, err := s.Authenticate(t.Context(), input); err != nil || grant != nil {
			t.Fatalf("malformed or unknown credential accepted: err=%v", err)
		}
	}
}

func TestGrantUsesExactIDsAndPermissions(t *testing.T) {
	grant := Grant{Record: Record{MCPIDs: []string{"demo"}, Permissions: []string{PermissionDeploy}}}
	for _, test := range []struct {
		mcpID, permission string
		want              bool
	}{
		{"demo", PermissionDeploy, true},
		{"demo", PermissionPublish, false},
		{"demo-child", PermissionDeploy, false},
		{"Demo", PermissionDeploy, false},
		{"*", PermissionDeploy, false},
		{"demo", "*", false},
		{"", "", false},
	} {
		if got := grant.Allows(test.mcpID, test.permission); got != test.want {
			t.Errorf("Allows(%q, %q)=%v, want %v", test.mcpID, test.permission, got, test.want)
		}
	}
	if (Grant{}).Allows("demo", PermissionDeploy) {
		t.Fatal("empty grant must not authorize an operation")
	}
}

func TestCreateValidatesExplicitScope(t *testing.T) {
	s := newTestService(t)
	for _, test := range []struct {
		name   string
		mutate func(*CreateInput)
	}{
		{"empty name", func(in *CreateInput) { in.Name = "  " }},
		{"long name", func(in *CreateInput) { in.Name = strings.Repeat("a", 121) }},
		{"control name", func(in *CreateInput) { in.Name = "bot\nother" }},
		{"missing MCP ids", func(in *CreateInput) { in.MCPIDs = nil }},
		{"wildcard MCP", func(in *CreateInput) { in.MCPIDs = []string{"*"} }},
		{"invalid MCP", func(in *CreateInput) { in.MCPIDs = []string{"../demo"} }},
		{"missing permissions", func(in *CreateInput) { in.Permissions = nil }},
		{"wildcard permission", func(in *CreateInput) { in.Permissions = []string{"*"} }},
		{"unknown permission", func(in *CreateInput) { in.Permissions = []string{"admin"} }},
		{"past expiry", func(in *CreateInput) { expired := s.now().Add(-time.Second); in.ExpiresAt = &expired }},
		{"current expiry", func(in *CreateInput) { expired := s.now(); in.ExpiresAt = &expired }},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := validInput()
			test.mutate(&input)
			record, code, err := s.Create(t.Context(), input)
			if !errors.Is(err, ErrValidation) || record != nil || code != "" {
				t.Fatalf("invalid input returned record=%#v codePresent=%v err=%v", record, code != "", err)
			}
		})
	}
	listed, err := s.List(t.Context())
	if err != nil || len(listed) != 0 {
		t.Fatal("invalid requests created persistent grants")
	}
}

func TestCreateCodesAreUniqueUnderConcurrentRequests(t *testing.T) {
	s := newTestService(t)
	const count = 24
	var workers sync.WaitGroup
	codes := make(chan string, count)
	for range count {
		workers.Go(func() {
			_, code, err := s.Create(t.Context(), validInput())
			if err != nil {
				t.Errorf("Create() error: %v", err)
				return
			}
			codes <- code
		})
	}
	workers.Wait()
	close(codes)
	seen := map[string]bool{}
	for code := range codes {
		if seen[code] {
			t.Fatal("generated duplicate credential")
		}
		seen[code] = true
	}
	listed, err := s.List(t.Context())
	if err != nil || len(listed) != count || len(seen) != count {
		t.Fatalf("concurrent creates lost records: records=%d codes=%d err=%v", len(listed), len(seen), err)
	}
}

func TestUnavailableAndCanceledServicesFailClosed(t *testing.T) {
	if grant, err := New(nil).Authenticate(t.Context(), strings.Repeat("b", 43)); err == nil || grant != nil {
		t.Fatal("missing store must fail closed")
	}
	s := newTestService(t)
	_, code, err := s.Create(t.Context(), validInput())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if grant, err := s.Authenticate(ctx, code); !errors.Is(err, context.Canceled) || grant != nil {
		t.Fatalf("Authenticate(canceled) grant=%#v err=%v", grant, err)
	}
}
