package identity

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/mcp-platform/contracts"
)

func TestDepartmentQueryRejectsCrossOriginCredentialRedirect(t *testing.T) {
	var forwarded atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwarded.Store(r.Header.Get("Authorization") == "Bearer test-token")
		_ = json.NewEncoder(w).Encode(map[string]any{"columns": []map[string]any{{"name": "dept_id"}, {"name": "dept_name"}, {"name": "wecom_department_id"}}, "rows": []any{}})
	}))
	t.Cleanup(other.Close)
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/v1/query", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(endpoint.Close)
	resolver, err := NewFastDBDepartmentResolver(FastDBDepartmentResolverOptions{
		ServiceURL: endpoint.URL, AccessToken: "test-token", Database: "platform",
		Mapping: contracts.DepartmentClaimMapping{Source: "wecom_department_ids", OnNoMatch: "omit"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(context.Background(), contracts.UserContext{WecomDepartmentIDs: []int{42}}); err == nil {
		t.Error("cross-origin department redirect was accepted")
	}
	if forwarded.Load() {
		t.Fatal("department service credential was forwarded to a different origin")
	}
}

func TestDepartmentQueryFollowsSameOriginRedirect(t *testing.T) {
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/query" {
			http.Redirect(w, r, "/canonical-query", http.StatusTemporaryRedirect)
			return
		}
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("same-origin redirect lost query method or credential")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"columns": []map[string]any{{"name": "dept_id"}, {"name": "dept_name"}, {"name": "wecom_department_id"}},
			"rows":    []any{[]any{7, "Platform", 42}},
		})
	}))
	t.Cleanup(endpoint.Close)
	resolver, err := NewFastDBDepartmentResolver(FastDBDepartmentResolverOptions{
		ServiceURL: endpoint.URL, AccessToken: "test-token", Database: "platform",
		Mapping: contracts.DepartmentClaimMapping{Source: "wecom_department_ids", OnNoMatch: "omit"},
	})
	if err != nil {
		t.Fatal(err)
	}
	user, err := resolver.Resolve(context.Background(), contracts.UserContext{WecomDepartmentIDs: []int{42}})
	if err != nil || user.DepartmentID == nil || *user.DepartmentID != 7 {
		t.Fatalf("same-origin query failed: user=%+v, err=%v", user, err)
	}
}
