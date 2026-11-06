package nodes

import (
	"errors"
	"reflect"
	"testing"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	"k8s.io/utils/ptr"
)

func TestGatewayServiceOrigins(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "10.96.0.1")
	t.Setenv("KUBERNETES_SERVICE_PORT", "443")
	for _, tc := range []struct{ provider, url, service, ns string }{
		{"kubernetes", "http://edge:8090", "edge", "platform"},
		{"kubernetes", "http://edge.platform:8090", "edge", "platform"},
		{"kubernetes", "https://edge.team.svc", "edge", "team"},
		{"kubernetes", "http://edge.platform.svc.cluster.local.:8090", "edge", "platform"},
		{"docker", "http://edge:8090", "", ""},
		{"kubernetes", "http://localhost:8090", "", ""},
		{"kubernetes", "http://[::1]:8090", "", ""},
		{"kubernetes", "https://api.example.org", "", ""},
	} {
		t.Run(tc.provider+"/"+tc.url, func(t *testing.T) {
			got, err := gatewayService(tc.provider, tc.url, "platform")
			if err != nil {
				t.Fatal(err)
			}
			if tc.service == "" {
				if got != nil {
					t.Fatalf("external origin treated as Service: %+v", got)
				}
				return
			}
			if got == nil || got.name != tc.service || got.namespace != tc.ns {
				t.Fatalf("resolved Service = %+v", got)
			}
		})
	}
}

func TestComposeKubernetesDriverKeepsItsGatewayOrigin(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("KUBERNETES_SERVICE_PORT", "")
	if RevisionTargets("kubernetes", "http://gateway-go:8090") != nil {
		t.Fatal("Compose Gateway incorrectly used the workload cluster for route acknowledgement")
	}
}

func TestAmbiguousClusterDNSCannotAcknowledgeThroughService(t *testing.T) {
	resolve := RevisionTargets("kubernetes", "https://edge.platform.svc.unrelated.invalid")
	if resolve == nil {
		t.Fatal("unverified Service DNS was treated as an ordinary endpoint")
	}
	if _, err := resolve(t.Context()); err == nil {
		t.Fatal("unverified Service DNS accepted")
	}
}

func gatewayEndpoint(name, address string) discoveryv1.Endpoint {
	return discoveryv1.Endpoint{
		Addresses:  []string{address},
		TargetRef:  &corev1.ObjectReference{Kind: "Pod", Name: name, UID: types.UID("uid-" + name), Namespace: "platform"},
		Conditions: discoveryv1.EndpointConditions{Ready: ptr.To(true)},
	}
}

func gatewayObjects() (*corev1.Service, *discoveryv1.EndpointSlice) {
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "edge", Namespace: "platform", UID: "service-1"},
		Spec: corev1.ServiceSpec{Selector: map[string]string{"app": "edge"}, Ports: []corev1.ServicePort{
			{Name: "metrics", Protocol: corev1.ProtocolTCP, Port: 9090}, {Name: "mcp", Protocol: corev1.ProtocolTCP, Port: 8090},
		}},
	}
	slice := &discoveryv1.EndpointSlice{
		ObjectMeta: metav1.ObjectMeta{Name: "edge-1", Namespace: "platform",
			Labels:          map[string]string{discoveryv1.LabelServiceName: "edge", discoveryv1.LabelManagedBy: "endpointslice-controller.k8s.io"},
			OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(svc, corev1.SchemeGroupVersion.WithKind("Service"))},
		}, AddressType: discoveryv1.AddressTypeIPv4,
		Ports: []discoveryv1.EndpointPort{
			{Name: ptr.To("metrics"), Port: ptr.To(int32(9999))}, {Name: ptr.To("mcp"), Port: ptr.To(int32(18090))},
		},
		Endpoints: []discoveryv1.Endpoint{gatewayEndpoint("a", "10.1.0.1"), gatewayEndpoint("b", "10.1.0.2")},
	}
	return svc, slice
}

func testService(client kubernetes.Interface) *serviceOrigin {
	service, _ := gatewayService("kubernetes", "http://edge.platform.svc:8090", "platform")
	service.client = client
	return service
}

func TestServiceEndpointsOnlyProbeReadyGatewayBackends(t *testing.T) {
	svc, slice := gatewayObjects()
	down := gatewayEndpoint("down", "10.1.0.3")
	down.Conditions.Ready = ptr.To(false)
	leaving := gatewayEndpoint("leaving", "10.1.0.4")
	leaving.Conditions.Terminating = ptr.To(true)
	slice.Endpoints = append(slice.Endpoints, down, leaving, slice.Endpoints[0])
	v6 := slice.DeepCopy()
	v6.Name = "edge-v6"
	v6.AddressType = discoveryv1.AddressTypeIPv6
	v6.Endpoints = []discoveryv1.Endpoint{gatewayEndpoint("c", "fd00::3")}
	other := slice.DeepCopy()
	other.Name = "workload"
	other.Labels[discoveryv1.LabelServiceName] = "different-service"
	other.Endpoints = []discoveryv1.Endpoint{gatewayEndpoint("other", "10.5.0.1")}
	client := fake.NewSimpleClientset(svc, slice, v6, other)
	got, err := testService(client).replicas(t.Context(), true)
	want := map[string]Input{
		"uid-a": {ID: "a", URL: "http://10.1.0.1:18090"},
		"uid-b": {ID: "b", URL: "http://10.1.0.2:18090"},
		"uid-c": {ID: "c", URL: "http://[fd00::3]:18090"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("ready = %+v, err = %v", got, err)
	}
	actions := client.Actions()
	if len(actions) != 2 || actions[0].(k8stesting.GetAction).GetName() != "edge" || actions[1].GetNamespace() != "platform" || actions[1].(k8stesting.ListAction).GetListRestrictions().Labels.String() != "kubernetes.io/service-name=edge" {
		t.Fatalf("API actions = %+v", actions)
	}
}

func TestServiceEndpointsRejectAmbiguousBackends(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*discoveryv1.EndpointSlice)
	}{
		{"recreated Service", func(s *discoveryv1.EndpointSlice) { s.OwnerReferences[0].UID = "old-service" }},
		{"unowned slice", func(s *discoveryv1.EndpointSlice) { s.OwnerReferences = nil }},
		{"wrong controller", func(s *discoveryv1.EndpointSlice) { s.Labels[discoveryv1.LabelManagedBy] = "other" }},
		{"foreign Pod", func(s *discoveryv1.EndpointSlice) { s.Endpoints[0].TargetRef.Namespace = "other" }},
		{"missing Pod UID", func(s *discoveryv1.EndpointSlice) { s.Endpoints[0].TargetRef.UID = "" }},
		{"metadata address", func(s *discoveryv1.EndpointSlice) { s.Endpoints[0].Addresses = []string{"169.254.169.254"} }},
		{"FQDN", func(s *discoveryv1.EndpointSlice) {
			s.AddressType = discoveryv1.AddressTypeFQDN
			s.Endpoints[0].Addresses = []string{"example.org"}
		}},
		{"zero ready", func(s *discoveryv1.EndpointSlice) { s.Endpoints = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, slice := gatewayObjects()
			tc.change(slice)
			got, err := testService(fake.NewSimpleClientset(svc, slice)).replicas(t.Context(), true)
			if err == nil || got != nil {
				t.Fatalf("ready = %+v, err = %v", got, err)
			}
		})
	}
}

func TestServiceEndpointsPropagateDiscoveryError(t *testing.T) {
	svc, slice := gatewayObjects()
	client := fake.NewSimpleClientset(svc, slice)
	failure := errors.New("API unavailable")
	client.PrependReactor("list", "endpointslices", func(k8stesting.Action) (bool, runtime.Object, error) { return true, nil, failure })
	got, err := testService(client).replicas(t.Context(), true)
	if !errors.Is(err, failure) || got != nil {
		t.Fatalf("ready = %+v, err = %v", got, err)
	}
}
