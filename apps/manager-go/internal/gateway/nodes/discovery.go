package nodes

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"time"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

// Discover lists Gateway replicas for the Settings page. If discovery fails,
// the caller can still display its configured Service or external addresses.
func Discover(ctx context.Context) []Input {
	service, err := gatewayService(os.Getenv("RUNTIME_PROVIDER"), os.Getenv("GATEWAY_INTERNAL_URL"), gatewayDiscoveryNamespace())
	if err != nil || service == nil || service.base.Scheme != "http" {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	replicas, err := service.replicas(ctx, false)
	if err != nil {
		slog.Warn("Gateway endpoint discovery failed", "error", err)
		return nil
	}
	inputs := make([]Input, 0, len(replicas))
	for _, input := range replicas {
		inputs = append(inputs, input)
	}
	slices.SortFunc(inputs, func(a, b Input) int { return cmp.Compare(a.ID, b.ID) })
	return inputs
}

// The Gateway's Service DNS belongs to the platform cluster, even when a
// separate kubeconfig targets another cluster for managed workloads.
func gatewayDiscoveryClient() (kubernetes.Interface, error) {
	var config *rest.Config
	var err error
	if inClusterNetwork() {
		config, err = rest.InClusterConfig()
	} else {
		rules := clientcmd.NewDefaultClientConfigLoadingRules()
		config, err = clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, &clientcmd.ConfigOverrides{}).ClientConfig()
	}
	if err != nil {
		return nil, fmt.Errorf("loading Kubernetes configuration: %w", err)
	}
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("creating Kubernetes client: %w", err)
	}
	return client, nil
}

// gatewayDiscoveryNamespace resolves the namespace that holds the Gateway pods.
// The pod's projected service account namespace wins, then `MCP_KUBE_NAMESPACE`,
// then `default` — mirroring `managerNamespace` in the TypeScript.
func gatewayDiscoveryNamespace() string {
	if data, err := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/namespace"); err == nil {
		if namespace := strings.TrimSpace(string(data)); namespace != "" {
			return namespace
		}
	}
	if namespace := strings.TrimSpace(os.Getenv("MCP_KUBE_NAMESPACE")); namespace != "" {
		return namespace
	}
	return "default"
}
