package adminapi

import (
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/mcp-platform/manager/internal/control"
)

// --- control_api_http.go helpers -----------------------------------------

func TestAPIBodyHelpers(t *testing.T) {
	api := New(Options{Plane: control.New(control.Options{})})
	t.Setenv("MAX_JSON_BODY_BYTES", "")

	t.Run("empty-body-is-object", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodPost, "/api/x", strings.NewReader(""))
		value, err := api.apiReadBody(request)
		if err != nil {
			t.Fatalf("apiReadBody error = %v", err)
		}
		object, ok := value.(map[string]any)
		if !ok || len(object) != 0 {
			t.Fatalf("value = %#v, want empty object", value)
		}
	})

	t.Run("json-null-stays-null", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodPost, "/api/x", strings.NewReader("null"))
		value, err := api.apiReadBody(request)
		if err != nil {
			t.Fatalf("apiReadBody error = %v", err)
		}
		if value != nil {
			t.Fatalf("value = %#v, want nil", value)
		}
	})

	t.Run("malformed-body-is-400", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodPost, "/api/x", strings.NewReader("{bad"))
		_, err := api.apiReadBody(request)
		var bodyErr *apiBodyError
		if !errors.As(err, &bodyErr) {
			t.Fatalf("error = %v, want *apiBodyError", err)
		}
		if bodyErr.status != http.StatusBadRequest || bodyErr.message != "Request body must be valid JSON" {
			t.Fatalf("bodyErr = %+v, want 400 Request body must be valid JSON", bodyErr)
		}
	})

	t.Run("content-length-oversized-is-413", func(t *testing.T) {
		t.Setenv("MAX_JSON_BODY_BYTES", "16")
		request := httptest.NewRequest(http.MethodPost, "/api/x", strings.NewReader(strings.Repeat("x", 64)))
		request.Header.Set("Content-Length", "64")
		_, err := api.apiReadBody(request)
		var bodyErr *apiBodyError
		if !errors.As(err, &bodyErr) {
			t.Fatalf("error = %v, want *apiBodyError", err)
		}
		if bodyErr.status != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", bodyErr.status)
		}
		if bodyErr.message != "JSON request body exceeds 16 bytes" {
			t.Fatalf("message = %q, want the TS message", bodyErr.message)
		}
	})

	t.Run("stream-oversized-is-413", func(t *testing.T) {
		t.Setenv("MAX_JSON_BODY_BYTES", "16")
		request := httptest.NewRequest(http.MethodPost, "/api/x",
			io.NopCloser(strings.NewReader(strings.Repeat("x", 64))))
		request.ContentLength = 0
		_, err := api.apiReadBody(request)
		var bodyErr *apiBodyError
		if !errors.As(err, &bodyErr) || bodyErr.status != http.StatusRequestEntityTooLarge {
			t.Fatalf("error = %v, want a 413 apiBodyError", err)
		}
	})

	t.Run("limit-environment", func(t *testing.T) {
		if apiMaxJSONBodyBytes() != apiMaxJSONBodyBytesDefault {
			t.Fatalf("unset limit = %d, want %d", apiMaxJSONBodyBytes(), apiMaxJSONBodyBytesDefault)
		}
		t.Setenv("MAX_JSON_BODY_BYTES", "1024")
		if apiMaxJSONBodyBytes() != 1024 {
			t.Fatalf("configured limit = %d, want 1024", apiMaxJSONBodyBytes())
		}
		t.Setenv("MAX_JSON_BODY_BYTES", "junk")
		if apiMaxJSONBodyBytes() != apiMaxJSONBodyBytesDefault {
			t.Fatalf("junk limit = %d, want fallback", apiMaxJSONBodyBytes())
		}
	})

	t.Run("read-body-or-fail-answers-the-request", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, "/api/x", strings.NewReader("{bad"))
		if _, ok := api.apiReadBodyOrFail(recorder, request); ok {
			t.Fatal("apiReadBodyOrFail returned ok, want failure")
		}
		requireError(t, recorder, http.StatusBadRequest, "Request body must be valid JSON")

		if apiBodyTooLargeMessage(7) != "JSON request body exceeds 7 bytes" {
			t.Fatalf("apiBodyTooLargeMessage = %q", apiBodyTooLargeMessage(7))
		}
	})
}

func TestAPIQueryHelpers(t *testing.T) {
	values := func(raw string) map[string][]string {
		request := httptest.NewRequest(http.MethodGet, "/api/x?"+raw, nil)
		return request.URL.Query()
	}

	if got := apiQueryInt(values("a=5"), "a", 1); got != 5 {
		t.Fatalf("apiQueryInt = %d, want 5", got)
	}
	if got := apiQueryInt(values(""), "a", 3); got != 3 {
		t.Fatalf("absent apiQueryInt = %d, want fallback 3", got)
	}
	if got := apiQueryInt(values("a=zz"), "a", 3); got != 3 {
		t.Fatalf("garbage apiQueryInt = %d, want fallback 3", got)
	}

	if got := apiQueryLines(values("lines=0"), "lines", 500, 5000); got != 1 {
		t.Fatalf("clamped low = %d, want 1", got)
	}
	if got := apiQueryLines(values("lines=99999"), "lines", 500, 5000); got != 5000 {
		t.Fatalf("clamped high = %d, want 5000", got)
	}
	if got := apiQueryLines(values(""), "lines", 500, 5000); got != 500 {
		t.Fatalf("fallback = %d, want 500", got)
	}
	if got := apiQueryLines(values("lines=99999"), "lines", 500, 0); got != 99999 {
		t.Fatalf("unbounded max = %d, want 99999", got)
	}

	if _, present := apiQueryOffset(values("")); present {
		t.Fatal("absent offset reported present, want false")
	}
	if offset, present := apiQueryOffset(values("offset=7")); !present || offset != 7 {
		t.Fatalf("offset = %d present = %v, want 7 true", offset, present)
	}
	if offset, present := apiQueryOffset(values("offset=-2")); !present || offset != 0 {
		t.Fatalf("negative offset = %d present = %v, want 0 true (clamped)", offset, present)
	}
	if offset, present := apiQueryOffset(values("offset=x")); !present || offset != 0 {
		t.Fatalf("garbage offset = %d present = %v, want 0 true", offset, present)
	}
}

func TestAPIJSONWriting(t *testing.T) {
	t.Run("no-html-escaping-and-no-trailing-newline", func(t *testing.T) {
		encoded, err := apiEncodeJSON(map[string]string{"markup": "<b>&</b>"})
		if err != nil {
			t.Fatalf("apiEncodeJSON error = %v", err)
		}
		if string(encoded) != `{"markup":"<b>&</b>"}` {
			t.Fatalf("encoded = %s, want JSON.stringify output without HTML escaping", encoded)
		}
	})

	t.Run("write-json-shape", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		apiWriteJSON(recorder, http.StatusOK, map[string]string{"status": "ok"})
		if recorder.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", recorder.Code)
		}
		if got := recorder.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
			t.Fatalf("Content-Type = %q", got)
		}
		if got := recorder.Body.String(); got != `{"status":"ok"}` {
			t.Fatalf("body = %q", got)
		}
	})

	t.Run("encode-failure-fallback", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		apiWriteJSON(recorder, http.StatusOK, make(chan int))
		if recorder.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500", recorder.Code)
		}
		if got := recorder.Body.String(); got != `{"error":"Failed to encode response"}` {
			t.Fatalf("body = %q", got)
		}
	})
}

func TestAPISmallHelpers(t *testing.T) {
	if object := apiObjectBody(map[string]any{"a": 1}); object == nil {
		t.Fatal("apiObjectBody(map) = nil")
	}
	if object := apiObjectBody([]any{}); object != nil {
		t.Fatalf("apiObjectBody(slice) = %#v, want nil", object)
	}
	if object := apiObjectBody(nil); object != nil {
		t.Fatalf("apiObjectBody(nil) = %#v, want nil", object)
	}

	if value, ok := apiStringField(map[string]any{"name": "x"}, "name"); !ok || value != "x" {
		t.Fatalf("apiStringField = %q %v, want x true", value, ok)
	}
	if _, ok := apiStringField(map[string]any{"name": 1}, "name"); ok {
		t.Fatal("apiStringField accepted a non-string")
	}

	positive := []struct {
		value any
		want  bool
	}{{float64(1.5), true}, {float64(0), false}, {float64(-1), false}, {"2", false}, {nil, false}}
	for _, testCase := range positive {
		if _, ok := apiPositiveNumber(testCase.value); ok != testCase.want {
			t.Fatalf("apiPositiveNumber(%#v) = %v, want %v", testCase.value, ok, testCase.want)
		}
	}
	if _, ok := apiPositiveNumber(math.Inf(1)); ok {
		t.Fatal("apiPositiveNumber accepted a non-finite value")
	}

	request := httptest.NewRequest(http.MethodGet, "/api/x", nil)
	request.Header.Set("X-Request-ID", "  caller-id  ")
	if got := apiRequestID(request); got != "caller-id" {
		t.Fatalf("apiRequestID = %q, want the trimmed caller id", got)
	}
	generated := apiRequestID(httptest.NewRequest(http.MethodGet, "/api/x", nil))
	if _, err := uuid.Parse(generated); err != nil {
		t.Fatalf("generated request id %q is not a UUID: %v", generated, err)
	}

	request.Header.Set("x-mcp-playground-authorization", "Bearer playground")
	if got := apiSimulatedUserCredential(request); got.Authorization != "Bearer playground" {
		t.Fatalf("apiSimulatedUserCredential = %#v", got)
	}
}
