import { useState } from "react";
import { Globe, KeyRound, Plus, Trash2 } from "lucide-react";
import { cx, SelectControl, ToggleField } from "../../components/common";
import { FormDialog } from "../../components/form-dialog";
import { TextField } from "../../components/form-fields";
import { InlineNotice } from "../../components/inline-notice";
import type { ApiClient, DownstreamAuthentication, ExternalServerEntry, HttpServerConfig, ServerSnapshot } from "../../model";
import { headerRowsError, parseHeaderRows, serializeHeaderRows, type HeaderRow } from "./header-rows";

const ID_PATTERN = /^[a-zA-Z0-9][a-zA-Z0-9_-]*$/;
const inputClass = "form-field__control";
type AuthKind = "none" | "bearer" | "api-key";

export function ExternalServerForm({ api, id, entry, onCancel, onSaved, onError, error, notify }: {
  api: ApiClient;
  /** Empty string = create; otherwise edit the entry with this id. */
  id: string;
  entry?: ExternalServerEntry;
  onCancel: () => void;
  onSaved: (id: string) => void | Promise<void>;
  onError: (message: string | undefined) => void;
  error?: string;
  notify: (message: string | undefined, tone?: "success" | "warning") => void;
}) {
  const creating = id === "";
  const [draftId, setDraftId] = useState(id);
  const config = entry?.config;
  const [displayName, setDisplayName] = useState(config?.displayName ?? "");
  const [url, setUrl] = useState(config?.url ?? "");
  const [enabled, setEnabled] = useState(config?.enabled ?? true);
  const [expose, setExpose] = useState(config?.expose ?? true);
  const [rows, setRows] = useState<HeaderRow[]>(() => parseHeaderRows(config?.headers));
  const [authKind, setAuthKind] = useState<AuthKind>(config?.authentication?.type ?? "none");
  const [authSecretRef, setAuthSecretRef] = useState(config?.authentication?.secretRef ?? "");
  const [authHeader, setAuthHeader] = useState(config?.authentication?.type === "api-key" ? config.authentication.header : "X-API-Key");
  const loaded = creating || Boolean(entry);
  const [busy, setBusy] = useState(false);

  const setRow = (index: number, patch: Partial<HeaderRow>) => setRows((current) =>
    current.map((row, rowIndex) => rowIndex === index ? { ...row, ...patch } : row));

  const save = async () => {
    if (busy || !loaded) return;
    const targetId = draftId.trim();
    if (!creating && !targetId) { onError("缺少服务 ID。"); return; }
    if (creating && (!targetId || !ID_PATTERN.test(targetId))) {
      onError("服务 ID 以字母/数字开头，只能包含字母、数字、-、_。");
      return;
    }
    if (!displayName.trim()) { onError("请填写显示名称。"); return; }
    try {
      const parsed = new URL(url.trim());
      if (parsed.protocol !== "http:" && parsed.protocol !== "https:") throw new Error();
    } catch {
      onError("请填写有效的 HTTP(S) URL。");
      return;
    }
    if (authKind !== "none" && !authSecretRef.trim()) { onError("请填写认证用 Secret 引用。"); return; }
    if (authKind === "api-key" && !authHeader.trim()) { onError("请填写 API Key 的 Header 名称。"); return; }
    const headerError = headerRowsError(rows);
    if (headerError) { onError(headerError); return; }
    const headers = serializeHeaderRows(rows);
    const authentication: DownstreamAuthentication | undefined =
      authKind === "none" ? undefined
        : authKind === "bearer" ? { type: "bearer", secretRef: authSecretRef.trim() }
          : { type: "api-key", secretRef: authSecretRef.trim(), header: authHeader.trim() };
    const config: HttpServerConfig = {
      displayName: displayName.trim(), transport: "http", url: url.trim(),
      headers, authentication, enabled, expose,
      ...(entry?.config.metadata ? { metadata: entry.config.metadata } : {}),
    };
    setBusy(true); onError(undefined); notify(undefined);
    try {
      const snapshot = await api<ServerSnapshot>(`/api/servers/${encodeURIComponent(targetId)}`, {
        method: "PUT", body: JSON.stringify(config),
      });
      await onSaved(targetId);
      if (snapshot.status === "error") notify(`已保存 ${targetId}，但连接测试失败：${snapshot.error ?? "未知错误"}`, "warning");
      else notify(`已保存 ${targetId}，MCP 连接成功（${snapshot.tools.length} 个工具）。`);
    } catch (reason) {
      onError(reason instanceof Error ? reason.message : String(reason));
    } finally { setBusy(false); }
  };

  return <FormDialog open onClose={() => { if (!busy) onCancel(); }} icon={Globe} title={creating ? "注册外部 MCP 服务" : `编辑外部服务 ${draftId}`} description="连接已有的 Streamable HTTP MCP 服务。" closeLabel="返回外部服务列表" panelClassName="max-w-[780px]" bodyClassName="space-y-4" footer={loaded ? <><button className="secondary-button" onClick={onCancel} disabled={busy}>取消</button><button className="primary-button" onClick={save} disabled={busy}>{busy ? "保存中…" : creating ? "注册并连接" : "保存并重连"}</button></> : undefined}>
      {!loaded ? <InlineNotice tone="danger">找不到外部服务 {id}，请返回列表刷新。</InlineNotice> : <>
        {error && <InlineNotice tone="danger">{error}</InlineNotice>}
        <div className="flex flex-col gap-4">
          <div className="grid grid-cols-2 gap-3 max-sm:grid-cols-1">
            <TextField label="服务 ID" value={draftId} onChange={creating ? (event) => setDraftId(event.target.value) : undefined} placeholder="third-party-tools" disabled={busy || !creating} />
            <TextField label="显示名称" value={displayName} onChange={(event) => setDisplayName(event.target.value)} placeholder="第三方工具服务" disabled={busy} />
          </div>
          <TextField label="MCP URL" value={url} onChange={(event) => setUrl(event.target.value)} placeholder="https://mcp.example.com/mcp" disabled={busy} />

          <div className="grid grid-cols-2 gap-2 rounded-ui bg-surface-subtle p-2 max-sm:grid-cols-1">
            <ToggleField className="min-h-10 rounded-ui border border-border-subtle bg-surface px-3 py-2" checked={enabled} onChange={setEnabled} disabled={busy} label="启用连接" />
            <ToggleField className="min-h-10 rounded-ui border border-border-subtle bg-surface px-3 py-2" checked={expose} onChange={setExpose} disabled={busy} label="加入服务概览/发现" />
          </div>

          <section className="flex flex-col gap-2">
            <div className="flex items-center justify-between"><strong className="text-[13px] text-ink">请求头</strong><button className="secondary-button compact" onClick={() => setRows((current) => [...current, { name: "", value: "", secret: false }])} disabled={busy}><Plus size={14} />添加请求头</button></div>
            {rows.length === 0 ? <p className="text-xs text-muted">暂无请求头。</p>
              : <div className="flex flex-col gap-2">{rows.map((row, index) => (
                <div className="grid grid-cols-[1fr_1.4fr_auto_auto] gap-2 max-sm:grid-cols-[1fr_1fr_auto_auto]" key={index}>
                  <input className={inputClass} value={row.name} aria-label={`请求头 ${index + 1} 名称`} placeholder="Header 名（如 X-API-Key）" onChange={(event) => setRow(index, { name: event.target.value })} disabled={busy} />
                  <input className={inputClass} value={row.value} aria-label={`请求头 ${index + 1} 值`} placeholder={row.secret ? "env:TOKEN_NAME / 密钥名" : "值（字面量）"} onChange={(event) => setRow(index, { value: event.target.value })} disabled={busy} />
                  <button type="button" className={cx("inline-flex items-center gap-1 rounded-control border bg-transparent px-3 text-xs text-copy", row.secret ? "border-[var(--ui-action-primary)] bg-[var(--ui-action-primary-text)] text-[var(--ui-action-primary)]" : "border-border")} onClick={() => setRow(index, { secret: !row.secret })} disabled={busy} aria-pressed={row.secret} aria-label={`请求头 ${index + 1} 使用 Secret 引用`} title="切换为 Secret 引用"><KeyRound size={14} /><span>{row.secret ? "Secret" : "字面量"}</span></button>
                  <button type="button" className="icon-button" onClick={() => setRows((current) => current.filter((_, rowIndex) => rowIndex !== index))} disabled={busy} aria-label={`删除请求头 ${index + 1}`}><Trash2 size={14} /></button>
                </div>
              ))}</div>}
          </section>

          <section className="flex flex-col gap-2">
            <div><strong className="text-[13px] text-ink">认证</strong><p className="mt-1 text-xs leading-5 text-muted">凭据使用 Secret 引用。</p></div>
            <div className="grid grid-cols-3 items-end gap-3 max-sm:grid-cols-1">
              <div className="form-field"><span className="form-field__label">认证方式</span><SelectControl value={authKind} options={[{ value: "none", label: "无（如需凭据请放在请求头）" }, { value: "bearer", label: "Bearer Token" }, { value: "api-key", label: "API Key Header" }]} onChange={setAuthKind} disabled={busy} ariaLabel="外部服务认证方式" /></div>
              {authKind !== "none" && <TextField label="Secret 引用" value={authSecretRef} onChange={(event) => setAuthSecretRef(event.target.value)} placeholder="env:DOWNSTREAM_TOKEN 或 密钥名" disabled={busy} />}
              {authKind === "api-key" && <TextField label="Header 名称" value={authHeader} onChange={(event) => setAuthHeader(event.target.value)} placeholder="X-API-Key" disabled={busy} />}
            </div>
          </section>
        </div>
      </>}
  </FormDialog>;
}
