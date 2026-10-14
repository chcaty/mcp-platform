package buildkitexec

import (
	"strings"
	"testing"
)

// TestIsRetryableBuildFailure pins the transient-vs-config failure split, and
// that an unreachable base image is not retried. Moved here from
// runtime_helpers_test.go with the gateway client's own vocabulary
// ("failed to push") added, since both wordings must keep classifying the same.
func TestIsRetryableBuildFailure(t *testing.T) {
	cases := []struct {
		name   string
		output string
		want   bool
	}{
		{name: "transient push failure", output: "pushing manifest: connection refused", want: true},
		{name: "buildkit push failure", output: "failed to push registry.local/mcp: unexpected EOF", want: true},
		{name: "rate limited", output: "unexpected status from registry: 429 Too Many Requests", want: true},
		{name: "tls misconfiguration", output: "http: server gave HTTP response to HTTPS client", want: false},
		{name: "certificate error", output: "x509: certificate signed by unknown authority", want: false},
		{
			name:   "base image unreachable",
			output: "failed to resolve source metadata for docker.io/library/node:20: i/o timeout",
			want:   false,
		},
		{
			name:   "base image metadata deadline",
			output: "failed to resolve source metadata for docker.io/library/node:20: context deadline exceeded",
			want:   false,
		},
		{name: "plain syntax error", output: "Dockerfile parse error on line 3", want: false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := isRetryableBuildFailure(testCase.output); got != testCase.want {
				t.Fatalf("isRetryableBuildFailure() = %v, want %v", got, testCase.want)
			}
		})
	}
}

// TestBuildFailureHint pins that only the base-image metadata timeout yields a
// hint, and that the hint names the image the operator has to mirror.
func TestBuildFailureHint(t *testing.T) {
	hint := buildFailureHint("failed to resolve source metadata for docker.io/library/node:20: i/o timeout")
	if hint == "" {
		t.Fatal("buildFailureHint() = empty, want an actionable hint")
	}
	if !strings.Contains(hint, "docker.io/library/node") {
		t.Fatalf("buildFailureHint() = %q, want it to name the base image", hint)
	}
	if got := buildFailureHint("pushing manifest: connection refused"); got != "" {
		t.Fatalf("buildFailureHint() = %q, want empty for a transient push failure", got)
	}
}

// TestParseDigest pins that the last digest in build output wins.
func TestParseDigest(t *testing.T) {
	first := "sha256:" + strings.Repeat("a", 64)
	last := "sha256:" + strings.Repeat("b", 64)
	if got := parseDigest("writing image " + first + "\npushing manifest " + last + "\n"); got != last {
		t.Fatalf("parseDigest() = %q, want %q", got, last)
	}
	if got := parseDigest("no digest here"); got != "" {
		t.Fatalf("parseDigest() = %q, want empty", got)
	}
	if got := parseDigest("sha256:short"); got != "" {
		t.Fatalf("parseDigest() = %q, want empty", got)
	}
}
