import { useEffect, useMemo, useRef, useState } from "react";
import type { ApiClient, ServerSnapshot, Tool } from "../../model";
import { apiErrorMessage } from "../../api";
import { InlineNotice } from "../../components/inline-notice";
import { initialArguments, schemaProperties } from "../../lib/schema";
import { createSelectionRequests } from "../../lib/selection-requests";
import { ToolPlaygroundPanel } from "../service-playground/tool-panel";

export function ToolWorkbench({ server, tools, api, identityKey, busy }: {
  server: ServerSnapshot; tools: Tool[]; api: ApiClient; identityKey: string; busy: boolean;
}) {
  const [name, setName] = useState<string>();
  const [argumentsText, setArgumentsText] = useState("{}");
  const [argumentMode, setArgumentMode] = useState<"form" | "json">("json");
  const [detailTab, setDetailTab] = useState(0);
  const [result, setResult] = useState("等待调用工具…");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string>();
  const requests = useMemo(createSelectionRequests, []);
  const controller = useRef<AbortController | undefined>(undefined);
  const selected = tools.find((tool) => tool.name === name) ?? tools[0];
  const selection = JSON.stringify([server.id, selected?.name, selected?.inputSchema, identityKey]);
  requests.select(selection);
  useEffect(() => {
    setArgumentsText(JSON.stringify(initialArguments(selected), null, 2));
    setArgumentMode(Object.keys(schemaProperties(selected).properties).length ? "form" : "json");
    setResult("等待调用工具…"); setDetailTab(0); setPending(false); setError(undefined);
    return () => { controller.current?.abort(); requests.invalidate(); };
  }, [selection, requests]);

  const call = async () => {
    if (!selected || pending || busy) return;
    const current = requests.begin();
    controller.current?.abort();
    const operation = new AbortController();
    controller.current = operation;
    setPending(true); setError(undefined);
    try {
      const args: unknown = JSON.parse(argumentsText);
      if (!args || typeof args !== "object" || Array.isArray(args)) throw new Error("工具参数必须是 JSON 对象。");
      const value = await api<unknown>(`/api/playground/${encodeURIComponent(server.id)}/tools/${encodeURIComponent(selected.name)}/call`, {
        method: "POST", body: JSON.stringify({ arguments: args }), signal: operation.signal,
      });
      if (current()) { setResult(JSON.stringify(value, null, 2)); setDetailTab(1); }
    } catch (reason) { if (current() && !operation.signal.aborted) setError(apiErrorMessage(reason)); }
    finally { if (current()) setPending(false); }
  };
  const format = () => {
    try { setArgumentsText(JSON.stringify(JSON.parse(argumentsText), null, 2)); setError(undefined); }
    catch { setError("Arguments 不是有效的 JSON，请检查逗号、引号和括号。"); }
  };
  const changeMode = (mode: "form" | "json") => {
    if (mode === "form") {
      try {
        const value: unknown = JSON.parse(argumentsText);
        if (!value || typeof value !== "object" || Array.isArray(value)) throw new Error();
      } catch { setError("当前 JSON 无法转换为参数表单，请先修正格式。"); return; }
    }
    setArgumentMode(mode); setError(undefined);
  };
  return <div className="flex min-h-0 flex-col gap-3 lg:h-full">
    {error && <InlineNotice tone="danger" onDismiss={() => setError(undefined)}>{error}</InlineNotice>}
    <ToolPlaygroundPanel server={server} tools={tools} selectedTool={selected} onSelectTool={setName}
      detailTab={detailTab} onDetailTabChange={setDetailTab} onCallTool={() => void call()}
      busy={busy || pending} toolBusy={pending} argumentsText={argumentsText} onArgumentsChange={setArgumentsText}
      argumentMode={argumentMode} onArgumentModeChange={changeMode} onFormatArguments={format} result={result} />
  </div>;
}
