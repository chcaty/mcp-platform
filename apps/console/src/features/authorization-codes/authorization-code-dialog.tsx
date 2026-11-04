import { useState, type FormEvent } from "react";
import { Copy, KeyRound } from "lucide-react";
import { apiErrorMessage, type ApiClient } from "../../api";
import { Button } from "../../components/button";
import { FormDialog } from "../../components/form-dialog";
import { TextAreaField, TextField } from "../../components/form-fields";
import { InlineNotice } from "../../components/inline-notice";
import { useCopyFeedback } from "../../lib/use-copy-feedback";
import { permissionLabels, type AuthorizationPermission, type CreatedAuthorization, type McpOption, type ModelAuthorization } from "./model";

/** Mount for one creation flow. The one-time code and draft never enter the shared cache. */
export function AuthorizationCodeDialog({ api, options, optionsLoading, optionsError, onRetryOptions, onCreated, onClose }: {
  api: ApiClient;
  options: McpOption[];
  optionsLoading: boolean;
  optionsError?: string;
  onRetryOptions: () => void;
  onCreated: (record: ModelAuthorization) => void;
  onClose: () => void;
}) {
  const [name, setName] = useState("");
  const [mcpIds, setMcpIds] = useState<string[]>([]);
  const [permissions, setPermissions] = useState<AuthorizationPermission[]>(["deploy", "publish"]);
  const [expiresAt, setExpiresAt] = useState("");
  const [created, setCreated] = useState<CreatedAuthorization>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const { state: copyState, copy } = useCopyFeedback(created?.code ?? "");

  const save = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    if (!name.trim() || !mcpIds.length || !permissions.length) { setError("请填写名称，并至少选择一个 MCP 和一项权限。"); return; }
    const expiry = expiresAt ? new Date(expiresAt) : undefined;
    if (expiry && (!Number.isFinite(expiry.getTime()) || expiry.getTime() <= Date.now())) { setError("有效期必须晚于当前时间。"); return; }
    setBusy(true); setError(undefined);
    try {
      const result = await api<CreatedAuthorization>("/api/authorization-codes", {
        method: "POST", body: JSON.stringify({ name: name.trim(), mcpIds, permissions, ...(expiry ? { expiresAt: expiry.toISOString() } : {}) }),
      });
      onCreated(result.authorization);
      setCreated(result);
    } catch (reason) { setError(apiErrorMessage(reason)); }
    finally { setBusy(false); }
  };

  if (created) return <FormDialog open onClose={onClose} icon={KeyRound} title="授权码已创建" description="完整授权码仅在本次创建后显示，请现在复制并妥善保存。" closeLabel="关闭新授权码"
    footer={<><Button onClick={() => void copy(created.code)}><Copy aria-hidden="true" size={15} />{copyState === "copied" ? "已复制" : "复制授权码"}</Button><Button variant="primary" onClick={onClose}>我已保存</Button></>}>
    {copyState === "failed" && <InlineNotice className="mb-3" tone="danger">复制失败，请手动复制授权码。</InlineNotice>}
    <p className="mb-3 text-sm font-medium text-ink">{created.authorization.name}</p><TextAreaField label="新授权码" aria-label="新授权码" readOnly spellCheck={false} inputClassName="min-h-28 resize-none font-mono text-xs" value={created.code} hint="关闭后无法再次查看原码；如遗失，请删除并重新创建。" />
  </FormDialog>;

  return <FormDialog open onClose={() => { if (!busy) onClose(); }} icon={KeyRound} title="创建模型授权码" description="选择模型可以管理的 MCP 和操作。" closeLabel="关闭授权码创建" panelClassName="max-w-[720px]"
    footer={<><Button disabled={busy} onClick={onClose}>取消</Button><Button variant="primary" form="authorization-code-form" type="submit" disabled={busy || !name.trim() || !mcpIds.length || !permissions.length}>{busy ? "创建中…" : "生成授权码"}</Button></>}>
    <form id="authorization-code-form" onSubmit={save}>
      <fieldset disabled={busy} className="space-y-5">
        {error && <InlineNotice tone="danger">{error}</InlineNotice>}
        <TextField label="授权名称" required maxLength={100} value={name} onChange={(event) => setName(event.target.value)} placeholder="例如：天气服务部署助手" />
        <fieldset><legend className="mb-2 text-[13px] font-medium text-ink">MCP 范围</legend>
          {optionsError && <InlineNotice className="mb-2" tone="danger">{optionsError}<Button type="button" size="sm" className="ml-2" disabled={optionsLoading} onClick={onRetryOptions}>重试</Button></InlineNotice>}
          {optionsLoading && !options.length ? <p role="status" className="text-xs text-muted">正在读取 MCP 范围…</p> : !options.length ? !optionsError && <p className="text-xs text-muted">暂无可选择的 MCP，请先接入服务或同步仓库。</p> : <div className="grid max-h-52 gap-2 overflow-y-auto rounded-ui border border-border p-3 sm:grid-cols-2">{options.map((option) => <label key={option.id} className="flex min-w-0 cursor-pointer items-start gap-2 text-[13px] text-copy"><input type="checkbox" className="mt-1" checked={mcpIds.includes(option.id)} onChange={(event) => setMcpIds((previous) => event.target.checked ? [...previous, option.id] : previous.filter((id) => id !== option.id))} /><span className="min-w-0"><strong className="block truncate font-medium">{option.label}</strong><code className="block break-all text-xs text-muted">{option.id}</code></span></label>)}</div>}
          <p className="mt-2 text-xs text-muted">已选择 {mcpIds.length} 个 MCP。</p>
        </fieldset>
        <fieldset><legend className="mb-2 text-[13px] font-medium text-ink">操作权限</legend><div className="flex flex-wrap gap-5">{(["deploy", "publish"] as const).map((permission) => <label key={permission} className="flex cursor-pointer items-center gap-2 text-[13px] text-copy"><input type="checkbox" checked={permissions.includes(permission)} onChange={(event) => setPermissions((previous) => event.target.checked ? [...previous, permission] : previous.filter((value) => value !== permission))} />{permissionLabels[permission]}</label>)}</div></fieldset>
        <TextField label="有效期（可选）" type="datetime-local" value={expiresAt} onChange={(event) => setExpiresAt(event.target.value)} hint="留空则长期有效。" />
      </fieldset>
    </form>
  </FormDialog>;
}
