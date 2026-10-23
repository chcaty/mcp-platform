package gatewaynodes

import (
	"reflect"
	"testing"
)

func TestParseGatewayNodesEnv(t *testing.T) {
	got := ParseGatewayNodesEnv(" primary=http://gateway-1:8090 , http://gateway-2:8090 , , backup=https://gateway-3/mcp ")
	want := []GatewayNodeInput{
		{ID: "primary", URL: "http://gateway-1:8090"},
		{URL: "http://gateway-2:8090"},
		{ID: "backup", URL: "https://gateway-3/mcp"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseGatewayNodesEnv() = %+v, want %+v", got, want)
	}
}

func TestGatewayClusterBaseURLSkipsUnreachableNodes(t *testing.T) {
	tests := []struct {
		name     string
		nodes    []GatewayNodeInput
		internal string
		want     string
	}{
		{
			name: "reachable node wins and retains path prefix",
			nodes: []GatewayNodeInput{
				{URL: "http://127.0.0.1:8090"},
				{URL: "https://gateway.example/edge/"},
			},
			internal: "http://internal.svc:8090",
			want:     "https://gateway.example/edge",
		},
		{name: "internal fallback", internal: "http://gateway.svc:8090", want: "http://gateway.svc:8090"},
		{name: "loopback is not advertised", internal: "http://localhost:8090"},
		{name: "non HTTP scheme is not advertised", internal: "ftp://gateway.svc"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := GatewayClusterBaseURL(tt.nodes, tt.internal); got != tt.want {
				t.Fatalf("GatewayClusterBaseURL() = %q, want %q", got, tt.want)
			}
		})
	}
}
