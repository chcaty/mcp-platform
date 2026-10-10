import { useEffect, useState, type FormEvent } from "react";
import type { ApiClient } from "../../api";
import { InlineNotice } from "../../components/inline-notice";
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
    if (!confirm(`删除账号 ${account.username}？`)) return;
    setBusy(true); setError("");
    try {
      await api(`/api/accounts/${encodeURIComponent(account.id)}`, { method: "DELETE" });
      if (editingId === account.id) reset();
      await load();
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    } finally { setBusy(false); }
  };

  return <div className="space-y-5 overflow-auto pb-1">
    {error && <InlineNotice tone="danger">{error}</InlineNotice>}
    <section className="rounded-card border border-border bg-surface p-6 shadow-card">
      <div className="flex items-center justify-between gap-4 max-sm:items-start">
        <div><h2 className="text-base font-semibold">平台账号</h2><p className="mt-1 text-sm text-copy">用于登录 Console 和控制管理权限。项目账号只可管理分配的 MCP；它不会作为 Playground 或 MCP 调用用户。</p></div>
        <button className="secondary-button flex-none" onClick={() => void logout()}>退出 {current.username}</button>
      </div>
      <div className="mt-5 divide-y divide-border-subtle">
        {items.map((account) => <div key={account.id} className="flex items-center gap-3 py-3 max-md:flex-wrap">
          <div className="min-w-0 flex-1">
            <strong className="text-sm">{account.displayName || account.username}</strong>
            <div className="mt-0.5 text-xs text-muted">{account.username} · {account.role === "admin" ? "管理员 · 全部 MCP" : `项目账号 · ${account.mcpIds.join(", ") || "未分配 MCP"}`}</div>
          </div>
          <span className="text-xs text-muted">{account.enabled ? "已启用" : "已停用"}</span>
          <button className="secondary-button compact" disabled={busy} onClick={() => edit(account)}>编辑</button>
          <button className="secondary-button compact" disabled={busy} onClick={() => void toggle(account)}>{account.enabled ? "停用" : "启用"}</button>
          <button className="secondary-button compact danger" disabled={busy || account.id === current.id} onClick={() => void remove(account)}>删除</button>
        </div>)}
      </div>
    </section>

    <form onSubmit={save} className="rounded-card border border-border bg-surface p-6 shadow-card">
      <div className="flex items-center justify-between gap-3"><h2 className="text-base font-semibold">{editingId ? "编辑账号" : "新增账号"}</h2>{editingId && <button type="button" className="secondary-button compact" onClick={reset}>取消编辑</button>}</div>
      <div className="mt-4 grid gap-3 md:grid-cols-2">
        <input required minLength={3} maxLength={64} value={draft.username} onChange={(event) => setDraft((value) => ({ ...value, username: event.target.value }))} placeholder="登录账号" className="rounded-ui border border-border bg-surface px-3 py-2" />
        <input value={draft.displayName} onChange={(event) => setDraft((value) => ({ ...value, displayName: event.target.value }))} placeholder="显示名称" className="rounded-ui border border-border bg-surface px-3 py-2" />
        <input required={!editingId} minLength={8} maxLength={72} type="password" value={draft.password} onChange={(event) => setDraft((value) => ({ ...value, password: event.target.value }))} placeholder={editingId ? "新密码（留空则不修改）" : "密码（8-72 位）"} className="rounded-ui border border-border bg-surface px-3 py-2" />
        <select value={draft.role} onChange={(event) => setDraft((value) => ({ ...value, role: event.target.value as AccountDraft["role"] }))} className="rounded-ui border border-border bg-surface px-3 py-2"><option value="project">项目账号</option><option value="admin">管理员</option></select>
        {draft.role === "project" && <label className="md:col-span-2"><span className="mb-1 block text-xs font-medium text-copy">可访问的 MCP ID</span><input value={draft.mcpIds} onChange={(event) => setDraft((value) => ({ ...value, mcpIds: event.target.value }))} placeholder="weather-mcp, order-mcp" className="w-full rounded-ui border border-border bg-surface px-3 py-2" /><small className="mt-1 block text-xs text-muted">使用逗号或空格分隔；留空表示该项目账号暂时看不到任何 MCP。</small></label>}
        <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={draft.enabled} onChange={(event) => setDraft((value) => ({ ...value, enabled: event.target.checked }))} />启用账号</label>
      </div>
      <button disabled={busy} className="primary-button mt-4">{busy ? "保存中…" : editingId ? "保存修改" : "创建账号"}</button>
    </form>
  </div>;
}
