package mcpconformance

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAuthorizationServerMetadataPath(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/.well-known/oauth-authorization-server/tenant" {
			writer.WriteHeader(http.StatusNotFound)
			return
		}
		writeJSON(writer, http.StatusOK, map[string]any{"issuer": server.URL + "/tenant", "authorization_endpoint": server.URL + "/tenant/authorize", "token_endpoint": server.URL + "/tenant/token", "response_types_supported": []string{"code"}, "code_challenge_methods_supported": []string{"S256"}, "client_id_metadata_document_supported": true})
	}))
	defer server.Close()
	checks := RunAuthorizationServerMetadata(context.Background(), server.URL+"/tenant", nil)
	if len(checks) != 2 {
		t.Fatalf("checks = %+v", checks)
	}
	for _, check := range checks {
		if check.Status != "SUCCESS" {
			t.Errorf("check = %+v", check)
		}
	}
}
