package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
)

// --- Learned resources ---------------------------------------------------

func TestLearnedResourcesRequireControlToken(t *testing.T) {
	server, _, _, _ := newTestServer(t, nil)

	response := do(t, server, http.MethodGet, "/internal/learned-resources?key="+sha256HexDigest, "", nil)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", response.Code)
	}
}

func TestLearnedResourcesWithoutStoreAnswers503(t *testing.T) {
	server, _, _, _ := newTestServer(t, func(options *Options) { options.Learned = nil })

	response := do(t, server, http.MethodGet, "/internal/learned-resources?key="+sha256HexDigest, "", bearer(testControlToken))
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", response.Code)
	}
}

func TestLearnedResourceLookup(t *testing.T) {
	server, _, learned, _ := newTestServer(t, nil)
	learned.owners[sha256HexDigest] = []string{"server-b", "server-a"}

	response := do(t, server, http.MethodGet, "/internal/learned-resources?key="+sha256HexDigest, "", bearer(testControlToken))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	var lookup contracts.LearnedResourceLookup
	if err := json.Unmarshal(response.Body.Bytes(), &lookup); err != nil {
		t.Fatalf("decode lookup: %v", err)
	}
	if len(lookup.ServerIDs) != 2 {
		t.Fatalf("server ids = %v, want two owners", lookup.ServerIDs)
	}

	empty := do(t, server, http.MethodGet, "/internal/learned-resources?key="+strings.Repeat("f", 64), "", bearer(testControlToken))
	if body := strings.TrimSpace(empty.Body.String()); body != `{"serverIds":[]}` {
		t.Fatalf("empty lookup body = %q, want an empty array", body)
	}
}

func TestLearnedResourceLookupRejectsBadKey(t *testing.T) {
	server, _, _, _ := newTestServer(t, nil)

	for _, target := range []string{"/internal/learned-resources", "/internal/learned-resources?key=not-a-digest"} {
		response := do(t, server, http.MethodGet, target, "", bearer(testControlToken))
		if response.Code != http.StatusBadRequest {
			t.Fatalf("GET %s status = %d, want 400", target, response.Code)
		}
	}
}

func TestLearnedResourcePush(t *testing.T) {
	server, _, learned, _ := newTestServer(t, nil)

	body := `{"entries":[{"key":"` + sha256HexDigest + `","serverId":"srv-1","ttlMs":1000}]}`
	response := do(t, server, http.MethodPost, "/internal/learned-resources", body, bearer(testControlToken))
	if response.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202", response.Code)
	}
	if len(learned.remembered) != 1 || learned.remembered[0].ServerID != "srv-1" {
		t.Fatalf("remembered = %+v, want one entry for srv-1", learned.remembered)
	}
}

func TestLearnedResourcePushRejectsInvalidPayload(t *testing.T) {
	server, _, learned, _ := newTestServer(t, nil)

	invalid := []string{
		`{}`,
		`{"entries":{}}`,
		`{"entries":[{"serverId":"srv-1"}]}`,
		`{"entries":[{"key":"` + sha256HexDigest + `"}]}`,
		`not json`,
	}
	for _, body := range invalid {
		response := do(t, server, http.MethodPost, "/internal/learned-resources", body, bearer(testControlToken))
		if response.Code != http.StatusBadRequest {
			t.Fatalf("POST %s status = %d, want 400", body, response.Code)
		}
	}
	if len(learned.remembered) != 0 {
		t.Fatalf("no entry must be remembered, got %+v", learned.remembered)
	}
}

func TestLearnedResourcesRejectOtherMethods(t *testing.T) {
	server, _, _, _ := newTestServer(t, nil)

	response := do(t, server, http.MethodPatch, "/internal/learned-resources", "", bearer(testControlToken))
	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", response.Code)
	}
	if allow := response.Header().Get("Allow"); allow != "GET, POST" {
		t.Fatalf("Allow = %q, want \"GET, POST\"", allow)
	}
}
