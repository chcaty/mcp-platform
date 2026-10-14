package mcpchecks

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/gatewaystate"
	"github.com/mcp-platform/manager/internal/mcpclient"
	"github.com/mcp-platform/mcpapps"
	"github.com/mcp-platform/mcpconformance"
	"github.com/mcp-platform/mcpprotocol"
	"github.com/mcp-platform/mcptasks"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Gateway exposes only the SDK probe operations needed by the checks.
type Gateway interface {
	WithAppsSDKClient(context.Context, string, string, func(*mcp.ClientSession) (any, error)) (any, error)
	ControlAuthorization() string
}

// ConformanceRunner runs read-only platform checks and the safe subset of
// ported official server scenarios. It does not establish full conformance.
type ConformanceRunner struct {
	mu      sync.Mutex
	reports map[string]contracts.McpConformanceReport
	running map[string]*runningConformance
}

type runningConformance struct {
	done   chan struct{}
	report contracts.McpConformanceReport
}

func NewConformanceRunner() *ConformanceRunner {
	return &ConformanceRunner{
		reports: make(map[string]contracts.McpConformanceReport),
		running: make(map[string]*runningConformance),
	}
}

func (c *ConformanceRunner) Latest(serverID string) *contracts.McpConformanceReport {
	c.mu.Lock()
	defer c.mu.Unlock()
	report, ok := c.reports[serverID]
	if !ok {
		return nil
	}
	copy := report
	return &copy
}

func (c *ConformanceRunner) Run(ctx context.Context, snapshot gatewaystate.ServerSnapshot, gateway Gateway) contracts.McpConformanceReport {
	c.mu.Lock()
	if existing, ok := c.running[snapshot.ID]; ok {
		c.mu.Unlock()
		select {
		case <-existing.done:
			return existing.report
		case <-ctx.Done():
			return nativeUnavailable(snapshot.ID, ctx.Err().Error())
		}
	}
	state := &runningConformance{done: make(chan struct{})}
	c.running[snapshot.ID] = state
	c.mu.Unlock()

	report := c.execute(ctx, snapshot, gateway)
	c.mu.Lock()
	state.report = report
	c.reports[snapshot.ID] = report
	delete(c.running, snapshot.ID)
	close(state.done)
	c.mu.Unlock()
	return report
}

func (c *ConformanceRunner) execute(ctx context.Context, snapshot gatewaystate.ServerSnapshot, gateway Gateway) contracts.McpConformanceReport {
	started := time.Now().UTC().Format(time.RFC3339)
	if snapshot.Status != gatewaystate.ServerConnected || snapshot.GatewayURL == "" || gateway == nil {
		return nativeUnavailableAt(snapshot.ID, started, "服务未连接或 Gateway MCP 地址不可用。")
	}
	runCtx, cancel := context.WithTimeout(ctx, conformanceTimeout())
	defer cancel()
	checks := make([]any, 0, 8)
	add := func(id, status, message string) {
		checks = append(checks, map[string]string{"id": id, "status": status, "message": message})
	}
	_, err := gateway.WithAppsSDKClient(runCtx, snapshot.ID, gateway.ControlAuthorization(), func(session *mcp.ClientSession) (any, error) {
		if initialized := session.InitializeResult(); initialized == nil || initialized.ProtocolVersion == "" {
			add("protocol", "fail", "MCP 协商未返回协议版本。")
		} else {
			add("protocol", "pass", "MCP 协商成功；版本 "+initialized.ProtocolVersion)
			var capabilities map[string]any
			if err := copySDKValue(initialized.Capabilities, &capabilities); err != nil {
				add("mcp-tasks-capability", "fail", "无法读取 Tasks 扩展声明："+err.Error())
			} else {
				for _, issue := range mcpprotocol.InspectExtensionDeclarations(capabilities) {
					add("extension-"+issue.Code, "fail", issue.Message)
				}
				checkNativeTasks(initialized.ProtocolVersion, capabilities, add)
			}
			if initialized.ProtocolVersion >= "2025-11-25" {
				for _, check := range mcpconformance.RunInventory(runCtx, session, initialized.ProtocolVersion) {
					status := "pass"
					switch check.Status {
					case "FAILURE":
						status = "fail"
					case "WARNING":
						status = "warning"
					case "INFO", "SKIPPED":
						status = "info"
					}
					message := check.Description
					if check.ErrorMessage != "" {
						message += "：" + check.ErrorMessage
					}
					add("official-"+check.ID, status, message)
				}
				if coverage, ok := mcpconformance.ServerCoverage(initialized.ProtocolVersion); ok {
					add("official-coverage", "info", fmt.Sprintf("已移植官方服务端要求场景 %d/%d；当前生产检查仅运行 %d 项只读列举场景，完整场景须在专用测试服务上运行。", len(coverage.Implemented), len(coverage.Required), len(coverage.SafeInManager)))
				}
			}
		}
		tools := make([]mcpclient.Tool, 0)
		var toolErr error
		for tool, err := range session.Tools(runCtx, nil) {
			if err != nil {
				toolErr = err
				break
			}
			var converted mcpclient.Tool
			if toolErr = copySDKValue(tool, &converted); toolErr != nil {
				break
			}
			tools = append(tools, converted)
		}
		resources := make([]mcpclient.Resource, 0)
		var resourceErr error
		for resource, err := range session.Resources(runCtx, nil) {
			if err != nil {
				resourceErr = err
				break
			}
			var converted mcpclient.Resource
			if resourceErr = copySDKValue(resource, &converted); resourceErr != nil {
				break
			}
			resources = append(resources, converted)
		}
		promptCount := 0
		var promptErr error
		for _, err := range session.Prompts(runCtx, nil) {
			if err != nil {
				promptErr = err
				break
			}
			promptCount++
		}
		if toolErr != nil {
			add("tools-list", "fail", toolErr.Error())
		} else {
			add("tools-list", "pass", fmt.Sprintf("列出 %d 个工具。", len(tools)))
			checkNativeTools(tools, add)
		}
		if resourceErr != nil {
			add("resources-list", "fail", resourceErr.Error())
		} else {
			add("resources-list", "pass", fmt.Sprintf("列出 %d 个资源。", len(resources)))
		}
		if promptErr != nil {
			add("prompts-list", "fail", promptErr.Error())
		} else {
			add("prompts-list", "pass", fmt.Sprintf("列出 %d 个提示词。", promptCount))
		}
		if toolErr == nil {
			readResource := func(ctx context.Context, uri string) (map[string]any, error) {
				result, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri})
				if err != nil {
					return nil, err
				}
				var converted map[string]any
				if err := copySDKValue(result, &converted); err != nil {
					return nil, err
				}
				return converted, nil
			}
			checkNativeApps(runCtx, readResource, tools, resources, add)
		}
		return nil, nil
	})
	if err != nil {
		add("connection", "fail", err.Error())
	}
	if runCtx.Err() != nil {
		add("timeout", "fail", runCtx.Err().Error())
	}
	status := "passed"
	for _, check := range checks {
		if check.(map[string]string)["status"] == "fail" {
			status = "failed"
			break
		}
	}
	return contracts.McpConformanceReport{
		ServerID: snapshot.ID, Status: status, StartedAt: started,
		FinishedAt: time.Now().UTC().Format(time.RFC3339), Checks: checks,
		Output: "Go 原生平台检查及部分官方 MCP Conformance 服务端场景；本次生产检查不是完整套件运行。",
	}
}

func checkNativeTasks(version string, capabilities map[string]any, add func(string, string, string)) {
	if _, declared := capabilities["tasks"]; declared {
		if version != mcptasks.ProtocolVersionV1 {
			add("mcp-tasks-v1", "fail", "Tasks V1 声明需要 2025-11-25 协议。")
		} else if _, err := mcptasks.ReadServerTaskCapabilitiesV1(capabilities); err != nil {
			add("mcp-tasks-v1", "fail", "Tasks V1 声明无效："+err.Error())
		} else {
			add("mcp-tasks-v1", "pass", "Tasks V1 声明有效；任务结果与生命周期需运行动态检查。")
		}
		if !mcptasks.DeclaresServerCapability(capabilities) {
			return
		}
	}
	if !mcptasks.DeclaresServerCapability(capabilities) {
		add("mcp-tasks", "pass", "未声明 Tasks 扩展。")
		return
	}
	issues := mcptasks.InspectServerCapability(version, capabilities)
	if len(issues) == 0 {
		add("mcp-tasks", "pass", "Tasks V2 声明有效；任务调用可能产生副作用，未进行动态执行。")
		return
	}
	for _, issue := range issues {
		add("mcp-tasks-"+issue.Code, "fail", issue.Message)
	}
}

func copySDKValue(source, target any) error {
	encoded, err := json.Marshal(source)
	if err != nil {
		return err
	}
	return json.Unmarshal(encoded, target)
}

func checkNativeTools(tools []mcpclient.Tool, add func(string, string, string)) {
	seen := make(map[string]bool, len(tools))
	for _, tool := range tools {
		if tool.Name == "" || seen[tool.Name] {
			add("tool-name", "fail", "工具名为空或重复："+tool.Name)
		}
		seen[tool.Name] = true
		if tool.InputSchema == nil || tool.InputSchema["type"] != "object" {
			add("tool-schema", "fail", "工具 "+tool.Name+" 的 inputSchema 缺少 object 类型。")
		}
		if tool.OutputSchema != nil && tool.OutputSchema["type"] != "object" {
			add("tool-output-schema", "fail", "工具 "+tool.Name+" 的 outputSchema 不是 object 类型。")
		}
	}
}

func checkNativeApps(ctx context.Context, readResource func(context.Context, string) (map[string]any, error), tools []mcpclient.Tool, resources []mcpclient.Resource, add func(string, string, string)) {
	listedResources := make(map[string]mcpclient.Resource, len(resources))
	for _, resource := range resources {
		listedResources[resource.URI] = resource
	}
	checked := make(map[string]bool)
	appTools := 0
	for _, tool := range tools {
		declaration := mcpapps.InspectToolMeta(tool.Meta)
		if !declaration.Declared {
			continue
		}
		appTools++
		for _, issue := range declaration.Issues {
			status := "warning"
			if issue.Severity == mcpapps.Error {
				status = "fail"
			}
			add("mcp-app-"+issue.Code, status, "工具 "+tool.Name+"："+issue.Message)
		}
		uri := declaration.URI
		if uri == "" || checked[uri] {
			continue
		}
		checked[uri] = true
		if resource, listed := listedResources[uri]; listed {
			for _, issue := range mcpapps.ValidateListedResource(uri, resource.MimeType) {
				add("mcp-app-"+issue.Code, "warning", issue.Message)
			}
		}
		// MCP Apps permits UI-only resources to be absent from resources/list.
		// The referenced URI must still be readable via resources/read.
		result, err := readResource(ctx, uri)
		if err != nil {
			add("mcp-app-read", "fail", "读取 UI 资源失败："+err.Error())
			continue
		}
		issues := mcpapps.ValidateReadResult(uri, result)
		if len(issues) == 0 {
			add("mcp-app-content", "pass", "UI 资源可读取："+uri)
		} else {
			for _, issue := range issues {
				status := "warning"
				if issue.Severity == mcpapps.Error {
					status = "fail"
				}
				add("mcp-app-"+issue.Code, status, issue.Message)
			}
		}
	}
	if appTools == 0 {
		add("mcp-apps", "pass", "未声明 MCP App。")
	} else {
		add("mcp-app-scope", "info", "此报告检查工具元数据和 resources/read；未验证 HTML5 文档、浏览器 CSP/沙箱、AppBridge 生命周期或工具结果的文本回退。")
	}
}

func nativeUnavailable(serverID, reason string) contracts.McpConformanceReport {
	return nativeUnavailableAt(serverID, time.Now().UTC().Format(time.RFC3339), reason)
}

func nativeUnavailableAt(serverID, startedAt, reason string) contracts.McpConformanceReport {
	return contracts.McpConformanceReport{
		ServerID: serverID, Status: "unavailable", StartedAt: startedAt,
		FinishedAt: time.Now().UTC().Format(time.RFC3339), Reason: reason, Checks: []any{},
		Output: "Go 原生平台检查及部分官方 MCP Conformance 服务端场景；官方要求集尚未完整覆盖。",
	}
}

func conformanceTimeout() time.Duration {
	ms, err := strconv.ParseInt(os.Getenv("MCP_CONFORMANCE_TIMEOUT_MS"), 10, 64)
	if err != nil || ms <= 0 {
		return 120 * time.Second
	}
	return time.Duration(ms) * time.Millisecond
}
