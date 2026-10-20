// Live Gateway replica discovery for Kubernetes platforms.
// Ported from the removed apps/manager/src/control/gateway-node-discovery.ts.

package gatewaynodes

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

// gatewayPodSelector is the label the Helm chart puts on the Gateway
// data-plane pods.
const gatewayPodSelector = "app.kubernetes.io/component=gateway"

// gatewayDiscoveryTimeout bounds the API call. The TypeScript relies on
// kubectl's own timeouts; the Go port adds a short deadline so a wedged API
// server cannot block the Settings page.
const gatewayDiscoveryTimeout = 5 * time.Second

// gatewayDefaultPort is the chart/Compose default Gateway container port.
const gatewayDefaultPort = 8090

// discoveryServiceAccountDirectory is the pod path where the kubelet projects
// the service account credentials.
const discoveryServiceAccountDirectory = "/var/run/secrets/kubernetes.io/serviceaccount"

// DiscoverGatewayNodes enumerates the live Gateway replicas when the platform
// can do so (Kubernetes), and returns nil when it cannot.
//
// The chart cannot ship a static per-replica node list: a Deployment's pod names
// change on every rollout, so `GATEWAY_NODES` degrades to a single Service entry
// and the Settings page then reports one node no matter how many replicas run —
// a failing replica stays invisible. Asking the API for the labelled pods is the
// only way to see each one.
//
// Each returned input is one replica's own address (pod IP and the Gateway
// port), because a Deployment pod has no stable per-pod DNS name. The function
// never returns an error and never blocks for long: a non-Kubernetes platform, a
// missing client configuration, a failed call, or a listing without usable pods
// all yield nil so the caller keeps using its configured nodes.
//
// It talks to the API through client-go rather than shelling out to kubectl. The
// TypeScript version spawns kubectl and has to write an in-cluster kubeconfig
// first, because cli-runtime cannot be relied on to consult the mounted service
// account from inside a pod; the typed client reads those credentials directly,
// and this also removes the last kubectl dependency from the Manager.
func DiscoverGatewayNodes(ctx context.Context) []GatewayNodeInput {
	if ctx == nil {
		ctx = context.Background()
	}
	if provider := strings.TrimSpace(os.Getenv("RUNTIME_PROVIDER")); provider != "" && provider != "kubernetes" {
		// Mirrors main.ts, which only wires live discovery when the runtime
		// provider is Kubernetes.
		slog.Debug("gateway node discovery skipped: runtime provider is not kubernetes", "provider", provider)
		return nil
	}

	client, err := gatewayDiscoveryClient()
	if err != nil {
		slog.Warn("gateway node discovery skipped: Kubernetes client is unavailable", "error", err)
		return nil
	}
	return discoverGatewayPods(ctx, client, gatewayDiscoveryNamespace(), gatewayDiscoveryPort())
}

// gatewayDiscoveryClient builds the client used to enumerate the Gateway pods.
//
// Precedence matches what the kubectl version did: an operator-provided
// kubeconfig (KUBECONFIG or the standard locations) wins, and a Manager running
// inside a pod falls back to its projected service account. Both cases are what
// clientcmd's deferred loading already implements, so the ~70 lines the
// TypeScript needed to render an in-cluster kubeconfig by hand are gone.
func gatewayDiscoveryClient() (kubernetes.Interface, error) {
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	config, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, &clientcmd.ConfigOverrides{}).ClientConfig()
	if err != nil {
		return nil, fmt.Errorf("loading Kubernetes configuration: %w", err)
	}
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("creating Kubernetes client: %w", err)
	}
	return client, nil
}

// discoverGatewayPods is the testable core: it lists the labelled Gateway pods
// through the typed API and turns each one into a probe address. Any failure is
// reported and degrades to nil, because the caller has static nodes to fall back
// to and the Settings page must never break over a discovery problem.
func discoverGatewayPods(ctx context.Context, client kubernetes.Interface, namespace string, port int) []GatewayNodeInput {
	if client == nil {
		return nil
	}
	runCtx, cancel := context.WithTimeout(ctx, gatewayDiscoveryTimeout)
	defer cancel()

	list, err := client.CoreV1().Pods(namespace).List(runCtx, metav1.ListOptions{LabelSelector: gatewayPodSelector})
	if err != nil {
		slog.Warn("gateway node discovery failed", "namespace", namespace, "error", err)
		return nil
	}

	nodes := make([]GatewayNodeInput, 0, len(list.Items))
	for _, pod := range list.Items {
		name := strings.TrimSpace(pod.Name)
		ip := strings.TrimSpace(pod.Status.PodIP)
		if name == "" || ip == "" {
			// A pod without an IP cannot be probed; skip it rather than emit a
			// node address that always fails.
			continue
		}
		// The display address and the probe address are the same here: each row
		// is one replica, so there is nothing to hide behind a Service name.
		nodes = append(nodes, GatewayNodeInput{ID: name, URL: fmt.Sprintf("http://%s:%d", ip, port)})
	}
	if len(nodes) == 0 {
		// Nothing usable to enumerate; the caller falls back to its static list.
		return nil
	}
	slog.Debug("discovered gateway nodes", "namespace", namespace, "nodes", len(nodes))
	return nodes
}

// gatewayDiscoveryNamespace resolves the namespace that holds the Gateway pods.
// The pod's projected service account namespace wins, then `MCP_KUBE_NAMESPACE`,
// then `default` — mirroring `managerNamespace` in the TypeScript.
func gatewayDiscoveryNamespace() string {
	if namespace := discoveryReadTrimmedFile(filepath.Join(discoveryServiceAccountDirectory, "namespace")); namespace != "" {
		return namespace
	}
	if namespace := strings.TrimSpace(os.Getenv("MCP_KUBE_NAMESPACE")); namespace != "" {
		return namespace
	}
	return "default"
}

// gatewayDiscoveryPort resolves the Gateway container port used to build each
// probe address: `GATEWAY_PORT` when it is a valid port, otherwise the port of
// `GATEWAY_INTERNAL_URL` (the TypeScript `gatewayPortFromUrl(gatewayInternalUrl)`),
// otherwise the chart default.
func gatewayDiscoveryPort() int {
	if raw := strings.TrimSpace(os.Getenv("GATEWAY_PORT")); raw != "" {
		if port, err := strconv.Atoi(raw); err == nil && port > 0 && port <= 65535 {
			return port
		}
	}
	return GatewayPortFromURL(os.Getenv("GATEWAY_INTERNAL_URL"), gatewayDefaultPort)
}

// GatewayPortFromURL derives the Gateway container port from the Manager's
// internal Gateway URL (`GATEWAY_INTERNAL_URL`, e.g. `http://mcp-gateway:8090`).
// It returns fallback when the URL is unparsable or carries no usable port, so a
// malformed value still probes something sensible. Mirrors `gatewayPortFromUrl`.
func GatewayPortFromURL(raw string, fallback int) int {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fallback
	}
	port, err := strconv.Atoi(parsed.Port())
	if err != nil || port <= 0 || port > 65535 {
		return fallback
	}
	return port
}

// discoveryReadTrimmedFile reads a file and trims surrounding whitespace,
// returning "" when it is missing or unreadable.
func discoveryReadTrimmedFile(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}
