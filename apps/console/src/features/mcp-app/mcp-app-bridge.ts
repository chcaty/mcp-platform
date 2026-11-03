import type { CallToolResult, Prompt, ReadResourceResult, Resource, ResourceTemplateType } from "@modelcontextprotocol/client";
import { AppBridge, PostMessageTransport, type McpUiDisplayMode, type McpUiResourceMeta } from "@modelcontextprotocol/ext-apps/app-bridge";
import type { ApiClient, ServerSnapshot, Tool } from "../../model";
import { PLATFORM_CURRENT_USER_TOOL_NAME } from "../../lib/mcp-capabilities";
import { appSupportsDisplayMode, downloadName, hostContext, isToolCallableByApp } from "./mcp-app-host";
import { teardownApp } from "./mcp-app-lifecycle";

type Options = {
  api: ApiClient;
  serverId: string;
  currentServer: () => ServerSnapshot;
  tool: Tool;
  frame: HTMLIFrameElement;
  html: string;
  meta: McpUiResourceMeta;
  launchArguments: Record<string, unknown>;
  launchResult: CallToolResult;
  displayMode: () => McpUiDisplayMode;
  setDisplayMode: (mode: McpUiDisplayMode) => void;
  setHeight: (height: number) => void;
  event: (label: string, detail?: string) => void;
  connected: () => void;
  documentReady: () => void;
  error: (label: string, reason: unknown) => void;
  requestDownloadApproval: (labels: string[]) => Promise<boolean>;
  stop: () => Promise<void>;
};

/** The SDK owns wire validation and lifecycle; this adapter owns platform APIs. */
export function connectAppBridge(options: Options) {
  const { api, serverId, frame, html, meta, event } = options;
  let active = true;
  const bridge = new AppBridge(null, { name: "mcp-platform-playground", title: "MCP Platform Playground", version: "0.1.0" }, {
    openLinks: {}, downloadFile: {}, serverTools: {}, serverResources: {}, logging: {},
    sandbox: { csp: meta.csp, permissions: {} },
  }, { hostContext: hostContext(options.tool, options.displayMode(), frame) });
  const handshakeTimeout = window.setTimeout(() => {
    if (!active) return;
    active = false;
    options.error("App 握手失败", new Error("15 秒内未收到 App 初始化，请检查 Gateway 公开地址和浏览器 CSP。"));
    void teardownApp(bridge);
  }, 15_000);

  bridge.oncalltool = async (params, extra) => {
    const target = options.currentServer().tools.find((tool) => tool.name === params.name);
    if ((!target && params.name !== PLATFORM_CURRENT_USER_TOOL_NAME) || (target && !isToolCallableByApp(target))) {
      throw new Error(`工具不存在或不允许由 App 调用：${params.name}`);
    }
    event("App 调用工具", params.name);
    return api<CallToolResult>(`/api/playground/${encodeURIComponent(serverId)}/tools/${encodeURIComponent(params.name)}/call`, {
      method: "POST", body: JSON.stringify({ arguments: params.arguments ?? {}, _meta: params._meta }), signal: extra.mcpReq.signal,
    });
  };
  bridge.onlistresources = async () => ({ resources: options.currentServer().resources as unknown as Resource[] });
  bridge.onlistresourcetemplates = async () => ({ resourceTemplates: (options.currentServer().resourceTemplates ?? []) as ResourceTemplateType[] });
  bridge.onreadresource = async (params, extra) => api<ReadResourceResult>(`/api/playground/${encodeURIComponent(serverId)}/resources/read`, {
    method: "POST", body: JSON.stringify({ uri: params.uri, _meta: params._meta }), signal: extra.mcpReq.signal,
  });
  bridge.onlistprompts = async () => ({ prompts: options.currentServer().prompts as unknown as Prompt[] });
  bridge.onopenlink = async ({ url }) => {
    const target = new URL(url);
    if (!/^https?:$/.test(target.protocol)) return { isError: true };
    window.open(target.toString(), "_blank", "noopener,noreferrer");
    event("打开外部链接", target.origin);
    return {};
  };
  bridge.ondownloadfile = async ({ contents }, extra) => {
    const labels = contents.map((item) => item.type === "resource_link" ? item.name || item.uri : downloadName(item.resource.uri));
    if (!await options.requestDownloadApproval(labels) || !active || extra.mcpReq.signal.aborted) return { isError: true };
    for (const item of contents) {
      if (item.type === "resource_link") {
        const result = await api<ReadResourceResult>(`/api/playground/${encodeURIComponent(serverId)}/resources/read`, {
          method: "POST", body: JSON.stringify({ uri: item.uri }), signal: extra.mcpReq.signal,
        });
        for (const source of result.contents) saveResource(source, result.contents.length === 1 ? item.name : undefined);
      } else saveResource(item.resource);
    }
    event("App 下载文件", `${contents.length} 个`);
    return {};
  };
  bridge.onrequestdisplaymode = async ({ mode }) => {
    if (mode === "pip" || !appSupportsDisplayMode(bridge.getAppCapabilities(), mode)) return { mode: options.displayMode() };
    options.setDisplayMode(mode);
    event("显示模式变更", mode);
    return { mode };
  };
  bridge.onsizechange = ({ height }) => { if (height) options.setHeight(Math.max(240, Math.min(900, Math.ceil(height)))); };
  bridge.onloggingmessage = ({ level, logger, data }) => event(`${logger ?? "App"} · ${level}`, typeof data === "string" ? data : JSON.stringify(data));
  bridge.onrequestteardown = () => { void options.stop(); };
  bridge.onsandboxready = async () => {
    if (active) await bridge.sendSandboxResourceReady({ html, sandbox: "allow-scripts allow-forms", csp: meta.csp, permissions: {} });
  };
  bridge.oninitialized = () => {
    if (!active) return;
    window.clearTimeout(handshakeTimeout);
    options.connected();
    event("Host 握手完成", bridge.getAppVersion()?.name);
    void bridge.sendToolInput({ arguments: options.launchArguments }).then(() => bridge.sendToolResult(options.launchResult))
      .catch((reason) => { if (active) options.error("发送工具上下文失败", reason); });
  };
  const transport = new PostMessageTransport(frame.contentWindow ?? undefined, frame.contentWindow!);
  void bridge.connect(transport).then(() => { if (active) options.documentReady(); })
    .catch((reason) => { if (active) options.error("App Bridge 连接失败", reason); });
  return { bridge, dispose: () => { active = false; window.clearTimeout(handshakeTimeout); return teardownApp(bridge); } };
}

function saveResource(source: { uri: string; mimeType?: string; text?: string; blob?: string }, suggestedName?: string) {
  const bytes = source.blob !== undefined ? Uint8Array.from(atob(source.blob), (char) => char.charCodeAt(0)) : source.text ?? "";
  const url = URL.createObjectURL(new Blob([bytes], { type: source.mimeType }));
  const link = document.createElement("a");
  link.href = url;
  link.download = suggestedName || downloadName(source.uri);
  link.hidden = true;
  document.body.append(link);
  link.click();
  link.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 1_000);
}
