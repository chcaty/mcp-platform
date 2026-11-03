package sandbox

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"
)

// IssueURL is called only by the trusted Console API, never the public handler.
func (s *Server) IssueURL(policy Policy) (string, error) {
	if err := policy.validate(); err != nil {
		return "", err
	}
	// Opaque Views cannot receive origin-bound browser permissions. Never
	// advertise the resource's requested permissions as a host grant.
	policy.Permissions = nil
	if s.options.PublicBaseURL == "" {
		return "", errors.New("MCP Apps require GATEWAY_PUBLIC_BASE_URL")
	}
	origin, _ := parseOrigin(s.options.PublicBaseURL)
	host, _ := parseOrigin(policy.HostOrigin)
	if origin.String() == host.String() || host.Scheme == "https" && origin.Scheme != "https" {
		return "", errors.New("MCP Apps require a different Gateway origin; HTTPS Console requires an HTTPS GATEWAY_PUBLIC_BASE_URL")
	}
	payload, err := json.Marshal(struct {
		Policy
		Expires int64 `json:"expires"`
	}{policy, time.Now().Add(5 * time.Minute).Unix()})
	if err != nil {
		return "", err
	}
	if len(payload) > 16_384 {
		return "", errors.New("MCP App sandbox policy exceeds 16 KiB")
	}
	token := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, s.keys[0])
	_, _ = mac.Write([]byte(token))
	origin.Path = ProxyPath
	origin.RawQuery = url.Values{"token": {token}, "signature": {base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}}.Encode()
	return origin.String(), nil
}

func (s *Server) readPolicy(r *http.Request) (Policy, bool) {
	token, signature := r.URL.Query().Get("token"), r.URL.Query().Get("signature")
	if len(token) > 32_768 {
		return Policy{}, false
	}
	supplied, err := base64.RawURLEncoding.DecodeString(signature)
	if err != nil {
		return Policy{}, false
	}
	valid := false
	for _, key := range s.keys {
		mac := hmac.New(sha256.New, key)
		_, _ = mac.Write([]byte(token))
		if hmac.Equal(supplied, mac.Sum(nil)) {
			valid = true
			break
		}
	}
	if !valid {
		return Policy{}, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return Policy{}, false
	}
	var signed struct {
		Policy
		Expires int64 `json:"expires"`
	}
	if json.Unmarshal(payload, &signed) != nil || signed.Expires < time.Now().Unix() {
		return Policy{}, false
	}
	return signed.Policy, true
}
