package gatewaynodes

import (
	"context"
	"errors"
	"reflect"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func gatewayPod(name, ip string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: "mcp-hpa",
			Labels:    map[string]string{"app.kubernetes.io/component": "gateway"},
		},
		Status: corev1.PodStatus{PodIP: ip},
	}
}

// TestDiscoverGatewayPodsMapsEveryReplica pins the only thing the Settings panel
// needs: one entry per Gateway replica, addressed by its own pod IP and the
// Gateway port — no Service name in between, or a failing replica would stay
// invisible.
func TestDiscoverGatewayPodsMapsEveryReplica(t *testing.T) {
	t.Parallel()
	client := fake.NewSimpleClientset(
		gatewayPod("mcp-gateway-go-a", "10.1.243.201"),
		gatewayPod("mcp-gateway-go-b", "10.1.243.211"),
		// A pod the scheduler has not given an address yet cannot be probed.
		gatewayPod("mcp-gateway-go-pending", ""),
	)

	got := discoverGatewayPods(context.Background(), client, "mcp-hpa", 8090)
	want := []GatewayNodeInput{
		{ID: "mcp-gateway-go-a", URL: "http://10.1.243.201:8090"},
		{ID: "mcp-gateway-go-b", URL: "http://10.1.243.211:8090"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("discoverGatewayPods = %v, want %v (pending pods must be skipped)", got, want)
	}
}

// TestDiscoverGatewayPodsAsksForTheGatewaySelector pins that the call filters by
// the chart's Gateway label. Without the selector the Manager would probe every
// pod in the namespace, including the MCPs it just deployed.
func TestDiscoverGatewayPodsAsksForTheGatewaySelector(t *testing.T) {
	t.Parallel()
	client := fake.NewSimpleClientset(gatewayPod("mcp-gateway-go-a", "10.1.243.201"))

	var seen []string
	client.PrependReactor("list", "pods", func(action k8stesting.Action) (bool, k8sruntime.Object, error) {
		if list, ok := action.(k8stesting.ListAction); ok {
			seen = append(seen, list.GetListRestrictions().Labels.String())
		}
		return false, nil, nil // fall through to the default reactor
	})

	if got := discoverGatewayPods(context.Background(), client, "mcp-hpa", 8090); len(got) != 1 {
		t.Fatalf("discoverGatewayPods returned %d nodes, want 1", len(got))
	}
	if len(seen) != 1 || seen[0] != gatewayPodSelector {
		t.Fatalf("label selector sent to the API = %v, want [%s]", seen, gatewayPodSelector)
	}
}

// TestDiscoverGatewayPodsDegradesOnAPIFailure pins the contract the caller
// depends on: discovery never errors and never returns a partial answer, so a
// broken API server leaves the static GATEWAY_NODES list in charge.
func TestDiscoverGatewayPodsDegradesOnAPIFailure(t *testing.T) {
	t.Parallel()
	client := fake.NewSimpleClientset()
	client.PrependReactor("list", "pods", func(k8stesting.Action) (bool, k8sruntime.Object, error) {
		return true, nil, errors.New("apiserver is down")
	})

	if got := discoverGatewayPods(context.Background(), client, "mcp-hpa", 8090); got != nil {
		t.Fatalf("discoverGatewayPods = %v, want nil on failure", got)
	}
}

// TestDiscoverGatewayPodsWithoutAClient: a caller that could not build a client
// passes nil, which must be a no-op rather than a panic.
func TestDiscoverGatewayPodsWithoutAClient(t *testing.T) {
	t.Parallel()
	if got := discoverGatewayPods(context.Background(), nil, "mcp-hpa", 8090); got != nil {
		t.Fatalf("discoverGatewayPods(nil client) = %v, want nil", got)
	}
}

// TestGatewayDiscoveryPort pins the port resolution used to build each probe
// address: GATEWAY_PORT wins, then the port of GATEWAY_INTERNAL_URL, then the
// chart default.
func TestGatewayDiscoveryPort(t *testing.T) {
	cases := []struct {
		name     string
		envPort  string
		internal string
		want     int
	}{
		{"gateway port wins", "9000", "http://gw:8091", 9000},
		{"falls back to the internal url", "", "http://mcp-gateway:8091", 8091},
		{"chart default", "", "", gatewayDefaultPort},
		{"invalid port falls through", "notaport", "http://mcp-gateway:8092", 8092},
		{"out-of-range port falls through", "70000", "http://mcp-gateway:8093", 8093},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GATEWAY_PORT", tc.envPort)
			t.Setenv("GATEWAY_INTERNAL_URL", tc.internal)
			if got := gatewayDiscoveryPort(); got != tc.want {
				t.Fatalf("gatewayDiscoveryPort() = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestGatewayPortFromURL pins the URL-derived port, including the fallbacks a
// malformed GATEWAY_INTERNAL_URL must not turn into a bad probe address.
func TestGatewayPortFromURL(t *testing.T) {
	t.Parallel()
	cases := []struct {
		raw      string
		fallback int
		want     int
	}{
		{"http://mcp-gateway:8091", 8090, 8091},
		{"http://mcp-gateway", 8090, 8090},       // no port → fallback
		{"::not a url::", 8090, 8090},            // unparsable → fallback
		{"", 8090, 8090},                         // empty → fallback
		{"http://mcp-gateway:0", 8090, 8090},     // unusable port → fallback
		{"http://mcp-gateway:99999", 8090, 8090}, // out of range → fallback
	}
	for _, tc := range cases {
		if got := GatewayPortFromURL(tc.raw, tc.fallback); got != tc.want {
			t.Errorf("GatewayPortFromURL(%q, %d) = %d, want %d", tc.raw, tc.fallback, got, tc.want)
		}
	}
}
