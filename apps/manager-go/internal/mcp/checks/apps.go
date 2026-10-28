package checks

import (
	"context"

	mcpclient "github.com/mcp-platform/manager/internal/mcp/client"
	"github.com/mcp-platform/mcpapps"
)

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
