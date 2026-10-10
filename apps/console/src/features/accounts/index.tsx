import { useEffect, useState, type FormEvent } from "react";
import type { ApiClient } from "../../api";
import { InlineNotice } from "../../components/inline-notice";
import { EmptyState } from "../../components/empty-state";
import { ConfirmDialog } from "../../components/confirm-dialog";
import { TextField } from "../../components/form-fields";
import { PageIntro } from "../../components/page-intro";
import { SectionHeading } from "../../components/section-heading";
import { ToggleField } from "../../components/common";
import { UsersRound } from "lucide-react";
import { usePlatformAuth, type PlatformAccount } from "../../platform-auth";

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
  const { account: current, logout } = usePlatformAuth();
  const [items, setItems] = useState<PlatformAccount[]>([]);
  const [draft, setDraft] = useState<AccountDraft>(emptyDraft());
  const [editingId, setEditingId] = useState<string>();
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

  const reset = () => { setDraft(emptyDraft()); setEditingId(undefined); };
  const edit = (account: PlatformAccount) => {
    setEditingId(account.id);
    setDraft({
      username: account.username,
      displayName: account.displayName ?? "",
      password: "",
      role: account.role,
      enabled: account.enabled,
      mcpIds: account.mcpIds.join(", "),
    });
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

  return <div className="space-y-5 overflow-auto pb-1">
    {error && <InlineNotice tone="danger">{error}</InlineNotice>}
    <PageIntro title="平台账号" description="用于登录 Console 和控制管理权限。项目账号只可管理分配的 MCP；它不会作为 Playground 或 MCP 调用用户。" actions={<button className="secondary-button" onClick={() => void logout()}>退出 {current.username}</button>} />
    <section className="panel">
      <SectionHeading title="账号列表" aside={<span className="text-xs text-muted">共 {items.length} 个</span>} />
      <div className="mt-4 divide-y divide-border-subtle">
        {items.length === 0 && <EmptyState icon={UsersRound} title="还没有账号" text="创建账号后，可在这里管理访问权限。" />}
        {items.map((account) => <div key={account.id} className="flex items-center gap-3 py-3 max-md:flex-wrap">
          <div className="min-w-0 flex-1">
            <strong className="text-sm">{account.displayName || account.username}</strong>
            <div className="mt-0.5 text-xs text-muted">{account.username} · {account.role === "admin" ? "管理员 · 全部 MCP" : `项目账号 · ${account.mcpIds.join(", ") || "未分配 MCP"}`}</div>
          </div>
          <span className="text-xs text-muted">{account.enabled ? "已启用" : "已停用"}</span>
          <button className="secondary-button compact" disabled={busy} onClick={() => edit(account)}>编辑</button>
          <button className="secondary-button compact" disabled={busy} onClick={() => void toggle(account)}>{account.enabled ? "停用" : "启用"}</button>
          <button className="secondary-button compact danger" disabled={busy || account.id === current.id} onClick={() => setPendingDelete(account)}>删除</button>
        </div>)}
      </div>
    </section>

    <form onSubmit={save} className="panel">
      <SectionHeading title={editingId ? "编辑账号" : "新增账号"} aside={editingId && <button type="button" className="secondary-button compact" onClick={reset}>取消编辑</button>} />
      <div className="mt-4 grid gap-3 md:grid-cols-2">
        <TextField label="登录账号" required minLength={3} maxLength={64} value={draft.username} onChange={(event) => setDraft((value) => ({ ...value, username: event.target.value }))} placeholder="登录账号" />
        <TextField label="显示名称" value={draft.displayName} onChange={(event) => setDraft((value) => ({ ...value, displayName: event.target.value }))} placeholder="显示名称" />
        <TextField label={editingId ? "新密码" : "密码"} required={!editingId} minLength={8} maxLength={72} type="password" value={draft.password} onChange={(event) => setDraft((value) => ({ ...value, password: event.target.value }))} placeholder={editingId ? "留空则不修改" : "8-72 位"} />
        <label className="form-field"><span className="form-field__label">账号角色</span><select value={draft.role} onChange={(event) => setDraft((value) => ({ ...value, role: event.target.value as AccountDraft["role"] }))} className="form-field__control"><option value="project">项目账号</option><option value="admin">管理员</option></select></label>
        {draft.role === "project" && <TextField className="md:col-span-2" label="可访问的 MCP ID" value={draft.mcpIds} onChange={(event) => setDraft((value) => ({ ...value, mcpIds: event.target.value }))} placeholder="weather-mcp, order-mcp" hint="使用逗号或空格分隔；留空表示该项目账号暂时看不到任何 MCP。" />}
        <ToggleField checked={draft.enabled} onChange={(enabled) => setDraft((value) => ({ ...value, enabled }))} label="启用账号" />
      </div>
      <button disabled={busy} className="primary-button mt-4">{busy ? "保存中…" : editingId ? "保存修改" : "创建账号"}</button>
    </form>
    <ConfirmDialog open={Boolean(pendingDelete)} title={`删除账号 ${pendingDelete?.username ?? ""}`} description="删除后该账号将无法再登录 Console。" confirmLabel="删除账号" busy={busy} onClose={() => setPendingDelete(undefined)} onConfirm={() => { if (pendingDelete) void remove(pendingDelete); }} />
  </div>;
}
