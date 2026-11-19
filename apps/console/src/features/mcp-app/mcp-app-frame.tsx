import { forwardRef, useCallback, useEffect, useImperativeHandle, useMemo, useRef, useState } from "react";
import type { CallToolResult, ReadResourceResult } from "@modelcontextprotocol/client";
import {
  buildAllowAttribute, type AppBridge, type McpUiDisplayMode,
} from "@modelcontextprotocol/ext-apps/app-bridge";
import { Check, ChevronDown, CircleAlert, Info, Maximize2, Minimize2, Play, ShieldCheck, Sparkles, Square } from "lucide-react";
import type { ApiClient, ServerSnapshot, Tool } from "../../model";
import { auditMcpApp } from "./mcp-app-audit";
import { appResourceContent, appResourceUri, MCP_APP_MIME } from "../../lib/mcp-capabilities";
import { initialArguments, schemaProperties } from "../../lib/schema";
import { SelectControl } from "../../components/select-control";
import { ConfirmDialog } from "../../components/confirm-dialog";
import { appSupportsDisplayMode, hostContext, injectCsp, resourceMeta } from "./mcp-app-host";
import { teardownApp } from "./mcp-app-lifecycle";
import { connectAppBridge } from "./mcp-app-bridge";
import { SchemaArgumentsForm } from "../service-playground/schema-arguments-form";
import { Button } from "../../components/button";
import { InlineNotice } from "../../components/inline-notice";
import { useFullscreen } from "../../lib/use-fullscreen";

type AppEvent = { at: string; label: string; detail?: string };
const APP_LAUNCH_TIMEOUT_MS = 60_000;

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
  autoLaunch?: boolean;
  onAutoLaunch?: () => void;
};

export const McpAppFrame = forwardRef<McpAppFrameHandle, McpAppFrameProps>(function McpAppFrame({ resource, resourceError, server, api, tools, selectedTool, onSelect, autoLaunch = true, onAutoLaunch }, ref) {
  const frameRef = useRef<HTMLIFrameElement>(null);
  const serverRef = useRef(server);
  serverRef.current = server;
  const bridgeRef = useRef<AppBridge | undefined>(undefined);
  const stopPromiseRef = useRef<Promise<void> | undefined>(undefined);
  const launchControllerRef = useRef<AbortController | undefined>(undefined);
  const launchEpochRef = useRef(0);
  const autoLaunchAttemptedRef = useRef(false);
  const [status, setStatus] = useState<"idle" | "launching" | "connecting" | "connected" | "stopping" | "error">("idle");
  const [launchDraft, setLaunchDraft] = useState<Record<string, unknown>>(() => initialArguments(selectedTool));
  const [launchArguments, setLaunchArguments] = useState<Record<string, unknown>>({});
  const [launchResult, setLaunchResult] = useState<CallToolResult>();
  const [documentReady, setDocumentReady] = useState(false);
  const [displayMode, setDisplayMode] = useState<McpUiDisplayMode>("inline");
  const setFullscreen = useCallback((fullscreen: boolean) => setDisplayMode(fullscreen ? "fullscreen" : "inline"), []);
  const toggleFullscreen = useFullscreen(displayMode === "fullscreen", setFullscreen);
  const displayModeRef = useRef(displayMode);
  displayModeRef.current = displayMode;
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
    launchEpochRef.current++;
    launchControllerRef.current?.abort();
  }, []);

  const expectedUri = appResourceUri(selectedTool);
  const content = appResourceContent(resource, expectedUri);
  const parsedMeta = useMemo(() => resourceMeta(resource, expectedUri), [resource, expectedUri]);
  const meta = parsedMeta.meta;
  const html = content?.mimeType === MCP_APP_MIME ? content.text : undefined;
  const securedHtml = useMemo(() => html ? injectCsp(html, meta.csp) : undefined, [html, meta.csp]);
  const allow = useMemo(() => buildAllowAttribute(meta.permissions), [meta.permissions]);
  const audit = useMemo(() => auditMcpApp(selectedTool, server.resources, resource, launchResult), [selectedTool, server.resources, resource, launchResult]);
  const launchFieldCount = Object.keys(schemaProperties(selectedTool).properties).length;
  const launched = Boolean(launchResult);
  const appendEvent = useCallback((label: string, detail?: string) => {
    setEvents((current) => [...current.slice(-11), { at: new Date().toLocaleTimeString(), label, detail }]);
  }, []);

  const stop = useCallback((): Promise<void> => {
    if (stopPromiseRef.current) return stopPromiseRef.current;
    launchEpochRef.current++;
    launchControllerRef.current?.abort();
    launchControllerRef.current = undefined;
    const operation = (async () => {
      const bridge = bridgeRef.current;
      setStatus("stopping");
      if (bridge) await teardownApp(bridge);
      if (bridgeRef.current === bridge) bridgeRef.current = undefined;
      setLaunchResult(undefined);
      setDocumentReady(false);
      settleDownloadApproval(false);
      setDisplayMode("inline");
      setStatus("idle");
      appendEvent("App 已停止");
    })();
    stopPromiseRef.current = operation.finally(() => { stopPromiseRef.current = undefined; });
    return stopPromiseRef.current;
  }, [appendEvent, settleDownloadApproval]);

  useImperativeHandle(ref, () => ({ stop: () => stop() }), [stop]);

  const launch = useCallback(async () => {
    if (!selectedTool || !html) return;
    launchControllerRef.current?.abort();
    const controller = new AbortController();
    launchControllerRef.current = controller;
    const epoch = ++launchEpochRef.current;
    let timeoutId: number | undefined;
    let timedOut = false;
    setStatus("launching");
    setLaunchError("");
    try {
      const args = launchDraft;
      const result = await Promise.race([
        api<CallToolResult>(`/api/playground/${encodeURIComponent(server.id)}/tools/${encodeURIComponent(selectedTool.name)}/call`, {
          method: "POST", body: JSON.stringify({ arguments: args }), signal: controller.signal,
        }),
        new Promise<never>((_, reject) => {
          timeoutId = window.setTimeout(() => {
            timedOut = true;
            controller.abort();
            reject(new Error("入口工具调用超过 60 秒，请检查服务状态后重试。"));
          }, APP_LAUNCH_TIMEOUT_MS);
        }),
      ]);
      if (controller.signal.aborted || launchEpochRef.current !== epoch) return;
      setEvents([]);
      setLaunchArguments(args);
      setLaunchResult(result);
      setStatus("connecting");
      appendEvent("入口工具调用完成", selectedTool.name);
    } catch (reason) {
      if ((controller.signal.aborted && !timedOut) || launchEpochRef.current !== epoch) return;
      const message = timedOut ? "入口工具调用超过 60 秒，请检查服务状态后重试。" : reason instanceof Error ? reason.message : String(reason);
      setStatus("error");
      setLaunchError(message);
      appendEvent("App 启动失败", message);
    } finally {
      if (timeoutId !== undefined) window.clearTimeout(timeoutId);
      if (launchControllerRef.current === controller) launchControllerRef.current = undefined;
    }
  }, [api, appendEvent, html, launchDraft, selectedTool, server.id]);

  useEffect(() => {
    if (!autoLaunch || launchFieldCount !== 0 || autoLaunchAttemptedRef.current || status !== "idle" || !selectedTool || !html || !parsedMeta.valid) return;
    autoLaunchAttemptedRef.current = true;
    onAutoLaunch?.();
    void launch();
  }, [autoLaunch, html, launch, launchFieldCount, onAutoLaunch, parsedMeta.valid, selectedTool, status]);

  useEffect(() => {
    if (!launched || !selectedTool || !securedHtml || !frameRef.current || !launchResult) return;
    const session = connectAppBridge({
      api, serverId: server.id, currentServer: () => serverRef.current, tool: selectedTool,
      frame: frameRef.current, meta, launchArguments, launchResult,
      displayMode: () => displayModeRef.current, setDisplayMode, setHeight: setFrameHeight,
      event: appendEvent, connected: () => setStatus("connected"), documentReady: () => setDocumentReady(true),
      error: (label, reason) => { setStatus("error"); appendEvent(label, reason instanceof Error ? reason.message : String(reason)); },
      requestDownloadApproval, stop,
    });
    bridgeRef.current = session.bridge;
    return () => {
      if (bridgeRef.current === session.bridge) bridgeRef.current = undefined;
      void session.dispose();
    };
  }, [api, appendEvent, launchArguments, launchResult, launched, meta.csp, meta.permissions, requestDownloadApproval, securedHtml, selectedTool?.name, server.id, stop]);

  useEffect(() => {
    const update = () => bridgeRef.current?.setHostContext(selectedTool ? hostContext(selectedTool, displayMode, frameRef.current) : {});
    update();
    const color = window.matchMedia("(prefers-color-scheme: dark)");
    const observer = typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(update);
    if (frameRef.current) observer?.observe(frameRef.current);
    window.addEventListener("resize", update);
    color.addEventListener("change", update);
    return () => { observer?.disconnect(); window.removeEventListener("resize", update); color.removeEventListener("change", update); };
  }, [displayMode, selectedTool, launched]);

  const statusLabel = status === "connected" ? "Host 已连接" : status === "error" ? "Host 异常" : status === "idle" ? "等待启动" : status === "launching" ? "正在调用入口工具" : status === "stopping" ? "正在停止" : "正在连接";
  const statusColor = status === "error" ? "text-danger" : status === "connected" ? "text-success" : status === "idle" ? "text-muted" : "text-warning";
  const auditColor = audit.status === "error" ? "text-danger" : audit.status === "warning" ? "text-warning" : "text-success";
  const auditPanelColor = audit.status === "error" ? "border-danger-border bg-danger-soft" : "border-warning-border bg-warning-soft";
  const fullscreen = displayMode === "fullscreen";
  const canFullscreen = status === "connected" && appSupportsDisplayMode(bridgeRef.current?.getAppCapabilities(), "fullscreen");
  const frameClass = fullscreen ? "min-h-0 flex-1 overflow-hidden" : "min-h-0";
  const auditSummary = audit.status === "complete"
    ? <div className="inline-flex items-center gap-2 text-xs font-medium text-success" role="status"><Check size={15} />兼容性检查通过</div>
    : <div className={`w-full rounded-ui border px-3 py-2 text-left ${auditPanelColor}`} role="status">
      <div className="flex items-center gap-2"><span className={auditColor}>{audit.status === "error" ? <CircleAlert size={15} /> : <Info size={15} />}</span><strong className={`block text-xs font-medium ${auditColor}`}>兼容性检查</strong></div>
      {audit.issues.length > 0 && <ul className="mt-1.5 space-y-1 pl-6 text-xs leading-[18px] text-copy">{audit.issues.map((issue, index) => <li key={`${issue.message}-${index}`} className={issue.severity === "error" ? "text-danger" : "text-warning"}>{issue.message}</li>)}</ul>}
    </div>;

  return <><section className={`flex min-w-0 flex-col overflow-hidden border border-border-subtle bg-surface p-0 ${fullscreen ? "fixed inset-0 z-[var(--ui-z-modal)] shadow-overlay" : "rounded-card shadow-card"} ${launched && !fullscreen ? "min-h-[520px]" : ""}`}>
    <div className="flex min-h-14 flex-none items-center justify-between gap-4 border-b border-border-subtle bg-surface-subtle px-4 py-2.5 max-sm:flex-col max-sm:items-stretch">
      <div className="flex min-w-0 items-center gap-3">
        <span className="flex-none rounded bg-accent-soft px-2 py-1 font-mono text-[10px] font-medium uppercase tracking-[0.08em] text-accent">MCP App</span>
        {tools.length > 1 ? <SelectControl className="min-w-44 max-w-64" ariaLabel="选择 MCP App" value={selectedTool?.name ?? ""} options={tools.map((tool) => ({ value: tool.name, label: tool.title ?? tool.name }))} onChange={(name) => { const tool = tools.find((item) => item.name === name); if (tool) onSelect(tool); }} placeholder="选择 MCP App" /> : <h2 className="truncate text-sm font-semibold">{selectedTool?.title ?? selectedTool?.name ?? "交互界面"}</h2>}
      </div>
      <div className="flex flex-wrap items-center justify-end gap-3 max-sm:w-full max-sm:justify-start">
        <span className={`inline-flex items-center gap-1.5 text-xs font-medium ${statusColor}`}><span className="size-1.5 rounded-full bg-current" />{statusLabel}</span>
        {launched && <Button type="button" size="sm" aria-pressed={fullscreen} disabled={!fullscreen && !canFullscreen}
          title={fullscreen ? "退出全屏（Esc）" : canFullscreen ? "全屏显示 App" : status === "connected" ? "此 App 未声明支持全屏模式" : "App 连接后可全屏"} onClick={toggleFullscreen}>
          {fullscreen ? <Minimize2 aria-hidden="true" size={14} /> : <Maximize2 aria-hidden="true" size={14} />}{fullscreen ? "退出全屏" : "全屏"}
        </Button>}
        {launched ? <Button size="sm" onClick={() => void stop()} disabled={status === "stopping"}><Square aria-hidden="true" size={11} fill="currentColor" strokeWidth={0} />{status === "stopping" ? "正在停止…" : "停止 App"}</Button> : <Button variant="primary" size="sm" onClick={() => void launch()} disabled={!selectedTool || !html || !parsedMeta.valid || status === "launching" || status === "stopping"}><Play size={14} />启动 App</Button>}
      </div>
    </div>

    {!launched ? launchFieldCount === 0 ? <div className="flex min-h-36 flex-col items-center justify-center gap-3 px-5 py-6 text-center">
      {resourceError ? <InlineNotice className="w-full text-left" tone="danger"><span className="font-medium">UI 资源读取失败：</span>{resourceError}</InlineNotice>
        : launchError ? <><InlineNotice className="w-full text-left" tone="danger">{launchError}</InlineNotice><Button size="sm" onClick={() => void launch()}><Play size={14} />重新启动</Button></>
          : <span className="text-xs text-muted">{status === "idle" && (autoLaunchAttemptedRef.current || !autoLaunch) ? "应用已停止，点击启动 App 可重新运行。" : "正在启动应用…"}</span>}
    </div> : <div className="flex flex-col gap-3 p-4">
      {resourceError && <InlineNotice tone="danger"><span className="font-medium">UI 资源读取失败：</span>{resourceError}</InlineNotice>}
      {auditSummary}
      <div className="max-w-4xl rounded-ui border border-border-subtle bg-surface-subtle p-3"><div className="mb-2 text-xs font-medium text-copy">启动参数</div><SchemaArgumentsForm tool={selectedTool} fileInputs={selectedTool ? server.playground?.tools[selectedTool.name]?.fileInputs : undefined} value={launchDraft} onChange={setLaunchDraft} /></div>
      {launchError && <InlineNotice tone="danger">{launchError}</InlineNotice>}
    </div> : <>
      <div className={frameClass}>
        <iframe ref={frameRef} className="block w-full border-0 bg-surface" style={{ height: fullscreen ? "100%" : frameHeight }} title={`${server.config.displayName} MCP App`} srcDoc={documentReady ? securedHtml : undefined} sandbox="allow-scripts allow-downloads allow-forms" allow={allow || undefined} />
      </div>
      <div className={`flex-none border-t border-border-subtle bg-surface-subtle ${fullscreen ? "max-h-[40%] overflow-y-auto" : ""}`}>
        <div className="flex min-h-12 flex-wrap items-center gap-x-5 gap-y-2 px-4 py-2.5">
          <span className={`inline-flex items-center gap-2 text-xs font-medium ${auditColor}`}><ShieldCheck size={15} />声明{audit.status === "complete" ? "完整" : audit.status === "warning" ? `有 ${audit.issues.length} 项建议` : `有 ${audit.issues.length} 项问题`}</span>
          <span className="inline-flex min-w-0 flex-1 items-center gap-2 text-xs text-copy"><Sparkles size={15} className="flex-none" /><span className="flex-none">Host 事件 {events.length}</span>{events.length > 0 && <span className="truncate text-muted">· {events.at(-1)?.label}{events.at(-1)?.detail ? ` · ${events.at(-1)?.detail}` : ""}</span>}</span>
          <Button size="sm" className="flex-none" onClick={() => setDebugOpen((current) => !current)} aria-expanded={debugOpen}>调试详情<ChevronDown size={14} className={`transition-transform ${debugOpen ? "rotate-180" : ""}`} /></Button>
        </div>
        {debugOpen && <div className="grid grid-cols-2 gap-3 border-t border-border-subtle bg-surface-subtle/50 p-4 max-lg:grid-cols-1">
          <div className="rounded-ui border border-border-subtle bg-surface p-3"><div className={`flex items-center gap-2 text-xs font-medium ${auditColor}`}><ShieldCheck size={15} />App 声明 · {audit.status === "complete" ? "完整" : audit.status === "warning" ? "可完善" : "待修复"}</div>{audit.issues.length > 0 && <ul className="mt-2 space-y-1 text-xs text-copy">{audit.issues.map((issue, index) => <li key={`${issue.message}-${index}`} className={issue.severity === "error" ? "text-danger" : "text-warning"}>{issue.message}</li>)}</ul>}<p className="mt-2 text-xs text-muted">CSP 已执行 · 浏览器权限 {Object.keys(meta.permissions ?? {}).join("、") || "未声明"} · 边框偏好 {String(meta.prefersBorder ?? "未声明")}</p></div>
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
