package sandbox

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func TestPolicySigningSupportsRotationAndDomainSeparation(t *testing.T) {
	old := newSandbox(t, Options{Keys: []string{"old"}, PublicBaseURL: "https://gateway.example"})
	address, err := old.IssueURL(Policy{HostOrigin: "https://console.example"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		keys []string
		want int
	}{
		{"previous accepted", []string{"current", "old"}, 200},
		{"removed rejected", []string{"current"}, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			newSandbox(t, Options{Keys: tc.keys}).Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, address, nil))
			if response.Code != tc.want {
				t.Fatalf("status=%d", response.Code)
			}
		})
	}
	parsed, _ := url.Parse(address)
	query := parsed.Query()
	mac := hmac.New(sha256.New, []byte("old"))
	_, _ = mac.Write([]byte(query.Get("token")))
	query.Set("signature", base64.RawURLEncoding.EncodeToString(mac.Sum(nil)))
	parsed.RawQuery = query.Encode()
	response := httptest.NewRecorder()
	old.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, parsed.String(), nil))
	if response.Code != 403 {
		t.Fatal("raw download key signature authorized a sandbox")
	}
}

func TestExpiredSignedPolicyIsRejected(t *testing.T) {
	server := newSandbox(t, Options{PublicBaseURL: "https://gateway.example"})
	payload, _ := json.Marshal(map[string]any{"hostOrigin": "https://console.example", "expires": time.Now().Add(-time.Minute).Unix()})
	token := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, server.keys[0])
	_, _ = mac.Write([]byte(token))
	query := url.Values{"token": {token}, "signature": {base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "https://gateway.example"+ProxyPath+"?"+query.Encode(), nil))
	if response.Code != 403 {
		t.Fatal("expired policy accepted")
	}
}
