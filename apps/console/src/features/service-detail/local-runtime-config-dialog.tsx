import { useEffect, useState } from "react";
import { Settings2 } from "lucide-react";
import type { ApiClient, DeploymentEnvOverrides, LocalRuntimeConfig, ServerSnapshot } from "../../model";
import { FormDialog } from "../../components/form-dialog";

export function LocalRuntimeConfigDialog({ open, server, api, onClose }: {
  open: boolean;
  server: ServerSnapshot;
  api: ApiClient;
  onClose: () => void;
}) {
  const [config, setConfig] = useState<LocalRuntimeConfig>();
  const [jsonDraft, setJsonDraft] = useState("{}");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  useEffect(() => {
    if (!open) return;
    setConfig(undefined); setJsonDraft("{}"); setBusy(true); setError(undefined);
    void api<LocalRuntimeConfig>(`/api/servers/${encodeURIComponent(server.id)}/local-runtime-config`)
      .then((result) => {
        setConfig(result);
        const editable: Record<string, unknown> = { ...result.declaredEnv };
        for (const [name, override] of Object.entries(result.envOverrides)) {
          editable[name] = override.kind === "literal" ? override.value
            : override.kind === "secret" ? { $secret: override.secretRef }
              : null;
        }
        setJsonDraft(JSON.stringify(editable, null, 2));
      })
      .catch((reason) => setError(reason instanceof Error ? reason.message : String(reason)))
      .finally(() => setBusy(false));
  }, [api, open, server.id]);

  const save = async () => {
    if (!config) return;
    let parsed: unknown;
    try { parsed = JSON.parse(jsonDraft); }
    catch (reason) { setError(`JSON 格式错误：${reason instanceof Error ? reason.message : String(reason)}`); return; }
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) { setError("环境配置必须是 JSON 对象"); return; }
    const values = parsed as Record<string, unknown>;
    const overrides: DeploymentEnvOverrides = {};
    for (const [name, value] of Object.entries(values)) {
      if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(name)) { setError(`环境变量名称格式不正确：${name}`); return; }
      if (config.reservedNames.includes(name)) { setError(`${name} 由本地托管进程管理，不能覆盖`); return; }
      if (typeof value === "string") {
        if (config.declaredEnv[name] !== value) overrides[name] = { kind: "literal", value };
        continue;
      }
      if (value === null) { overrides[name] = { kind: "remove" }; continue; }
      if (typeof value === "object" && !Array.isArray(value)) {
        const marker = value as Record<string, unknown>;
        if (marker.$inherit === true && config.inheritEnv.includes(name)) continue;
        if (typeof marker.$secret === "string" && marker.$secret.trim()) {
          overrides[name] = { kind: "secret", secretRef: marker.$secret.trim() }; continue;
        }
      }
      setError(`${name} 必须是字符串、null、{"$secret":"引用"} 或 {"$inherit":true}`); return;
    }
    for (const name of Object.keys(config.declaredEnv)) {
      if (!(name in values)) overrides[name] = { kind: "remove" };
    }
    setBusy(true); setError(undefined);
    try {
      const updated = await api<LocalRuntimeConfig>(`/api/servers/${encodeURIComponent(server.id)}/local-runtime-config`, {
        method: "PUT", headers: { "content-type": "application/json" }, body: JSON.stringify({ envOverrides: overrides }),
      });
      setConfig(updated); onClose();
    } catch (reason) { setError(reason instanceof Error ? reason.message : String(reason)); }
    finally { setBusy(false); }
  };

  const formatJson = () => {
    try {
      const parsed = JSON.parse(jsonDraft) as unknown;
      if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
        setError("环境配置必须是 JSON 对象");
        return;
      }
      setJsonDraft(JSON.stringify(parsed, null, 2));
      setError(undefined);
    } catch (reason) {
      setError(`JSON 格式错误：${reason instanceof Error ? reason.message : String(reason)}`);
    }
  };

  return <FormDialog
    open={open}
    onClose={() => { if (!busy) onClose(); }}
    icon={Settings2}
    title="本地运行环境"
    description="保存后重启当前 MCP；Secret 仅保存引用。"
    closeLabel="关闭本地运行环境配置"
    panelClassName="h-[min(760px,calc(100vh-40px))] max-w-[780px]"
    bodyClassName="flex min-w-0 flex-col gap-3 overflow-x-hidden"
    footer={<><button className="secondary-button" onClick={onClose} disabled={busy}>取消</button><button className="primary-button" onClick={() => void save()} disabled={busy || !config}>{busy ? "应用中…" : "保存并重启"}</button></>}
  >
    {error && <p className="rounded-ui bg-danger-soft px-3 py-2 text-xs text-danger">{error}</p>}
    <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden rounded-ui border border-border bg-surface">
      <div className="flex flex-none items-center justify-between border-b border-border bg-surface-subtle px-4 py-2">
        <span className="font-mono text-xs text-copy">runtime.env.json</span>
        <button type="button" className="min-h-8 rounded-ui px-2 text-xs text-copy hover:bg-surface-muted hover:text-ink disabled:opacity-50" onClick={formatJson} disabled={busy || !config}>格式化</button>
      </div>
      <textarea className="block min-h-[300px] min-w-0 flex-1 resize-none overflow-auto bg-surface p-4 font-mono text-xs leading-5 text-ink outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-accent/30" value={jsonDraft} onChange={(event) => setJsonDraft(event.target.value)} spellCheck={false} disabled={busy || !config} aria-label="本地运行环境 JSON" />
    </div>
  </FormDialog>;
}
