package control

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/foundation/imageref"
	"github.com/mcp-platform/manager/internal/market"
	mcpchecks "github.com/mcp-platform/manager/internal/mcp/checks"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
	"golang.org/x/sync/errgroup"
)

const releaseCheckCoverage = "Go 原生只读检查及部分官方 MCP 服务端场景；不代表完整官方合规认证或供应链安全扫描。"

var (
	releaseCommitPattern       = regexp.MustCompile(`^[0-9a-f]{40}$`)
	releaseDigestPattern       = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	ErrReleaseCandidateChanged = errors.New("发行候选已变化，请重新检查并确认")
	ErrReleaseCandidateInvalid = errors.New("发行候选或质量证据无效")
)

type releaseProbe func(context.Context, mcpstate.ServerSnapshot, mcpchecks.Gateway) contracts.McpConformanceReport

// CheckMarketRelease checks a specific healthy repository installation using
// fresh, independent read-only SDK probes. The returned build is a private
// frozen artifact input; callers must never serialize its manifest directly.
func (p *Plane) CheckMarketRelease(ctx context.Context, entryID, deploymentID string) (*contracts.MarketReleaseCandidate, *contracts.BuildJob, error) {
	candidate, artifact, err := p.checkMarketRelease(ctx, entryID, deploymentID, func(ctx context.Context, snapshot mcpstate.ServerSnapshot, gateway mcpchecks.Gateway) contracts.McpConformanceReport {
		// ConformanceRunner normally coalesces runs by route ID. A dedicated
		// runner prevents another artifact's in-flight check from being reused.
		return mcpchecks.NewConformanceRunner().Run(ctx, snapshot, gateway)
	})
	if err != nil && !errors.Is(err, ErrReleaseCandidateChanged) {
		return nil, nil, fmt.Errorf("%w: %s", ErrReleaseCandidateInvalid, err.Error())
	}
	return candidate, artifact, err
}

func (p *Plane) checkMarketRelease(ctx context.Context, entryID, deploymentID string, probe releaseProbe) (*contracts.MarketReleaseCandidate, *contracts.BuildJob, error) {
	if p.Deployments() == nil || p.Builds() == nil {
		return nil, nil, errors.New("发行需要仓库构建与部署能力")
	}
	deployment, err := p.Deployments().Get(ctx, deploymentID)
	if err != nil {
		return nil, nil, errors.New("无法读取发行候选实例")
	}
	if deployment == nil || deployment.State != contracts.DeploymentHealthy || deployment.RepoID == "" || market.Key("repository", deployment.RepoID, deployment.McpID) != entryID {
		return nil, nil, errors.New("请选择此仓库 MCP 的健康部署实例")
	}
	if !releaseCommitPattern.MatchString(deployment.ManifestCommit) || !releaseDigestPattern.MatchString(deployment.Digest) {
		return nil, nil, errors.New("发行候选缺少固定的完整 Git commit 或镜像 digest")
	}
	jobs, err := p.Builds().List(ctx)
	if err != nil {
		return nil, nil, errors.New("无法读取发行候选的构建证据")
	}
	artifact := releaseBuildForDeployment(jobs, *deployment)
	if artifact == nil {
		return nil, nil, errors.New("找不到与此实例的仓库、MCP、commit、digest 和镜像仓库一致的成功构建")
	}
	before := p.releaseRuntimeIdentity(*deployment)
	quality := contracts.MarketReleaseQuality{Status: "passed", CheckedAt: time.Now().UTC().Format(time.RFC3339), Checks: []contracts.MarketReleaseCheck{}, Kind: "native-read-only", Coverage: releaseCheckCoverage}
	evidence := []releaseCheckEvidence{}
	for _, check := range artifact.Checks {
		status := releaseCheckStatus(check.Status)
		if status == "info" {
			status = "fail"
		}
		quality.Checks = append(quality.Checks, contracts.MarketReleaseCheck{ID: "build-" + safeReleaseCheckID(check.ID), Label: releaseBuildCheckLabel(check.ID), Status: status})
		evidence = append(evidence, releaseCheckEvidence{ID: "build-" + check.ID, Status: status, DetailHash: releaseHash(check.Detail)})
	}
	for _, required := range []string{"source", "configuration", "image"} {
		found := false
		for _, check := range artifact.Checks {
			if check.ID == required {
				found = true
				break
			}
		}
		if !found {
			quality.Checks = append(quality.Checks, contracts.MarketReleaseCheck{ID: "build-" + required, Label: releaseBuildCheckLabel(required), Status: "fail"})
		}
	}
	if len(artifact.Checks) == 0 {
		quality.Status = "unavailable"
	}
	configs := DeploymentServerConfigs(deployment)
	if len(configs) == 0 {
		quality.Status = "unavailable"
	}
	checkCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var mu sync.Mutex
	group, probeCtx := errgroup.WithContext(checkCtx)
	group.SetLimit(4)
	for _, config := range configs {
		group.Go(func() error {
			report := contracts.McpConformanceReport{Status: "unavailable", Checks: []any{}}
			if registry := p.Registry(); registry != nil {
				if snapshot, ok := registry.Get(config.ID); ok && snapshot.Status == mcpstate.ServerConnected && sameReleaseTarget(snapshot.Config, config.Config) {
					report = probe(probeCtx, *snapshot, registry)
				}
			}
			checks, details, unavailable := releaseReportChecks(config.ID, report)
			mu.Lock()
			quality.Checks = append(quality.Checks, checks...)
			evidence = append(evidence, details...)
			if unavailable {
				quality.Status = "unavailable"
			}
			mu.Unlock()
			return nil
		})
	}
	_ = group.Wait()
	current, err := p.Deployments().Get(ctx, deployment.ID)
	if err != nil {
		return nil, nil, errors.New("无法复核发行候选实例")
	}
	currentBuild, err := p.Builds().Job(ctx, artifact.ID)
	if err != nil {
		return nil, nil, errors.New("无法复核发行候选构建证据")
	}
	if current == nil || before != p.releaseRuntimeIdentity(*current) || currentBuild == nil || releaseHash(artifact) != releaseHash(currentBuild) {
		return nil, nil, ErrReleaseCandidateChanged
	}
	sort.Slice(quality.Checks, func(i, j int) bool {
		a, b := quality.Checks[i], quality.Checks[j]
		return a.ServerID+"\x00"+a.ID+"\x00"+a.Status+"\x00"+a.Label < b.ServerID+"\x00"+b.ID+"\x00"+b.Status+"\x00"+b.Label
	})
	if len(quality.Checks) > 256 {
		quality.Status = "unavailable"
		quality.Checks = append(quality.Checks[:255], contracts.MarketReleaseCheck{ID: "check-budget", Label: "检查条目超出 256 项预算，请在服务检查页查看完整结果", Status: "fail"})
	}
	quality.Status = releaseQualityStatus(quality)
	sort.Slice(evidence, func(i, j int) bool {
		return contracts.CanonicalJSON(evidence[i]) < contracts.CanonicalJSON(evidence[j])
	})
	fingerprint := releaseHash(struct {
		Runtime, Build string
		Checks         []contracts.MarketReleaseCheck
		Evidence       []releaseCheckEvidence
		Status         string
	}{before, releaseHash(artifact), quality.Checks, evidence, quality.Status})
	return &contracts.MarketReleaseCandidate{DeploymentID: deployment.ID, Commit: artifact.Commit, Digest: artifact.Digest, BuildID: artifact.ID, ImageRepository: artifact.ImageRepository, SourceRevision: artifact.SourceRevision, Fingerprint: fingerprint, Quality: quality}, artifact, nil
}

func releaseBuildForDeployment(jobs []contracts.BuildJob, deployment contracts.Deployment) *contracts.BuildJob {
	for index := range jobs {
		job := &jobs[index]
		manifest := job.Manifest
		if job.Phase != contracts.BuildDone || job.RepoID != deployment.RepoID || job.McpID != deployment.McpID || job.Commit != deployment.ManifestCommit || job.Digest != deployment.Digest || job.Tag == "" || job.ImageRepository == "" || manifest == nil {
			continue
		}
		if manifest.RepoID != job.RepoID || manifest.ID != job.McpID || manifest.Commit != job.Commit || manifest.ImageRepository != job.ImageRepository || manifest.SourceRevision != job.SourceRevision {
			continue
		}
		if !releaseCommitPattern.MatchString(job.Commit) || !releaseDigestPattern.MatchString(job.Digest) {
			continue
		}
		if imageref.WithDigest(deployment.Image, deployment.Digest) != imageref.WithDigest(job.ImageRepository+":"+job.Tag, job.Digest) {
			continue
		}
		return job
	}
	return nil
}

func (p *Plane) releaseRuntimeIdentity(deployment contracts.Deployment) string {
	type route struct {
		ID                           string
		Found                        bool
		Config                       contracts.McpServerConfig
		Status                       mcpstate.ServerStatus
		ProtocolVersion, ConnectedAt string
		ServerInfo                   map[string]any
		Capabilities                 map[string]any
		InventoryHash                string
	}
	routes := []route{}
	for _, config := range DeploymentServerConfigs(&deployment) {
		value := route{ID: config.ID}
		if registry := p.Registry(); registry != nil {
			if snapshot, ok := registry.Get(config.ID); ok {
				value.Found = true
				value.Config = snapshot.Config
				value.Status = snapshot.Status
				value.InventoryHash = releaseHash(struct{ Tools, Resources, Prompts, Templates []string }{releaseInventory(snapshot.Tools), releaseInventory(snapshot.Resources), releaseInventory(snapshot.Prompts), releaseInventory(snapshot.ResourceTemplates)})
				if protocol := snapshot.Protocol; protocol != nil {
					value.ProtocolVersion = protocol.NegotiatedVersion
					value.ConnectedAt = protocol.ConnectedAt
					value.ServerInfo = protocol.ServerInfo
					value.Capabilities = protocol.Capabilities
				}
			}
		}
		routes = append(routes, value)
	}
	sort.Slice(routes, func(i, j int) bool { return routes[i].ID < routes[j].ID })
	// Check timestamps and discovery cache TTLs are not runtime identity.
	deployment.Verification = nil
	return releaseHash(struct {
		Deployment contracts.Deployment
		Routes     []route
	}{deployment, routes})
}

type releaseCheckEvidence struct{ ID, Status, DetailHash string }

func releaseReportChecks(serverID string, report contracts.McpConformanceReport) ([]contracts.MarketReleaseCheck, []releaseCheckEvidence, bool) {
	checks := []contracts.MarketReleaseCheck{}
	evidence := []releaseCheckEvidence{}
	for _, raw := range report.Checks {
		id, status, message := "", "", ""
		switch check := raw.(type) {
		case map[string]string:
			id, status, message = check["id"], check["status"], check["message"]
		case map[string]any:
			id, _ = check["id"].(string)
			status, _ = check["status"].(string)
			message, _ = check["message"].(string)
		}
		status = releaseCheckStatus(status)
		checks = append(checks, contracts.MarketReleaseCheck{ID: safeReleaseCheckID(id), ServerID: serverID, Label: releaseNativeCheckLabel(id), Status: status})
		evidence = append(evidence, releaseCheckEvidence{ID: serverID + ":" + id, Status: status, DetailHash: releaseHash(message)})
	}
	unavailable := report.Status != "passed" && report.Status != "failed"
	if unavailable || report.Status == "failed" || len(report.Checks) == 0 {
		checks = append(checks, contracts.MarketReleaseCheck{ID: "native-summary", ServerID: serverID, Label: "MCP 只读检查完成状态", Status: "fail"})
	}
	return checks, evidence, unavailable || len(report.Checks) == 0
}

func releaseQualityStatus(quality contracts.MarketReleaseQuality) string {
	if quality.Status == "unavailable" {
		return "unavailable"
	}
	status := "passed"
	for _, check := range quality.Checks {
		if check.Status == "fail" {
			return "failed"
		}
		if check.Status == "warning" {
			status = "warning"
		}
	}
	return status
}

func releaseCheckStatus(status string) string {
	switch status {
	case "pass", "passed":
		return "pass"
	case "warning", "warn":
		return "warning"
	case "info":
		return "info"
	default:
		return "fail"
	}
}

func releaseBuildCheckLabel(id string) string {
	switch id {
	case "source":
		return "构建源码固定提交"
	case "configuration":
		return "构建清单一致性"
	case "image":
		return "构建镜像制品校验"
	default:
		return "构建校验项"
	}
}

func releaseNativeCheckLabel(id string) string {
	switch id {
	case "protocol":
		return "MCP 协议版本协商"
	case "tools-list":
		return "工具列表可读取"
	case "tool-name":
		return "工具名称非空且唯一"
	case "tool-schema":
		return "工具输入 Schema 对象类型"
	case "tool-output-schema":
		return "工具输出 Schema 对象类型"
	case "resources-list":
		return "资源列表可读取"
	case "prompts-list":
		return "提示词列表可读取"
	case "mcp-app-read":
		return "MCP App UI 资源可读取"
	case "mcp-app-content":
		return "MCP App UI 资源内容有效"
	case "mcp-apps":
		return "MCP App 能力适用性"
	case "mcp-app-scope":
		return "MCP App 浏览器检查覆盖说明"
	case "mcp-tasks":
		return "Tasks V2 扩展能力声明"
	case "mcp-tasks-v1":
		return "Tasks V1 协议与能力声明"
	case "timeout":
		return "检查总时间预算"
	case "connection":
		return "MCP 入口连接"
	case "official-coverage":
		return "官方只读场景覆盖说明"
	}
	switch {
	case strings.HasPrefix(id, "official-"):
		return "已覆盖的官方只读场景"
	case strings.HasPrefix(id, "mcp-app-"):
		return "MCP App 元数据与资源声明"
	case strings.HasPrefix(id, "mcp-tasks-"):
		return "Tasks 扩展声明约束"
	case strings.HasPrefix(id, "extension-"):
		return "MCP 扩展声明结构"
	default:
		return "MCP 原生只读检查项"
	}
}

func safeReleaseCheckID(id string) string {
	switch id {
	case "source", "configuration", "image", "protocol", "tools-list", "resources-list", "prompts-list", "tool-name", "tool-schema", "tool-output-schema", "mcp-tasks", "mcp-tasks-v1", "timeout", "connection", "official-coverage":
		return id
	default:
		return "check-" + releaseHash(id)[:16]
	}
}

func sameReleaseTarget(left, right contracts.McpServerConfig) bool {
	return left.Transport == "http" && right.Transport == "http" && left.URL != "" && left.URL == right.URL
}

func releaseHash(value any) string {
	sum := sha256.Sum256([]byte(contracts.CanonicalJSON(value)))
	return hex.EncodeToString(sum[:])
}

func releaseInventory[T any](values []T) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		result = append(result, releaseHash(value))
	}
	sort.Strings(result)
	return result
}

// ReleaseCandidateFingerprint gives callers a stable validation error without
// exposing any runtime configuration used by the internal fingerprint.
func ReleaseCandidateFingerprint(candidate *contracts.MarketReleaseCandidate, expected string) error {
	if candidate == nil || len(expected) != 64 || candidate.Fingerprint != expected {
		return ErrReleaseCandidateChanged
	}
	if candidate.Quality.Status != "passed" && candidate.Quality.Status != "warning" {
		return ErrReleaseCandidateInvalid
	}
	return nil
}
