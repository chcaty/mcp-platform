package checks

import (
	mcpclient "github.com/mcp-platform/manager/internal/mcp/client"
	"github.com/mcp-platform/mcptasks"
)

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
