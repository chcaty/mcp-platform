package sandbox

import "testing"

func TestPolicyRejectsCSPInjectionAndAcceptsDeclaredOrigins(t *testing.T) {
	for _, source := range []string{"https://api.example; script-src *", "https://user:secret@example.com", "https://example.com/path", "javascript:alert(1)", "https://*.example.com.evil *"} {
		if err := (Policy{HostOrigin: "https://console.example", CSP: map[string][]string{"connectDomains": {source}}}).validate(); err == nil {
			t.Errorf("accepted %q", source)
		}
	}
	for _, source := range []string{"https://api.example", "http://localhost:8080", "http://[::1]:8080", "wss://api.example", "https://*.example.com"} {
		if err := (Policy{HostOrigin: "https://console.example", CSP: map[string][]string{"connectDomains": {source}}}).validate(); err != nil {
			t.Errorf("rejected %q: %v", source, err)
		}
	}
}
