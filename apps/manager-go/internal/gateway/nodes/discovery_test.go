package nodes

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	discoveryv1 "k8s.io/api/discovery/v1"
	"k8s.io/utils/ptr"
)

func useExternalKubeconfig(t *testing.T, server string) {
	t.Helper()
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("KUBERNETES_SERVICE_PORT", "")
	path := filepath.Join(t.TempDir(), "workload-config")
	config := `apiVersion: v1
kind: Config
clusters:
- name: workloads
  cluster: {server: %q}
contexts:
- name: workloads
  context: {cluster: workloads}
current-context: workloads
`
	if err := os.WriteFile(path, []byte(fmt.Sprintf(config, server)), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBECONFIG", path)
}

func TestGatewayDiscoveryClientUsesPlatformClusterInsidePod(t *testing.T) {
	useExternalKubeconfig(t, "https://workloads.invalid")
	client, err := gatewayDiscoveryClient()
	if err != nil || client.CoreV1().RESTClient().Get().URL().Host != "workloads.invalid" {
		t.Fatalf("external client did not use kubeconfig: %v", err)
	}
	t.Setenv("KUBERNETES_SERVICE_HOST", "10.96.0.1")
	t.Setenv("KUBERNETES_SERVICE_PORT", "443")
	client, err = gatewayDiscoveryClient()
	// Outside a Pod the service account may be unavailable. It must never
	// silently select the unrelated kubeconfig after a service-account error.
	if err == nil && client.CoreV1().RESTClient().Get().URL().Host != "10.96.0.1:443" {
		t.Fatal("Gateway discovery used the workload cluster from inside a Pod")
	}
}

func TestDiscoverIncludesUnreadyGatewayForDiagnostics(t *testing.T) {
	svc, slice := gatewayObjects()
	slice.Endpoints[1].Conditions.Ready = ptr.To(false)
	leaving := gatewayEndpoint("terminating", "10.1.0.3")
	leaving.Conditions.Terminating = ptr.To(true)
	slice.Endpoints = append(slice.Endpoints, leaving)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/namespaces/platform/services/edge":
			json.NewEncoder(w).Encode(svc)
		case "/apis/discovery.k8s.io/v1/namespaces/platform/endpointslices":
			json.NewEncoder(w).Encode(&discoveryv1.EndpointSliceList{Items: []discoveryv1.EndpointSlice{*slice}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	useExternalKubeconfig(t, api.URL)
	t.Setenv("GATEWAY_INTERNAL_URL", "http://edge.platform.svc:8090")
	t.Setenv("RUNTIME_PROVIDER", "kubernetes")
	want := []Input{
		{ID: "a", URL: "http://10.1.0.1:18090"},
		{ID: "b", URL: "http://10.1.0.2:18090"},
	}
	if got := Discover(nil); !reflect.DeepEqual(got, want) {
		t.Fatalf("discovered diagnostic nodes = %+v, want %+v", got, want)
	}
}
