package adminapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mcp-platform/manager/internal/control"
)

func TestAPIRecoverDoesNotExposePanicDetails(t *testing.T) {
	api := New(Options{Plane: control.New(control.Options{})})
	handler := api.apiRecover(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("private database credential")
	}))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/test", nil))
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", response.Code)
	}
	if strings.Contains(response.Body.String(), "private database credential") {
		t.Fatalf("panic details leaked to client: %s", response.Body.String())
	}
}
