package runtime

import (
	"reflect"
	"testing"

	"github.com/mcp-platform/contracts"
)

// TestInternalURL covers the single- vs multi-endpoint derivation: a
// multi-endpoint manifest publishes the container base URL, while a manifest
// with at most one endpoint appends the Gateway path.
func TestInternalURL(t *testing.T) {
	const base = "http://172.18.0.5:8080"
	cases := []struct {
		name string
		spec contracts.McpRuntimeSpec
		want string
	}{
		{
			name: "no endpoints uses the default gateway path",
			spec: contracts.McpRuntimeSpec{Port: 8080},
			want: base + "/mcp",
		},
		{
			name: "declared mcpPath wins",
			spec: contracts.McpRuntimeSpec{Port: 8080, McpPath: "/sse"},
			want: base + "/sse",
		},
		{
			name: "single endpoint publishes the base URL",
			spec: contracts.McpRuntimeSpec{Port: 8080, Endpoints: []contracts.McpEndpointSpec{{Path: "/one"}}},
			want: base,
		},
		{
			name: "multiple endpoints publish the base URL",
			spec: contracts.McpRuntimeSpec{Port: 8080, Endpoints: []contracts.McpEndpointSpec{{Path: "/one"}, {Path: "/two"}}},
			want: base,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := internalURL(base, testCase.spec); got != testCase.want {
				t.Fatalf("internalURL() = %q, want %q", got, testCase.want)
			}
		})
	}
}

// TestSplitLogLines covers the docker/kubectl log-line splitting, including
// CRLF and blank-line handling.
func TestSplitLogLines(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  []string
	}{
		{name: "empty", input: "", want: nil},
		{name: "single line", input: "hello", want: []string{"hello"}},
		{name: "lf separated", input: "a\nb\nc", want: []string{"a", "b", "c"}},
		{name: "crlf separated", input: "a\r\nb\r\n", want: []string{"a", "b"}},
		{name: "blank lines dropped", input: "a\n\n\nb\n", want: []string{"a", "b"}},
		{name: "trailing newline only", input: "\n", want: nil},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got := splitLogLines(testCase.input)
			if len(got) == 0 && len(testCase.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, testCase.want) {
				t.Fatalf("splitLogLines(%q) = %#v, want %#v", testCase.input, got, testCase.want)
			}
		})
	}
}
