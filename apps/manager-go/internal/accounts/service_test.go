package accounts

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestService(t *testing.T) *Service {
	t.Helper()
	repository := NewFileRepository("")
	service := New(repository)
	service.now = func() time.Time { return time.Date(2026, 9, 30, 10, 0, 0, 0, time.UTC) }
	if err := service.Load(context.Background()); err != nil {
		t.Fatalf("Load: %v", err)
	}
	return service
}

func TestSetupCreatesOnlyOneAdministrator(t *testing.T) {
	service := newTestService(t)
	ctx := context.Background()

	admin, err := service.Setup(ctx, CreateInput{Username: "Admin.User", DisplayName: "管理员", Password: "password-1"})
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}
	if admin.Username != "admin.user" || admin.Role != RoleAdmin || !admin.Enabled || len(admin.MCPIDs) != 0 {
		t.Fatalf("admin = %+v", admin)
	}
	if _, err := service.Setup(ctx, CreateInput{Username: "second-admin", Password: "password-2"}); !errors.Is(err, ErrInitialized) {
		t.Fatalf("second Setup error = %v, want ErrInitialized", err)
	}
	if err := service.Delete(ctx, admin.ID); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("deleting the last admin error = %v, want ErrLastAdmin", err)
	}
}

func TestProjectAssignmentsAndSessions(t *testing.T) {
	service := newTestService(t)
	ctx := context.Background()
	if _, err := service.Setup(ctx, CreateInput{Username: "platform-admin", Password: "password-1"}); err != nil {
		t.Fatalf("Setup: %v", err)
	}

	project, err := service.Create(ctx, CreateInput{
		Username: "Project.One", Password: "password-2", Role: RoleProject, Enabled: true,
		MCPIDs: []string{"weather-mcp", "orders_mcp", "weather-mcp"},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if project.Username != "project.one" || len(project.MCPIDs) != 2 || project.MCPIDs[0] != "orders_mcp" || project.MCPIDs[1] != "weather-mcp" {
		t.Fatalf("project = %+v", project)
	}
	if !project.Allows("weather-mcp") || project.Allows("other-mcp") {
		t.Fatalf("project assignment check is wrong: %+v", project.MCPIDs)
	}
	if _, _, err := service.Login(ctx, project.Username, "wrong-password"); !errors.Is(err, ErrCredentials) {
		t.Fatalf("wrong password error = %v, want ErrCredentials", err)
	}

	_, token, err := service.Login(ctx, project.Username, "password-2")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if authenticated, err := service.Authenticate(ctx, token); err != nil || authenticated == nil || authenticated.ID != project.ID {
		t.Fatalf("Authenticate = %+v", authenticated)
	}

	newPassword := "password-3"
	if _, err := service.Update(ctx, project.ID, UpdateInput{Password: &newPassword}); err != nil {
		t.Fatalf("Update password: %v", err)
	}
	if authenticated, err := service.Authenticate(ctx, token); err != nil || authenticated != nil {
		t.Fatalf("old session survived password change: %+v", authenticated)
	}
	if _, _, err := service.Login(ctx, project.Username, newPassword); err != nil {
		t.Fatalf("Login with new password: %v", err)
	}
}

func TestRejectsInvalidProjectAssignment(t *testing.T) {
	service := newTestService(t)
	if _, err := service.Create(context.Background(), CreateInput{
		Username: "project-two", Password: "password-2", Role: RoleProject, Enabled: true,
		MCPIDs: []string{"invalid/mcp"},
	}); !errors.Is(err, ErrMCPID) {
		t.Fatalf("Create error = %v, want ErrMCPID", err)
	}
}

func TestSessionExpiresAndIsCleanedUpOnNextLogin(t *testing.T) {
	service := newTestService(t)
	ctx := context.Background()
	if _, err := service.Setup(ctx, CreateInput{Username: "platform-admin", Password: "password-1"}); err != nil {
		t.Fatalf("Setup: %v", err)
	}
	_, token, err := service.Login(ctx, "platform-admin", "password-1")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	service.now = func() time.Time { return time.Date(2026, 9, 30, 19, 0, 0, 0, time.UTC) }
	if account, err := service.Authenticate(ctx, token); err != nil || account != nil {
		t.Fatalf("expired session authenticated as %+v", account)
	}
	if _, _, err := service.Login(ctx, "platform-admin", "password-1"); err != nil {
		t.Fatalf("Login after expiry: %v", err)
	}
	repository := service.repository.(*FileRepository)
	sessions := len(repository.state.Sessions)
	if sessions != 1 {
		t.Fatalf("session count = %d, want only the newly issued session", sessions)
	}
}

func TestFileRepositoryPersistsTypedAccountsAndSessions(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "platform-accounts.json")
	repository := NewFileRepository(path)
	service := New(repository)
	if err := service.Load(ctx); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if _, err := service.Setup(ctx, CreateInput{Username: "platform-admin", Password: "password-1"}); err != nil {
		t.Fatalf("Setup: %v", err)
	}
	if _, _, err := service.Login(ctx, "platform-admin", "password-1"); err != nil {
		t.Fatalf("Login: %v", err)
	}

	reopened := NewFileRepository(path)
	reopenedService := New(reopened)
	if err := reopenedService.Load(ctx); err != nil {
		t.Fatalf("reopen: %v", err)
	}
	accounts, err := reopenedService.List(ctx)
	if err != nil || len(accounts) != 1 || accounts[0].Username != "platform-admin" {
		t.Fatalf("reopened accounts = %+v, err = %v", accounts, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"version": 2`) || strings.Contains(string(raw), `"entries"`) {
		t.Fatalf("file is not the v2 typed repository shape:\n%s", raw)
	}
}

func TestFileRepositoryMigratesLegacyDocument(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform-accounts.json")
	legacy := `{
  "version": 1,
  "entries": {
    "account:a1": {"kind":"account","account":{"id":"a1","username":"admin","role":"admin","enabled":true,"mcpIds":[],"createdAt":"2026-09-30T10:00:00Z","updatedAt":"2026-09-30T10:00:00Z","passwordHash":"hash"}},
    "session:abc": {"kind":"session","session":{"accountId":"a1","expiresAt":"2026-10-01T10:00:00Z"}}
  }
}`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	repository := NewFileRepository(path)
	if err := repository.Load(context.Background()); err != nil {
		t.Fatalf("Load legacy: %v", err)
	}
	accounts, err := repository.ListAccounts(context.Background())
	if err != nil || len(accounts) != 1 || accounts[0].ID != "a1" {
		t.Fatalf("migrated accounts = %+v, err = %v", accounts, err)
	}
	if len(repository.state.Sessions) != 1 {
		t.Fatalf("migrated sessions = %+v", repository.state.Sessions)
	}
}
