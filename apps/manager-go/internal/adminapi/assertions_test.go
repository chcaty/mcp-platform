package adminapi

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mcp-platform/manager/internal/control"
	configstore "github.com/mcp-platform/manager/internal/storage/config"
)

func do(t *testing.T, api *API, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	request := httptest.NewRequest(method, target, reader)
	recorder := httptest.NewRecorder()
	api.Handler().ServeHTTP(recorder, request)
	return recorder
}

func decodeAny(t *testing.T, recorder *httptest.ResponseRecorder) any {
	t.Helper()
	var value any
	if err := json.Unmarshal(recorder.Body.Bytes(), &value); err != nil {
		t.Fatalf("decode body %q: %v", recorder.Body.String(), err)
	}
	return value
}

func decodeObject(t *testing.T, recorder *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	object, ok := decodeAny(t, recorder).(map[string]any)
	if !ok {
		t.Fatalf("body %q is not a JSON object", recorder.Body.String())
	}
	return object
}

func decodeArray(t *testing.T, recorder *httptest.ResponseRecorder) []any {
	t.Helper()
	list, ok := decodeAny(t, recorder).([]any)
	if !ok {
		t.Fatalf("body %q is not a JSON array", recorder.Body.String())
	}
	return list
}

func requireKeys(t *testing.T, object map[string]any, keys ...string) {
	t.Helper()
	for _, key := range keys {
		if _, present := object[key]; !present {
			t.Fatalf("object %#v is missing key %q", object, key)
		}
	}
}

// requireError asserts the exact `{"error": message}` envelope every failing
// endpoint answers with, plus the JSON content type.
func requireError(t *testing.T, recorder *httptest.ResponseRecorder, status int, message string) {
	t.Helper()
	if recorder.Code != status {
		t.Fatalf("status = %d, want %d (body %q)", recorder.Code, status, recorder.Body.String())
	}
	if contentType := recorder.Header().Get("Content-Type"); contentType != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q, want application/json; charset=utf-8", contentType)
	}
	object := decodeObject(t, recorder)
	if len(object) != 1 || object["error"] != message {
		t.Fatalf("error body = %#v, want {error:%q}", object, message)
	}
}

func useFileConfig(t *testing.T, fixture *apiFixture, path string) {
	t.Helper()
	config := configstore.NewFile(path)
	if _, err := config.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	fixture.configure(func(options *control.Options) { options.Config = config })
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(encoded)
}

// TestServerOriginLocalModeIsNotGated pins the route order: in the TypeScript the
// local-runtime origin answer comes from the service-inventory routes, which run
// before the capability gate, so a local deployment gets its 200/404 rather than
// the runtimeInfrastructure 409. The Go handler checked the gate first, which
// made GET /api/servers/:id/origin fail in exactly the hosting mode that owns the
// answer.
