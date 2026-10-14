package mcpchecks

import (
	"strconv"
	"time"

	"slices"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/gatewaystate"
	"github.com/mcp-platform/mcpapps"
	"github.com/mcp-platform/mcpprotocol"
)

const mcpAppMIME = mcpapps.ResourceMIMEType

// ProbeResult is an optional connectivity probe outcome.
type ProbeResult struct {
	OK        bool
	LatencyMs int64
	Error     string
}

// ServiceCheckReport builds the Console's service check report.
// Mirrors serviceCheckReport in the removed apps/manager/src/service-check.ts, including the
// operator-facing Chinese labels and messages.
func ServiceCheckReport(snapshot gatewaystate.ServerSnapshot, probe *ProbeResult) contracts.McpServiceCheckReport {
	checks := make([]contracts.McpServiceCheck, 0, 8)
	add := func(id, label string, status contracts.McpCheckStatus, message string) {
		checks = append(checks, contracts.McpServiceCheck{ID: id, Label: label, Status: status, Message: message})
	}

	connectionMessage := snapshot.Error
	if connectionMessage == "" {
		connectionMessage = "服务状态为 " + string(snapshot.Status) + "。"
	}
	connectionStatus := contracts.CheckFail
	if snapshot.Status == gatewaystate.ServerConnected {
		connectionStatus = contracts.CheckPass
		connectionMessage = "下游 MCP 已连接。"
	}
	add("connection", "连接", connectionStatus, connectionMessage)

	if probe != nil {
		if probe.OK {
			add("probe", "连通性", contracts.CheckPass, "响应 "+strconv.FormatInt(probe.LatencyMs, 10)+" ms。")
		} else {
			message := probe.Error
			if message == "" {
				message = "连通性探测失败。"
			}
			add("probe", "连通性", contracts.CheckFail, message)
		}
	}

	protocol := snapshot.Protocol
	if protocol != nil && protocol.NegotiatedVersion != "" {
		status := contracts.CheckWarning
		era := "兼容模式"
		if protocol.Era == "modern" {
			status = contracts.CheckPass
			era = "现代协议"
		}
		add("protocol-version", "协议协商", status, protocol.NegotiatedVersion+" · "+era)
	} else {
		add("protocol-version", "协议协商", contracts.CheckWarning, "服务未报告协商版本。")
	}

	if protocol != nil && protocol.ServerInfo != nil {
		name, _ := protocol.ServerInfo["name"].(string)
		version, _ := protocol.ServerInfo["version"].(string)
		add("server-identity", "服务身份", contracts.CheckPass, name+"@"+version)
	} else {
		add("server-identity", "服务身份", contracts.CheckWarning, "服务未提供 serverInfo。")
	}
	if protocol != nil {
		if issues := mcpprotocol.InspectExtensionDeclarations(protocol.Capabilities); len(issues) > 0 {
			add("extension-declarations", "扩展声明", contracts.CheckFail, issues[0].Message)
		} else {
			add("extension-declarations", "扩展声明", contracts.CheckPass, "扩展能力声明结构有效。")
		}
	}

	names := make([]string, 0, len(snapshot.Tools))
	seen := make(map[string]bool, len(snapshot.Tools))
	duplicates := make([]string, 0)
	invalidSchemas := make([]string, 0)
	for _, tool := range snapshot.Tools {
		if seen[tool.Name] {
			if !slices.Contains(duplicates, tool.Name) {
				duplicates = append(duplicates, tool.Name)
			}
		}
		seen[tool.Name] = true
		names = append(names, tool.Name)
		if tool.InputSchema == nil {
			invalidSchemas = append(invalidSchemas, tool.Name)
		}
	}
	switch {
	case len(duplicates) > 0:
		add("tool-declarations", "工具声明", contracts.CheckFail, "工具名重复："+joinChinese(duplicates))
	case len(invalidSchemas) > 0:
		add("tool-declarations", "工具声明", contracts.CheckFail, "缺少 inputSchema："+joinChinese(invalidSchemas))
	default:
		add("tool-declarations", "工具声明", contracts.CheckPass, strconv.Itoa(len(snapshot.Tools))+" 个工具声明可解析。")
	}

	appTools := make([]string, 0, len(snapshot.Tools))
	invalidApps := 0
	appWarnings := 0
	for _, tool := range snapshot.Tools {
		declaration := mcpapps.InspectToolMeta(tool.Meta)
		if declaration.Declared {
			appTools = append(appTools, declaration.URI)
			for _, issue := range declaration.Issues {
				if issue.Severity == mcpapps.Error {
					invalidApps++
				} else {
					appWarnings++
				}
			}
		}
	}
	invalidMIME := 0
	for _, uri := range appTools {
		for _, resource := range snapshot.Resources {
			if resource.URI == uri && len(mcpapps.ValidateListedResource(uri, resource.MimeType)) > 0 {
				invalidMIME++
				break
			}
		}
	}
	switch {
	case len(appTools) == 0:
		add("mcp-apps", "MCP Apps", contracts.CheckPass, "未声明 MCP App；普通 MCP 服务无需提供。")
	case invalidApps > 0:
		add("mcp-apps", "MCP Apps", contracts.CheckFail,
			strconv.Itoa(len(appTools))+" 个 App 工具，"+strconv.Itoa(invalidApps)+" 个 UI 元数据不符合规范；运行动态检查查看详情。")
	case invalidMIME > 0 || appWarnings > 0:
		add("mcp-apps", "MCP Apps", contracts.CheckWarning,
			strconv.Itoa(len(appTools))+" 个 App 工具，"+strconv.Itoa(invalidMIME+appWarnings)+" 项建议需注意；运行动态检查查看详情。")
	default:
		add("mcp-apps", "MCP Apps", contracts.CheckPass,
			strconv.Itoa(len(appTools))+" 个 App 工具的静态元数据有效；资源可读取性需运行动态检查。")
	}

	if protocol == nil {
		add("mcp-tasks", "MCP Tasks", contracts.CheckPass, "未声明 Tasks 扩展。")
	} else {
		checkNativeTasks(protocol.NegotiatedVersion, protocol.Capabilities, func(id, status, message string) {
			checkStatus := contracts.CheckPass
			if status == "fail" {
				checkStatus = contracts.CheckFail
			}
			// Keep the stable service-check ID used by the API and Console.
			// Detailed native diagnostics retain their individual issue IDs.
			add("mcp-tasks", "MCP Tasks", checkStatus, message)
		})
	}

	hints := make([]string, 0, 3)
	if protocol != nil {
		for _, name := range []string{"tools", "resources", "prompts"} {
			hint, ok := protocol.Cache[name]
			if !ok {
				continue
			}
			if hint.TTLMs == 0 && hint.CacheScope == "" {
				continue
			}
			scope := hint.CacheScope
			if scope == "" {
				scope = "private"
			}
			hints = append(hints, name+" "+strconv.FormatInt(hint.TTLMs, 10)+"ms/"+scope)
		}
	}
	if len(hints) > 0 {
		add("cache-hints", "响应缓存", contracts.CheckPass, joinComma(hints))
	} else {
		add("cache-hints", "响应缓存", contracts.CheckInfo, "服务未提供缓存提示，平台按立即过期处理。")
	}

	status := "pass"
	for _, check := range checks {
		if check.Status == contracts.CheckFail {
			status = "fail"
			break
		}
		if check.Status == contracts.CheckWarning {
			status = "warning"
		}
	}
	return contracts.McpServiceCheckReport{
		SchemaVersion: 1,
		ServerID:      snapshot.ID,
		Status:        status,
		CheckedAt:     time.Now().UTC().Format(time.RFC3339),
		Checks:        checks,
	}
}

func joinChinese(values []string) string {
	return joinWith(values, "、")
}

func joinComma(values []string) string {
	return joinWith(values, "，")
}

func joinWith(values []string, separator string) string {
	result := ""
	for index, value := range values {
		if index > 0 {
			result += separator
		}
		result += value
	}
	return result
}
