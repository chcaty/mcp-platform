package registryprobe

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRegistryHost(t *testing.T) {
	cases := []struct {
		name      string
		namespace string
		want      string
		wantErr   bool
	}{
		{name: "host and namespace", namespace: "192.168.5.15:30500/mcp", want: "192.168.5.15:30500"},
		{name: "host only", namespace: "192.168.5.15:30500", want: "192.168.5.15:30500"},
		{name: "with scheme", namespace: "https://registry.example.com/mcp", want: "registry.example.com"},
		{name: "trailing slash", namespace: "harbor.internal:443/", want: "harbor.internal:443"},
		{name: "surrounding space", namespace: "  registry.local/mcp  ", want: "registry.local"},
		{name: "empty", namespace: "", wantErr: true},
		{name: "local registry on the default port", namespace: "localhost/mcp", want: "localhost"},
		{name: "bare namespace", namespace: "mcp", wantErr: true},
		{name: "bare nested namespace", namespace: "mcp/team", wantErr: true},
		{name: "single label service is not a registry", namespace: "registry/mcp", wantErr: true},
		{name: "whitespace only", namespace: "   ", wantErr: true},
		{name: "userinfo is not a registry", namespace: "user:pass@host/mcp", wantErr: true},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			got, err := RegistryHost(item.namespace)
			if item.wantErr {
				if err == nil {
					t.Fatalf("RegistryHost(%q) = %q, want an error", item.namespace, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("RegistryHost(%q) error = %v", item.namespace, err)
			}
			if got != item.want {
				t.Fatalf("RegistryHost(%q) = %q, want %q", item.namespace, got, item.want)
			}
		})
	}
}

// registryServer answers /v2/ with the given status and counts the attempts, so
// the tests can tell which scheme and URL were used.
func registryServer(t *testing.T, status int) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(status)
	}))
	t.Cleanup(server.Close)
	return server
}

func TestProbeAnonymousRegistry(t *testing.T) {
	server := registryServer(t, http.StatusOK)
	host := strings.TrimPrefix(server.URL, "http://")

	status := Probe(context.Background(), host+"/mcp", 0)
	if status.Status != StatusOK {
		t.Fatalf("status = %#v, want ok", status)
	}
	if status.Host != host {
		t.Fatalf("host = %q, want %q", status.Host, host)
	}
	if status.URL != "http://"+host+"/v2/" {
		t.Fatalf("url = %q, want the plain-HTTP endpoint (TLS is attempted first)", status.URL)
	}
	if !strings.Contains(status.Detail, "anonymous") {
		t.Fatalf("detail = %q, want an anonymous-access note", status.Detail)
	}
}

func TestProbeCredentialProtectedRegistryCountsAsReachable(t *testing.T) {
	server := registryServer(t, http.StatusUnauthorized)
	host := strings.TrimPrefix(server.URL, "http://")

	status := Probe(context.Background(), host+"/mcp", 0)
	// Harbor answers 401 without a token; that is a healthy registry, and the
	// push path supplies the credentials separately.
	if status.Status != StatusOK {
		t.Fatalf("status = %#v, want ok for a 401 registry", status)
	}
	if !strings.Contains(status.Detail, "credentials") {
		t.Fatalf("detail = %q, want a credentials note", status.Detail)
	}
}

func TestProbeTLSRegistry(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)

	host := strings.TrimPrefix(server.URL, "https://")
	// The client is injected rather than swapped into probeClient, so this test
	// cannot leak a self-signed trust decision into another probe.
	status := probeWithClient(context.Background(), host+"/mcp", 0, server.Client())
	if status.Status != StatusOK {
		t.Fatalf("status = %#v, want ok", status)
	}
	if status.URL != "https://"+host+"/v2/" {
		t.Fatalf("url = %q, want the TLS endpoint", status.URL)
	}
}

func TestProbeReportsServerErrors(t *testing.T) {
	server := registryServer(t, http.StatusInternalServerError)
	host := strings.TrimPrefix(server.URL, "http://")

	status := Probe(context.Background(), host+"/mcp", 0)
	if status.Status != StatusError {
		t.Fatalf("status = %#v, want error for a 500", status)
	}
	if status.Error != "HTTP 500" {
		t.Fatalf("error = %q, want the HTTP status", status.Error)
	}
}

func TestProbeReportsUnreachableRegistry(t *testing.T) {
	server := registryServer(t, http.StatusOK)
	host := strings.TrimPrefix(server.URL, "http://")
	server.Close() // nothing listens on that port any more

	status := Probe(context.Background(), host+"/mcp", 1000)
	if status.Status != StatusError {
		t.Fatalf("status = %#v, want error", status)
	}
	if !strings.HasPrefix(status.Error, "unreachable:") {
		t.Fatalf("error = %q, want an unreachable reason", status.Error)
	}
	if !strings.Contains(status.Error, "https:") || !strings.Contains(status.Error, "http:") {
		t.Fatalf("error = %q, want both attempts reported", status.Error)
	}
	// Nothing answered, so there is no endpoint to name: a URL here would claim
	// one scheme was reachable.
	if status.URL != "" {
		t.Fatalf("url = %q, want no URL when nothing answered", status.URL)
	}
}

// TestProbeReportsForeignServerOnThePort pins the documented rule: a server that
// answers but is not a registry is reported, not retried on the other scheme.
func TestProbeReportsForeignServerOnThePort(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(server.Close)

	host := strings.TrimPrefix(server.URL, "https://")
	status := probeWithClient(context.Background(), host+"/mcp", 0, server.Client())
	if status.Status != StatusError {
		t.Fatalf("status = %#v, want error for a foreign server", status)
	}
	if status.Error != "HTTP 404" {
		t.Fatalf("error = %q, want the HTTP status", status.Error)
	}
	if status.URL != "https://"+host+"/v2/" {
		t.Fatalf("url = %q, want the endpoint that answered", status.URL)
	}
}

func TestProbeRejectsABareNamespace(t *testing.T) {
	status := Probe(context.Background(), "mcp/team", 0)
	if status.Status != StatusError {
		t.Fatalf("status = %#v, want error", status)
	}
	if !strings.Contains(status.Error, "no registry host") {
		t.Fatalf("error = %q, want the missing-host reason", status.Error)
	}
	if status.URL != "" {
		t.Fatalf("url = %q, want no URL for a namespace without a host", status.URL)
	}
}

func TestProbeWithoutNamespaceSkipsTheNetwork(t *testing.T) {
	status := Probe(context.Background(), "", 0)
	if status.Status != StatusError {
		t.Fatalf("status = %#v, want error", status)
	}
	if status.Error != "no image registry configured" {
		t.Fatalf("error = %q, want the configuration reason", status.Error)
	}
}
