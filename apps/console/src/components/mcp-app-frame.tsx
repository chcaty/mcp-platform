import { forwardRef, useCallback, useEffect, useImperativeHandle, useMemo, useRef, useState } from "react";
import type { CallToolResult, Prompt as McpPrompt, ReadResourceResult, Resource as McpResource, ResourceTemplateType as McpResourceTemplate, Tool as McpTool } from "@modelcontextprotocol/client";
import {
  AppBridge, McpUiResourceMetaSchema, McpUiToolMetaSchema, PostMessageTransport, buildAllowAttribute,
  type McpUiDisplayMode, type McpUiHostContext, type McpUiResourceCsp, type McpUiResourceMeta,
} from "@modelcontextprotocol/ext-apps/app-bridge";
import { Check, ChevronDown, CircleAlert, Info, Play, ShieldCheck, Sparkles, Square } from "lucide-react";
import type { ApiClient, ServerSnapshot, Tool } from "../model";
import { auditMcpApp } from "../mcp-app-audit";
import { appResourceContent, appResourceUri, MCP_APP_MIME, PLATFORM_CURRENT_USER_TOOL_NAME } from "../mcp-capabilities";
import { initialArguments, schemaProperties } from "../schema";
import { SelectBox } from "./common";
import { ConfirmDialog } from "./confirm-dialog";
import { SchemaArgumentsForm } from "./schema-arguments-form";

type AppEvent = { at: string; label: string; detail?: string };

function asRecord(value: unknown): Record<string, unknown> | undefined {
  return value && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : undefined;
}

function resourceMeta(resource: ReadResourceResult | undefined, expectedUri: string | undefined): { meta: McpUiResourceMeta; valid: boolean } {
  const ui = asRecord(appResourceContent(resource, expectedUri)?._meta?.ui);
  if (!ui) return { meta: {}, valid: true };
  const parsed = McpUiResourceMetaSchema.safeParse(ui);
  return parsed.success ? { meta: parsed.data, valid: true } : { meta: {}, valid: false };
}

function safeCspSources(values?: string[]): string[] {
  return Array.isArray(values) ? values.filter((value) => /^(https?|wss?):\/\/(\*\.)?[a-z0-9.-]+(?::\d+)?$/i.test(value)) : [];
}

export function cspPolicy(csp?: McpUiResourceCsp): string {
  const resources = safeCspSources(csp?.resourceDomains);
  const connect = safeCspSources(csp?.connectDomains);
  const frames = safeCspSources(csp?.frameDomains);
  const bases = safeCspSources(csp?.baseUriDomains);
  const sources = (values: string[]) => values.length ? values.join(" ") : "'none'";
  return [
    "default-src 'none'",
    `connect-src ${sources(connect)}`,
    `script-src 'unsafe-inline' ${resources.join(" ")}`.trim(),
    `style-src 'unsafe-inline' ${resources.join(" ")}`.trim(),
    `img-src data: blob: ${resources.join(" ")}`.trim(),
    `font-src data: ${resources.join(" ")}`.trim(),
    `media-src blob: ${resources.join(" ")}`.trim(),
    `frame-src ${sources(frames)}`,
    `base-uri ${bases.length ? bases.join(" ") : "'self'"}`,
    "object-src 'none'",
    "form-action 'none'",
  ].join("; ");
}

export function injectCsp(html: string, csp?: McpUiResourceCsp): string {
  const content = cspPolicy(csp).replaceAll("&", "&amp;").replaceAll('"', "&quot;");
  const meta = `<meta http-equiv="Content-Security-Policy" content="${content}">`;
  // Establish the document and policy before the HTML parser sees any
  // untrusted comment, tag, or script. Textual <head> matches can occur inside
  // comments and scripts, where a meta element would never enforce the policy.
  return `<!doctype html>${meta}${html}`;
}

function hostContext(tool: Tool, displayMode: McpUiDisplayMode, frame?: HTMLIFrameElement | null): McpUiHostContext {
  const touch = navigator.maxTouchPoints > 0;
  return {
    toolInfo: { tool: tool as unknown as McpTool },
    theme: window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light",
    displayMode,
    availableDisplayModes: ["inline", "fullscreen"],
    containerDimensions: { maxWidth: frame?.clientWidth || 1_200, maxHeight: displayMode === "fullscreen" ? window.innerHeight : 900 },
    locale: navigator.language,
    timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone,
    userAgent: navigator.userAgent,
    platform: touch && window.innerWidth < 768 ? "mobile" : "web",
    deviceCapabilities: { touch, hover: window.matchMedia("(hover: hover)").matches },
  };
}

function downloadName(uri: string): string {
  try { return decodeURIComponent(new URL(uri).pathname.split("/").pop() || "download"); }
  catch { return uri.split("/").pop() || "download"; }
}

export function isToolCallableByApp(tool: Tool): boolean {
  const ui = tool._meta?.ui;
  if (ui === undefined) return true;
  const parsed = McpUiToolMetaSchema.safeParse(ui);
  return parsed.success && (parsed.data.visibility?.includes("app") ?? true);
}

export type McpAppFrameHandle = { stop: () => Promise<void> };

type McpAppFrameProps = {
  resource?: ReadResourceResult;
  /** Failure of the initial UI-resource read, shown inside this panel only. */
  resourceError?: string;
  server: ServerSnapshot;
  api: ApiClient;
  tools: Tool[];
  selectedTool?: Tool;
  onSelect: (tool: Tool) => void;
};

export const McpAppFrame = forwardRef<McpAppFrameHandle, McpAppFrameProps>(function McpAppFrame({ resource, resourceError, server, api, tools, selectedTool, onSelect }, ref) {
  const frameRef = useRef<HTMLIFrameElement>(null);
  const bridgeRef = useRef<AppBridge | undefined>(undefined);
  const stopPromiseRef = useRef<Promise<void> | undefined>(undefined);
  const autoLaunchAttemptedRef = useRef(false);
  const [status, setStatus] = useState<"idle" | "launching" | "connecting" | "connected" | "stopping" | "error">("idle");
  const [launchDraft, setLaunchDraft] = useState<Record<string, unknown>>(() => initialArguments(selectedTool));
  const [launchArguments, setLaunchArguments] = useState<Record<string, unknown>>({});
  const [launchResult, setLaunchResult] = useState<CallToolResult>();
  const [documentReady, setDocumentReady] = useState(false);
  const [displayMode, setDisplayMode] = useState<McpUiDisplayMode>("inline");
  const [frameHeight, setFrameHeight] = useState(520);
  const [events, setEvents] = useState<AppEvent[]>([]);
  const [launchError, setLaunchError] = useState("");
  const [debugOpen, setDebugOpen] = useState(false);
  const [downloadLabels, setDownloadLabels] = useState<string[]>([]);
  const downloadApprovalRef = useRef<((allowed: boolean) => void) | undefined>(undefined);

  const requestDownloadApproval = useCallback((labels: string[]) => new Promise<boolean>((resolve) => {
    downloadApprovalRef.current?.(false);
    downloadApprovalRef.current = resolve;
    setDownloadLabels(labels);
  }), []);
  const settleDownloadApproval = useCallback((allowed: boolean) => {
    const resolve = downloadApprovalRef.current;
    downloadApprovalRef.current = undefined;
    setDownloadLabels([]);
    resolve?.(allowed);
  }, []);
  useEffect(() => () => {
    downloadApprovalRef.current?.(false);
    downloadApprovalRef.current = undefined;
  }, []);

  const expectedUri = appResourceUri(selectedTool);
  const content = appResourceContent(resource, expectedUri);
  const parsedMeta = useMemo(() => resourceMeta(resource, expectedUri), [resource, expectedUri]);
  const meta = parsedMeta.meta;
  const securedHtml = useMemo(() => content?.mimeType === MCP_APP_MIME && content.text ? injectCsp(content.text, meta.csp) : undefined, [content?.mimeType, content?.text, meta.csp]);
  const allow = useMemo(() => buildAllowAttribute(meta.permissions), [meta.permissions]);
  const audit = useMemo(() => auditMcpApp(selectedTool, server.resources, resource, launchResult), [selectedTool, server.resources, resource, launchResult]);
  const launchFieldCount = Object.keys(schemaProperties(selectedTool).properties).length;
  const launched = Boolean(launchResult);
  const appendEvent = useCallback((label: string, detail?: string) => {
    setEvents((current) => [...current.slice(-11), { at: new Date().toLocaleTimeString(), label, detail }]);
  }, []);

  const stop = useCallback((requestTeardown = true): Promise<void> => {
    if (stopPromiseRef.current) return stopPromiseRef.current;
    const operation = (async () => {
      const bridge = bridgeRef.current;
      setStatus("stopping");
      if (bridge && requestTeardown) await Promise.race([
        bridge.teardownResource({}),
        new Promise((resolve) => window.setTimeout(resolve, 1_000)),
      ]).catch(() => undefined);
      if (bridge) await bridge.close().catch(() => undefined);
      if (bridgeRef.current === bridge) bridgeRef.current = undefined;
      setLaunchResult(undefined);
      setDocumentReady(false);
      setDisplayMode("inline");
      setStatus("idle");
      appendEvent("App 已停止");
    })();
    stopPromiseRef.current = operation.finally(() => { stopPromiseRef.current = undefined; });
    return stopPromiseRef.current;
  }, [appendEvent]);

  useImperativeHandle(ref, () => ({ stop: () => stop() }), [stop]);

  const launch = useCallback(async () => {
    if (!selectedTool || !securedHtml) return;
    setStatus("launching");
    setLaunchError("");
    try {
      const args = launchDraft;
      const result = await api<CallToolResult>(`/api/playground/${encodeURIComponent(server.id)}/tools/${encodeURIComponent(selectedTool.name)}/call`, {
        method: "POST", body: JSON.stringify({ arguments: args }),
      });
      setEvents([]);
      setLaunchArguments(args);
      setLaunchResult(result);
      setStatus("connecting");
      appendEvent("入口工具调用完成", selectedTool.name);
    } catch (reason) {
      const message = reason instanceof Error ? reason.message : String(reason);
      setStatus("error");
      setLaunchError(message);
      appendEvent("App 启动失败", message);
    }
  }, [api, appendEvent, launchDraft, securedHtml, selectedTool, server.id]);

  useEffect(() => {
    if (launchFieldCount !== 0 || autoLaunchAttemptedRef.current || status !== "idle" || !selectedTool || !securedHtml || !parsedMeta.valid) return;
    autoLaunchAttemptedRef.current = true;
    void launch();
  }, [launch, launchFieldCount, parsedMeta.valid, securedHtml, selectedTool, status]);

  useEffect(() => {
    if (!launched || !selectedTool || !securedHtml || !frameRef.current || !launchResult) return;
    let active = true;
    const bridge = new AppBridge(null, { name: "mcp-platform-playground", title: "MCP Platform Playground", version: "0.1.0" }, {
      openLinks: {}, downloadFile: {}, serverTools: {}, serverResources: {},
      sandbox: { csp: meta.csp, permissions: meta.permissions },
    }, { hostContext: hostContext(selectedTool, displayMode, frameRef.current) });
    bridgeRef.current = bridge;

    bridge.oncalltool = async (params) => {
      const target = server.tools.find((tool) => tool.name === params.name);
      const isPlatformCurrentUser = params.name === PLATFORM_CURRENT_USER_TOOL_NAME;
      if ((!target && !isPlatformCurrentUser) || (target && !isToolCallableByApp(target))) {
        throw new Error(`工具不存在或不允许由 App 调用：${params.name}`);
      }
      appendEvent("App 调用工具", params.name);
      return api<CallToolResult>(`/api/playground/${encodeURIComponent(server.id)}/tools/${encodeURIComponent(params.name)}/call`, {
        method: "POST", body: JSON.stringify({ arguments: params.arguments ?? {}, _meta: params._meta }),
      });
    };
    bridge.onlistresources = async () => ({ resources: server.resources as unknown as McpResource[] });
    bridge.onlistresourcetemplates = async () => ({ resourceTemplates: (server.resourceTemplates ?? []) as McpResourceTemplate[] });
    bridge.onreadresource = async (params) => api<ReadResourceResult>(`/api/playground/${encodeURIComponent(server.id)}/resources/read`, {
      method: "POST", body: JSON.stringify({ uri: params.uri, _meta: params._meta }),
    });
    bridge.onlistprompts = async () => ({ prompts: server.prompts as unknown as McpPrompt[] });
    bridge.onopenlink = async ({ url }) => {
      const target = new URL(url);
      if (!/^https?:$/.test(target.protocol)) return { isError: true };
      window.open(target.toString(), "_blank", "noopener,noreferrer");
      appendEvent("打开外部链接", target.origin);
      return {};
    };
    bridge.ondownloadfile = async ({ contents }) => {
      const labels = contents.map((item) => item.type === "resource_link" ? item.name || item.uri : downloadName(item.resource.uri));
      if (!await requestDownloadApproval(labels)) return { isError: true };
      const save = (source: { uri: string; mimeType?: string; text?: string; blob?: string }, suggestedName?: string) => {
        const bytes = source.blob !== undefined ? Uint8Array.from(atob(source.blob), (char) => char.charCodeAt(0)) : source.text ?? "";
        const url = URL.createObjectURL(new Blob([bytes], { type: source.mimeType }));
        const link = document.createElement("a");
        link.href = url; link.download = suggestedName || downloadName(source.uri); link.hidden = true;
        document.body.append(link); link.click(); link.remove(); window.setTimeout(() => URL.revokeObjectURL(url), 1_000);
      };
      for (const item of contents) {
        if (item.type === "resource_link") {
          const result = await api<ReadResourceResult>(`/api/playground/${encodeURIComponent(server.id)}/resources/read`, {
            method: "POST", body: JSON.stringify({ uri: item.uri }),
          });
          for (const source of result.contents) save(source, result.contents.length === 1 ? item.name : undefined);
        } else {
          save(item.resource);
        }
      }
      appendEvent("App 下载文件", `${contents.length} 个`);
      return {};
    };
    bridge.onrequestdisplaymode = async ({ mode }) => {
      const next: McpUiDisplayMode = mode === "fullscreen" ? "fullscreen" : "inline";
      setDisplayMode(next);
      bridge.setHostContext(hostContext(selectedTool, next, frameRef.current));
      appendEvent("显示模式变更", next);
      return { mode: next };
    };
    bridge.onsizechange = ({ height }) => {
      if (height) setFrameHeight(Math.max(240, Math.min(900, Math.ceil(height))));
    };
    bridge.onloggingmessage = ({ level, logger, data }) => appendEvent(`${logger ?? "App"} · ${level}`, typeof data === "string" ? data : JSON.stringify(data));
    bridge.onrequestteardown = () => { void stop(false); };
    bridge.oninitialized = () => {
      if (!active) return;
      setStatus("connected");
      appendEvent("Host 握手完成", bridge.getAppVersion()?.name);
      void bridge.sendToolInput({ arguments: launchArguments }).then(() => bridge.sendToolResult(launchResult)).catch((reason) => {
        setStatus("error"); appendEvent("发送工具上下文失败", reason instanceof Error ? reason.message : String(reason));
      });
    };

    const transport = new PostMessageTransport(frameRef.current.contentWindow ?? undefined, frameRef.current.contentWindow!);
    void bridge.connect(transport).then(() => { if (active) setDocumentReady(true); }).catch((reason) => {
      if (!active) return;
      setStatus("error"); appendEvent("App Bridge 连接失败", reason instanceof Error ? reason.message : String(reason));
    });
    return () => {
      active = false;
      if (bridgeRef.current === bridge) bridgeRef.current = undefined;
      void bridge.close().catch(() => undefined);
    };
  }, [api, appendEvent, launchArguments, launchResult, launched, meta.csp, meta.permissions, requestDownloadApproval, securedHtml, selectedTool, server, stop]);

  useEffect(() => {
    const update = () => bridgeRef.current?.setHostContext(selectedTool ? hostContext(selectedTool, displayMode, frameRef.current) : {});
    const color = window.matchMedia("(prefers-color-scheme: dark)");
    window.addEventListener("resize", update);
    color.addEventListener("change", update);
    return () => { window.removeEventListener("resize", update); color.removeEventListener("change", update); };
  }, [displayMode, selectedTool]);

  const statusLabel = status === "connected" ? "Host 已连接" : status === "error" ? "Host 异常" : status === "idle" ? "等待启动" : status === "launching" ? "正在调用入口工具" : status === "stopping" ? "正在停止" : "正在连接";
  const statusColor = status === "error" ? "text-danger" : status === "connected" ? "text-success" : status === "idle" ? "text-muted" : "text-warning";
  const auditColor = audit.status === "error" ? "text-danger" : audit.status === "warning" ? "text-warning" : "text-success";
  const auditPanelColor = audit.status === "error" ? "border-danger-border bg-danger-soft" : "border-warning-border bg-warning-soft";
  const frameClass = displayMode === "fullscreen" ? "fixed inset-4 z-[var(--ui-z-modal)] bg-surface shadow-overlay" : "min-h-0";
  const auditSummary = audit.status === "complete"
    ? <div className="inline-flex items-center gap-2 text-xs font-medium text-success" role="status"><Check size={15} />兼容性检查通过</div>
    : <div className={`w-full rounded-ui border px-3 py-2 text-left ${auditPanelColor}`} role="status">
      <div className="flex items-center gap-2"><span className={auditColor}>{audit.status === "error" ? <CircleAlert size={15} /> : <Info size={15} />}</span><strong className={`block text-xs font-medium ${auditColor}`}>兼容性检查</strong></div>
      {audit.issues.length > 0 && <ul className="mt-1.5 space-y-1 pl-6 text-xs leading-[18px] text-copy">{audit.issues.map((issue, index) => <li key={`${issue.message}-${index}`} className={issue.severity === "error" ? "text-danger" : "text-warning"}>{issue.message}</li>)}</ul>}
    </div>;

  return <><section className={`flex min-w-0 flex-col overflow-hidden rounded-card border border-border bg-surface p-0 shadow-card ${launched ? "min-h-[520px]" : ""}`}>
    <div className="flex min-h-14 items-center justify-between gap-4 border-b border-border-subtle px-4 py-2.5 max-sm:flex-col max-sm:items-stretch">
      <div className="flex min-w-0 items-center gap-3">
        <span className="flex-none font-mono text-[10px] uppercase tracking-[0.08em] text-muted">MCP App</span>
        {tools.length > 1 ? <SelectBox value={selectedTool} options={tools} onChange={onSelect} placeholder="选择 MCP App" /> : <h2 className="truncate text-sm font-semibold">{selectedTool?.title ?? selectedTool?.name ?? "交互界面"}</h2>}
      </div>
      <div className="flex flex-wrap items-center justify-end gap-3 max-sm:w-full max-sm:justify-start">
        <span className={`inline-flex items-center gap-1.5 text-xs font-medium ${statusColor}`}><span className="size-1.5 rounded-full bg-current" />{statusLabel}</span>
        {launched ? <button className="secondary-button compact" onClick={() => void stop()} disabled={status === "stopping"}><Square aria-hidden="true" size={11} fill="currentColor" strokeWidth={0} />{status === "stopping" ? "正在停止…" : "停止 App"}</button> : <button className="primary-button compact" onClick={() => void launch()} disabled={!selectedTool || !securedHtml || !parsedMeta.valid || status === "launching" || status === "stopping"}><Play size={14} />启动 App</button>}
      </div>
    </div>

    {!launched ? launchFieldCount === 0 ? <div className="flex min-h-36 flex-col items-center justify-center gap-3 px-5 py-6 text-center">
      {resourceError ? <div className="w-full rounded-ui border border-danger-border bg-danger-soft px-3 py-2 text-xs leading-5 text-danger" role="alert"><span className="font-medium">UI 资源读取失败：</span>{resourceError}</div>
        : launchError ? <><p className="w-full rounded-ui border border-danger-border bg-danger-soft px-3 py-2 text-xs leading-5 text-danger" role="alert">{launchError}</p><button className="secondary-button compact" onClick={() => void launch()}><Play size={14} />重新启动</button></>
          : <span className="text-xs text-muted">{status === "idle" && autoLaunchAttemptedRef.current ? "应用已停止，点击启动 App 可重新运行。" : "正在启动应用…"}</span>}
    </div> : <div className="flex flex-col gap-3 p-4">
      {resourceError && <div className="rounded-ui border border-danger-border bg-danger-soft px-3 py-2 text-xs leading-5 text-danger" role="alert"><span className="font-medium">UI 资源读取失败：</span>{resourceError}</div>}
      {auditSummary}
      <div className="max-w-4xl rounded-ui border border-border-subtle bg-surface-subtle p-3"><div className="mb-2 text-xs font-medium text-copy">启动参数</div><SchemaArgumentsForm tool={selectedTool} fileInputs={selectedTool ? server.playground?.tools[selectedTool.name]?.fileInputs : undefined} value={launchDraft} onChange={setLaunchDraft} /></div>
      {launchError && <p className="rounded-ui border border-danger-border bg-danger-soft px-3 py-2 text-xs leading-5 text-danger" role="alert">{launchError}</p>}
    </div> : <>
      <div className={frameClass}>
        {displayMode === "fullscreen" && <button className="secondary-button absolute right-4 top-4 z-[var(--ui-z-base)]" onClick={() => { setDisplayMode("inline"); bridgeRef.current?.setHostContext(hostContext(selectedTool!, "inline", frameRef.current)); }}>退出全屏</button>}
        <iframe ref={frameRef} className="w-full border-0 bg-surface" style={{ height: displayMode === "fullscreen" ? "100%" : frameHeight }} title={`${server.config.displayName} MCP App`} srcDoc={documentReady ? securedHtml : undefined} sandbox="allow-scripts allow-downloads allow-forms" allow={allow || undefined} />
      </div>
      <div className="border-t border-border">
        <div className="flex min-h-12 flex-wrap items-center gap-x-5 gap-y-2 px-4 py-2.5">
          <span className={`inline-flex items-center gap-2 text-xs font-medium ${auditColor}`}><ShieldCheck size={15} />声明{audit.status === "complete" ? "完整" : audit.status === "warning" ? `有 ${audit.issues.length} 项建议` : `有 ${audit.issues.length} 项问题`}</span>
          <span className="inline-flex min-w-0 flex-1 items-center gap-2 text-xs text-copy"><Sparkles size={15} className="flex-none" /><span className="flex-none">Host 事件 {events.length}</span>{events.length > 0 && <span className="truncate text-muted">· {events.at(-1)?.label}{events.at(-1)?.detail ? ` · ${events.at(-1)?.detail}` : ""}</span>}</span>
          <button className="secondary-button compact flex-none" onClick={() => setDebugOpen((current) => !current)} aria-expanded={debugOpen}>调试详情<ChevronDown size={14} className={`transition-transform ${debugOpen ? "rotate-180" : ""}`} /></button>
        </div>
        {debugOpen && <div className="grid grid-cols-2 gap-3 border-t border-border-subtle bg-surface-subtle/50 p-4 max-lg:grid-cols-1">
          <div className="rounded-ui border border-border-subtle bg-surface p-3"><div className={`flex items-center gap-2 text-xs font-medium ${auditColor}`}><ShieldCheck size={15} />App 声明 · {audit.status === "complete" ? "完整" : audit.status === "warning" ? "可完善" : "待修复"}</div>{audit.issues.length > 0 && <ul className="mt-2 space-y-1 text-xs text-copy">{audit.issues.map((issue, index) => <li key={`${issue.message}-${index}`} className={issue.severity === "error" ? "text-danger" : "text-warning"}>{issue.message}</li>)}</ul>}<p className="mt-2 text-xs text-muted">CSP 已执行 · 权限 {allow || "无"} · 边框偏好 {String(meta.prefersBorder ?? "未声明")}</p></div>
          <div className="rounded-ui border border-border-subtle bg-surface p-3"><div className="flex items-center gap-2 text-xs font-medium text-ink"><Sparkles size={15} />Host 事件</div><div className="mt-2 max-h-32 overflow-auto font-mono text-[11px] leading-[17px] text-copy">{events.length ? events.map((event, index) => <div key={`${event.at}-${index}`}><span className="text-muted">{event.at}</span> {event.label}{event.detail ? ` · ${event.detail}` : ""}</div>) : "等待 App 事件…"}</div></div>
        </div>}
      </div>
    </>}
  </section><ConfirmDialog
    open={downloadLabels.length > 0}
    title="允许 MCP App 下载文件"
    description={downloadLabels.length === 1 ? downloadLabels[0] ?? "未命名文件" : `${downloadLabels.length} 个文件：${downloadLabels.join("、")}`}
    confirmLabel="允许下载"
    onClose={() => settleDownloadApproval(false)}
    onConfirm={() => settleDownloadApproval(true)}
  /></>;
});
