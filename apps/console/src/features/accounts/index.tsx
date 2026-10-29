import { useEffect, useState, type FormEvent } from "react";
import type { ApiClient } from "../../api";
import { InlineNotice } from "../../components/inline-notice";
import { EmptyState } from "../../components/empty-state";
import { ConfirmDialog } from "../../components/confirm-dialog";
import { EntityCard } from "../../components/entity-card";
import { FormDialog } from "../../components/form-dialog";
import { TextField } from "../../components/form-fields";
import { PageIntro } from "../../components/page-intro";
import { SectionHeading } from "../../components/section-heading";
import { ToggleField } from "../../components/common";
import { Plus, UsersRound } from "lucide-react";
import { usePlatformAuth, type PlatformAccount } from "../../app/platform-auth";

type AccountDraft = {
  username: string;
  displayName: string;
  password: string;
  role: "admin" | "project";
  enabled: boolean;
  mcpIds: string;
};

const emptyDraft = (): AccountDraft => ({
  username: "", displayName: "", password: "", role: "project", enabled: true, mcpIds: "",
});

function parseMCPIDs(value: string): string[] {
  return Array.from(new Set(value.split(/[\s,]+/).map((id) => id.trim()).filter(Boolean)));
}

export function AccountsView({ api }: { api: ApiClient }) {
  const { account: current } = usePlatformAuth();
  const [items, setItems] = useState<PlatformAccount[]>([]);
  const [draft, setDraft] = useState<AccountDraft>(emptyDraft());
  const [editingId, setEditingId] = useState<string>();
  const [editorOpen, setEditorOpen] = useState(false);
  const [pendingDelete, setPendingDelete] = useState<PlatformAccount>();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  const load = async () => {
    try {
      setItems(await api<PlatformAccount[]>("/api/accounts"));
      setError("");
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    }
  };
  useEffect(() => { void load(); }, []);

  const reset = () => { setDraft(emptyDraft()); setEditingId(undefined); setEditorOpen(false); };
  const create = () => { setDraft(emptyDraft()); setEditingId(undefined); setError(""); setEditorOpen(true); };
  const edit = (account: PlatformAccount) => {
    setError("");
    setEditingId(account.id);
    setDraft({
      username: account.username,
      displayName: account.displayName ?? "",
      password: "",
      role: account.role,
      enabled: account.enabled,
      mcpIds: account.mcpIds.join(", "),
    });
    setEditorOpen(true);
  };
  const save = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    setBusy(true); setError("");
    const body = {
      username: draft.username.trim(),
      displayName: draft.displayName.trim(),
      role: draft.role,
      enabled: draft.enabled,
      mcpIds: draft.role === "project" ? parseMCPIDs(draft.mcpIds) : [],
      ...(!editingId || draft.password ? { password: draft.password } : {}),
    };
    try {
      await api(editingId ? `/api/accounts/${encodeURIComponent(editingId)}` : "/api/accounts", {
        method: editingId ? "PUT" : "POST",
        body: JSON.stringify(body),
      });
      reset();
      await load();
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    } finally {
      setBusy(false);
    }
  };
  const toggle = async (account: PlatformAccount) => {
    setBusy(true); setError("");
    try {
      await api(`/api/accounts/${encodeURIComponent(account.id)}`, { method: "PUT", body: JSON.stringify({ enabled: !account.enabled }) });
      await load();
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    } finally { setBusy(false); }
  };
  const remove = async (account: PlatformAccount) => {
    setBusy(true); setError("");
    try {
      await api(`/api/accounts/${encodeURIComponent(account.id)}`, { method: "DELETE" });
      if (editingId === account.id) reset();
      await load();
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    } finally { setBusy(false); setPendingDelete(undefined); }
  };

  return <div className="space-y-5 pb-1">
    <PageIntro title="登录账号管理" description="管理 Console 登录账号及项目账号可访问的 MCP。这里的身份不用于 Playground 或 MCP 调用。" actions={<button className="primary-button" onClick={create}><Plus aria-hidden="true" size={15} />新增账号</button>} />
    {error && !editorOpen && <InlineNotice tone="danger">{error}</InlineNotice>}
    <section>
      <SectionHeading className="mb-3" title="账号列表" aside={<span className="text-xs text-muted">共 {items.length} 个</span>} />
      {items.length === 0 ? <EmptyState icon={UsersRound} title="还没有账号" text="创建账号后，可在这里管理访问权限。" /> : <div className="grid gap-3 xl:grid-cols-2">
        {items.map((account) => <EntityCard key={account.id}
          eyebrow={account.enabled ? "已启用" : "已停用"}
          title={account.displayName || account.username}
          description={<code className="mono" translate="no">{account.username}</code>}
          actions={<>
            <button className="secondary-button compact" disabled={busy} onClick={() => edit(account)}>编辑</button>
            <button className="secondary-button compact" disabled={busy} onClick={() => void toggle(account)}>{account.enabled ? "停用" : "启用"}</button>
            <button className="secondary-button compact danger" disabled={busy || account.id === current.id} onClick={() => setPendingDelete(account)}>删除</button>
          </>}
          meta={<><span>{account.role === "admin" ? "管理员 · 全部 MCP" : "项目账号"}</span>{account.role === "project" && <span>{account.mcpIds.length ? `可访问：${account.mcpIds.join(", ")}` : "未分配 MCP"}</span>}</>}
        />)}
      </div>}
    </section>

    <FormDialog open={editorOpen} onClose={() => { if (!busy) reset(); }} icon={UsersRound} title={editingId ? "编辑账号" : "新增账号"} description="配置 Console 登录身份与项目 MCP 权限。" closeLabel="关闭账号编辑器" panelClassName="max-w-[720px]" footer={<><button type="button" className="secondary-button" onClick={reset} disabled={busy}>取消</button><button type="submit" form="account-editor-form" disabled={busy} className="primary-button">{busy ? "保存中…" : editingId ? "保存修改" : "创建账号"}</button></>}>
      <form id="account-editor-form" onSubmit={save}>
      {error && <InlineNotice className="mb-4" tone="danger">{error}</InlineNotice>}
      <div className="grid gap-3 md:grid-cols-2">
        <TextField label="登录账号" required minLength={3} maxLength={64} value={draft.username} onChange={(event) => setDraft((value) => ({ ...value, username: event.target.value }))} placeholder="登录账号" />
        <TextField label="显示名称" value={draft.displayName} onChange={(event) => setDraft((value) => ({ ...value, displayName: event.target.value }))} placeholder="显示名称" />
        <TextField label={editingId ? "新密码" : "密码"} required={!editingId} minLength={8} maxLength={72} type="password" value={draft.password} onChange={(event) => setDraft((value) => ({ ...value, password: event.target.value }))} placeholder={editingId ? "留空则不修改" : "8-72 位"} />
        <label className="form-field"><span className="form-field__label">账号角色</span><select value={draft.role} onChange={(event) => setDraft((value) => ({ ...value, role: event.target.value as AccountDraft["role"] }))} className="form-field__control"><option value="project">项目账号</option><option value="admin">管理员</option></select></label>
        {draft.role === "project" && <TextField className="md:col-span-2" label="可访问的 MCP ID" value={draft.mcpIds} onChange={(event) => setDraft((value) => ({ ...value, mcpIds: event.target.value }))} placeholder="weather-mcp, order-mcp" hint="使用逗号或空格分隔；留空表示该项目账号暂时看不到任何 MCP。" />}
        <ToggleField checked={draft.enabled} onChange={(enabled) => setDraft((value) => ({ ...value, enabled }))} label="启用账号" />
      </div>
      </form>
    </FormDialog>
    <ConfirmDialog open={Boolean(pendingDelete)} title={`删除账号 ${pendingDelete?.username ?? ""}`} description="删除后该账号将无法再登录 Console。" confirmLabel="删除账号" busy={busy} onClose={() => setPendingDelete(undefined)} onConfirm={() => { if (pendingDelete) void remove(pendingDelete); }} />
  </div>;
}
