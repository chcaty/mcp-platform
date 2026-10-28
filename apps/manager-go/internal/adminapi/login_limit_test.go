package adminapi

import (
	"net/http/httptest"
	"testing"
)

func TestLoginLimiterRespondsWithRetryAfter(t *testing.T) {
	api := &API{}
	for range 10 {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/api/auth/login", nil)
		r.RemoteAddr = "192.0.2.1:1234"
		release, ok := api.acquireLogin(w, r, "alice")
		if !ok {
			t.Fatal("login rejected before reaching the account limit")
		}
		release()
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/api/auth/login", nil)
	r.RemoteAddr = "192.0.2.1:1234"
	if _, ok := api.acquireLogin(w, r, "alice"); ok {
		t.Fatal("login accepted after the account limit")
	}
	if w.Code != 429 || w.Header().Get("Retry-After") != "60" {
		t.Fatalf("response = %d %v", w.Code, w.Header())
	}
}
