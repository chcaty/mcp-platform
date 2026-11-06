package nodes

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
)

// RevisionTargets resolves ready Gateway Pods only when the configured origin
// names a Kubernetes Service. Local, Compose and external origins are dialed as
// configured by the registry.
func RevisionTargets(provider, baseURL string) func(context.Context) (map[string]string, error) {
	service, err := gatewayService(provider, baseURL, gatewayDiscoveryNamespace())
	if err != nil {
		return func(context.Context) (map[string]string, error) { return nil, err }
	}
	if service == nil {
		return nil
	}
	return func(ctx context.Context) (map[string]string, error) {
		replicas, err := service.replicas(ctx, true)
		if err != nil {
			return nil, err
		}
		targets := make(map[string]string, len(replicas))
		for uid, replica := range replicas {
			targets[uid] = replica.URL
		}
		return targets, nil
	}
}

type serviceOrigin struct {
	name, namespace string
	base            *url.URL
	mu              sync.Mutex
	client          kubernetes.Interface
}

func gatewayService(provider, raw, namespace string) (*serviceOrigin, error) {
	if provider != "kubernetes" {
		return nil, nil
	}
	base, err := url.Parse(raw)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" {
		return nil, nil
	}
	host := strings.TrimSuffix(strings.ToLower(base.Hostname()), ".")
	if host == "localhost" || net.ParseIP(host) != nil {
		return nil, nil
	}
	parts := strings.Split(host, ".")
	switch {
	case len(parts) == 1:
		// Compose may use the Kubernetes driver for MCP workloads while
		// Manager still reaches its own Gateway by a Compose service name.
		if !inClusterNetwork() {
			return nil, nil
		}
	case len(parts) == 2 && parts[1] == namespace:
		if !inClusterNetwork() {
			return nil, nil
		}
	case len(parts) >= 3 && parts[2] == "svc":
		if len(parts) > 3 && !clusterDNSSuffix(strings.Join(parts[2:], ".")) {
			return nil, fmt.Errorf("cannot verify Gateway cluster DNS suffix for %s; use %s.%s.svc for this Service", host, parts[0], parts[1])
		}
		namespace = parts[1]
	default:
		return nil, nil
	}
	if len(validation.IsDNS1123Label(parts[0])) != 0 || len(validation.IsDNS1123Label(namespace)) != 0 {
		return nil, nil
	}
	if base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return nil, fmt.Errorf("invalid Gateway Service origin")
	}
	return &serviceOrigin{
		name: parts[0], namespace: namespace, base: base,
	}, nil
}

func inClusterNetwork() bool {
	return os.Getenv("KUBERNETES_SERVICE_HOST") != "" && os.Getenv("KUBERNETES_SERVICE_PORT") != ""
}

func clusterDNSSuffix(suffix string) bool {
	if suffix == "svc.cluster.local" {
		return true
	}
	// A cluster with a custom DNS domain puts svc.<domain> in Pod searches.
	config, _ := os.ReadFile("/etc/resolv.conf")
	for line := range strings.SplitSeq(string(config), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] != "search" {
			continue
		}
		for _, domain := range fields[1:] {
			if strings.EqualFold(strings.TrimSuffix(domain, "."), suffix) {
				return true
			}
		}
	}
	return false
}

func (s *serviceOrigin) kubeClient() (kubernetes.Interface, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var err error
	if s.client == nil {
		s.client, err = gatewayDiscoveryClient()
	}
	return s.client, err
}

func (s *serviceOrigin) replicas(ctx context.Context, readyOnly bool) (map[string]Input, error) {
	client, err := s.kubeClient()
	if err != nil {
		return nil, err
	}
	svc, err := client.CoreV1().Services(s.namespace).Get(ctx, s.name, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	if svc.UID == "" || len(svc.Spec.Selector) == 0 || svc.Spec.Type == corev1.ServiceTypeExternalName {
		return nil, fmt.Errorf("Gateway Service %s/%s must select Pods", s.namespace, s.name)
	}
	servicePort := s.base.Port()
	if servicePort == "" {
		servicePort = "80"
		if s.base.Scheme == "https" {
			servicePort = "443"
		}
	}
	var portName string
	found := false
	for _, port := range svc.Spec.Ports {
		if port.Protocol == corev1.ProtocolTCP && strconv.Itoa(int(port.Port)) == servicePort {
			portName, found = port.Name, true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("Gateway Service %s/%s has no TCP port %s", s.namespace, s.name, servicePort)
	}
	list, err := client.DiscoveryV1().EndpointSlices(s.namespace).List(ctx, metav1.ListOptions{
		LabelSelector: labels.Set{discoveryv1.LabelServiceName: s.name}.String(),
	})
	if err != nil {
		return nil, err
	}
	ready := make(map[string]Input)
	for _, slice := range list.Items {
		owner := metav1.GetControllerOf(&slice)
		if slice.Labels[discoveryv1.LabelServiceName] != s.name || slice.Namespace != s.namespace ||
			owner == nil || owner.APIVersion != "v1" || owner.Kind != "Service" || owner.Name != s.name || owner.UID != svc.UID ||
			slice.Labels[discoveryv1.LabelManagedBy] != "endpointslice-controller.k8s.io" {
			return nil, fmt.Errorf("EndpointSlice %s is not controlled by Gateway Service %s/%s", slice.Name, s.namespace, s.name)
		}
		for _, port := range slice.Ports {
			if (port.Name == nil && portName != "") || (port.Name != nil && *port.Name != portName) || (port.Protocol != nil && *port.Protocol != corev1.ProtocolTCP) {
				continue
			}
			if port.Port == nil || *port.Port <= 0 || *port.Port > 65535 {
				return nil, fmt.Errorf("invalid endpoint port on Gateway EndpointSlice %s", slice.Name)
			}
			if err := s.addEndpoints(ready, slice, int(*port.Port), readyOnly); err != nil {
				return nil, err
			}
		}
	}
	if len(ready) == 0 {
		return nil, fmt.Errorf("no ready endpoints for Gateway Service %s/%s", s.namespace, s.name)
	}
	return ready, nil
}

func (s *serviceOrigin) addEndpoints(ready map[string]Input, slice discoveryv1.EndpointSlice, port int, readyOnly bool) error {
	for _, ep := range slice.Endpoints {
		// Kubernetes specifies nil readiness as ready for EndpointSlice consumers.
		if (readyOnly && ep.Conditions.Ready != nil && !*ep.Conditions.Ready) || (ep.Conditions.Terminating != nil && *ep.Conditions.Terminating) {
			continue
		}
		pod := ep.TargetRef
		if pod == nil || pod.Kind != "Pod" || (pod.APIVersion != "" && pod.APIVersion != "v1") || pod.Namespace != s.namespace || pod.Name == "" || pod.UID == "" || len(ep.Addresses) == 0 {
			return fmt.Errorf("Gateway EndpointSlice %s has a ready endpoint without a Pod identity", slice.Name)
		}
		for _, address := range ep.Addresses {
			ip, err := netip.ParseAddr(address)
			if err != nil || !ip.IsGlobalUnicast() || ip.Zone() != "" || ip.Is4In6() ||
				!((ip.Is4() && slice.AddressType == discoveryv1.AddressTypeIPv4) || (ip.Is6() && slice.AddressType == discoveryv1.AddressTypeIPv6)) {
				return fmt.Errorf("invalid Pod address on Gateway EndpointSlice %s", slice.Name)
			}
			base := *s.base
			base.Host = net.JoinHostPort(ip.String(), strconv.Itoa(port))
			candidate := Input{ID: pod.Name, URL: base.String()}
			// A Pod can occur in overlapping or dual-stack slices during a
			// rollout. Choose one deterministic address for that incarnation.
			if old, ok := ready[string(pod.UID)]; !ok || candidate.URL < old.URL {
				ready[string(pod.UID)] = candidate
			}
		}
	}
	return nil
}
