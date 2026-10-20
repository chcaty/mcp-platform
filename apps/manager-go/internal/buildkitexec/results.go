package buildkitexec

import (
	"fmt"
	"regexp"
)

// sha256DigestPattern matches a content digest.
var sha256DigestPattern = regexp.MustCompile(`sha256:[0-9a-f]{64}`)

// parseDigest returns the last sha256 digest in a build's output.
//
// The digest normally comes back structurally, in the solve response's
// `containerimage.digest`; this stays as the fallback rather than recording a
// build with no digest at all.
func parseDigest(output string) string {
	matches := sha256DigestPattern.FindAllString(output, -1)
	if len(matches) == 0 {
		return ""
	}
	return matches[len(matches)-1]
}

// Build failure classification, ported from the TypeScript executor and widened
// for the gateway client's wording.
//
// The original patterns were written against `docker buildx --progress plain`
// output. BuildKit reports the same conditions through its own phrases
// ("failed to push", "failed to copy"), so both vocabularies are accepted: a
// retry classification that silently stopped matching would turn every
// transient registry hiccup into a hard build failure.

// buildRetryablePattern matches transient push/export failures worth retrying.
var buildRetryablePattern = regexp.MustCompile(`(?i)(?:exporting|naming to|writing image|pushing layers|pushing manifest|pushing blobs|failed to push|failed to copy|failed to do request|dial tcp|connection refused|connection reset|broken pipe|temporarily unavailable|service unavailable|i/o timeout|\bEOF\b|TLS handshake timeout|too many requests|\b429\b|\b50[234]\b)`)

// buildConfigFailurePattern matches registry configuration errors.
var buildConfigFailurePattern = regexp.MustCompile(`(?i)(?:http: server gave HTTP response to HTTPS client|x509:|self-signed certificate|certificate signed by unknown authority)`)

// buildBaseImageUnreachablePattern matches a base-image metadata timeout.
//
// `buildx build --push` resolved, built and pushed in a single call, and the
// gateway client still does: every retryable failure would otherwise be
// reported as a push failure. A base-image metadata timeout is not one —
// buildkitd cannot reach the upstream registry, and re-running the build cannot
// fix that — it needs a registry mirror.
var buildBaseImageUnreachablePattern = regexp.MustCompile(`(?is)failed to resolve source metadata for (\S+?)(?::|\s)[\s\S]*?(?:i/o timeout|dial tcp|context deadline exceeded|no such host|connection refused)`)

// isRetryableBuildFailure reports whether a failed build is worth retrying.
func isRetryableBuildFailure(output string) bool {
	return !buildConfigFailurePattern.MatchString(output) &&
		!buildBaseImageUnreachablePattern.MatchString(output) &&
		buildRetryablePattern.MatchString(output)
}

// buildFailureHint returns an actionable hint when an upstream base-image
// registry is unreachable.
func buildFailureHint(output string) string {
	match := buildBaseImageUnreachablePattern.FindStringSubmatch(output)
	if match == nil {
		return ""
	}
	return fmt.Sprintf("[hint] 基础镜像 %s 的元数据拉取超时：buildkitd 访问不到上游 registry，重试无效。", match[1]) +
		"请为 buildkitd 配置 registry mirror（deploy/docker/buildkitd.toml 的 [registry.\"docker.io\"] mirrors；" +
		"Kubernetes 用 values.yaml 的 buildkitd.config），然后重建 buildkitd 再构建。"
}

// lastRunes truncates a message to its last count bytes.
func lastRunes(value string, count int) string {
	if count <= 0 || len(value) <= count {
		return value
	}
	return value[len(value)-count:]
}
