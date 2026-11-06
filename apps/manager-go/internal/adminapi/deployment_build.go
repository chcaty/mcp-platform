package adminapi

import (
	"fmt"
	"slices"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/lifecycle"
)

// deploymentBuildForTag resolves a tag to the build that pushed it. Declared
// tags may be reused by later builds, so an ambiguous tag must be rejected
// instead of guessing which runtime manifest belongs to the image.
func deploymentBuildForTag(jobs []contracts.BuildJob, repoID, mcpID, tag string) (*contracts.BuildJob, error) {
	var selected *contracts.BuildJob
	for i := range jobs {
		job := &jobs[i]
		if job.RepoID != repoID || job.McpID != mcpID || job.Phase != contracts.BuildDone {
			continue
		}
		if job.Tag != tag && (job.Manifest == nil || !slices.Contains(job.Manifest.ImageTags, tag)) {
			continue
		}
		if selected != nil {
			return nil, fmt.Errorf("镜像 tag %q 对应多次成功构建，请使用唯一的构建 tag", tag)
		}
		selected = job
	}
	if selected == nil {
		return nil, fmt.Errorf("找不到 %s/%s 的成功构建记录及镜像 tag %q，请先通过平台构建", repoID, mcpID, tag)
	}
	if !lifecycle.HasBuildArtifact(selected) {
		return nil, fmt.Errorf("镜像 tag %q 的构建记录缺少有效镜像 digest 或匹配的源码清单，请重新构建", tag)
	}
	return selected, nil
}
