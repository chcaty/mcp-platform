package kubernetes

import (
	"testing"
)

// TestToKubernetesMemory pins the Docker → Kubernetes memory translation.
//
// This is the translation the TypeScript driver documents as load-bearing:
// emitting a bare "512m" would set the Pod memory limit to 1 byte and kill every
// rollout, so the Docker binary suffix must become a Kubernetes binary suffix.
func TestToKubernetesMemory(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{input: "512m", want: "512Mi"},
		{input: "2g", want: "2Gi"},
		{input: "512mb", want: "512Mi"},
		{input: "1k", want: "1Ki"},
		{input: "1t", want: "1Ti"},
		{input: "1.5g", want: "1610612736"},
		{input: "1024", want: "1024"},
		// Already-Kubernetes quantities pass through untouched…
		{input: "512Mi", want: "512Mi"},
		{input: "129e6", want: "129e6"},
		{input: " 256Mi ", want: "256Mi"},
		// …but the Docker pattern is case-insensitive, so a bare "1G" is read as
		// the Docker binary suffix and becomes "1Gi" (the TypeScript behaves the
		// same way). A Kubernetes-style value must carry its "i" to survive.
		{input: "1G", want: "1Gi"},
		// A signed quantity is not Docker syntax, so it is passed through for the
		// API server to reject rather than being silently rewritten.
		{input: "-5m", want: "-5m"},
	}
	for _, testCase := range cases {
		t.Run(testCase.input, func(t *testing.T) {
			got, err := toKubernetesMemory(testCase.input)
			if err != nil {
				t.Fatalf("toKubernetesMemory(%q) returned error: %v", testCase.input, err)
			}
			if got != testCase.want {
				t.Fatalf("toKubernetesMemory(%q) = %q, want %q", testCase.input, got, testCase.want)
			}
		})
	}
}

// TestToKubernetesMemoryRejects covers the values that must fail loudly instead
// of being emitted verbatim.
func TestToKubernetesMemoryRejects(t *testing.T) {
	for _, input := range []string{"", "abc", "0", "0m", "512 megabytes"} {
		t.Run(input, func(t *testing.T) {
			if got, err := toKubernetesMemory(input); err == nil {
				t.Fatalf("toKubernetesMemory(%q) = %q, want an error", input, got)
			}
		})
	}
}
