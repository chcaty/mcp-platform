package buildkit

import (
	"fmt"
	"regexp"
)

// Match the solver's base-image metadata error to provide the registry mirror hint.
var buildBaseImageUnreachablePattern = regexp.MustCompile(`(?is)failed to resolve source metadata for (\S+?)(?::|\s)[\s\S]*?(?:i/o timeout|dial tcp|context deadline exceeded|no such host|connection refused)`)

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
