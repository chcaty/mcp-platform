import { createContext, useContext, useEffect, useState, type FormEvent, type ReactNode } from "react";
import type { components } from "../generated/manager-api";
import { ManagementQueryProvider, managementScope } from "./management-queries";

export type PlatformAccount = components["schemas"]["PlatformAccount"];
type AuthStatus = components["schemas"]["PlatformAuthStatus"];
type AuthContextValue = { account: PlatformAccount; refresh: () => Promise<void>; logout: () => Promise<void> };
const AuthContext = createContext<AuthContextValue | undefined>(undefined);

async function json<T>(path: string, options?: RequestInit): Promise<T> {
  const response = await fetch(path, { ...options, headers: { "content-type": "application/json", ...options?.headers } });
  const body = await response.json().catch(() => ({})) as { error?: string } & T;
  if (!response.ok) throw new Error(body.error ?? `请求失败（${response.status}）`);
  return body;
}

export function PlatformAuthProvider({ children }: { children: ReactNode }) {
  const [status, setStatus] = useState<AuthStatus>(); const [error, setError] = useState(""); const [busy, setBusy] = useState(false);
  const refresh = async () => setStatus(await json<AuthStatus>("/api/auth/status"));
  useEffect(() => {
    const reload = () => void refresh().catch((reason) => setError(reason instanceof Error ? reason.message : String(reason)));
    reload();
    window.addEventListener("mcp-platform-auth-changed", reload);
    return () => window.removeEventListener("mcp-platform-auth-changed", reload);
  }, []);
  if (!status) return <main className="grid min-h-screen place-items-center bg-canvas p-5"><div className="text-sm text-copy">{error || "正在读取平台账号状态…"}</div></main>;
  if (!status?.authenticated) {
    const submit = async (event: FormEvent<HTMLFormElement>) => {
      event.preventDefault(); setBusy(true); setError(""); const form = new FormData(event.currentTarget);
      try { await json(status?.initialized ? "/api/auth/login" : "/api/auth/setup", { method: "POST", body: JSON.stringify({ username: form.get("username"), displayName: form.get("displayName"), password: form.get("password") }) }); await refresh(); }
      catch (reason) { setError(reason instanceof Error ? reason.message : String(reason)); } finally { setBusy(false); }
    };
    return <main className="grid min-h-screen place-items-center bg-canvas p-5"><form onSubmit={submit} className="w-full max-w-sm rounded-card border border-border bg-surface p-7 shadow-card"><h1 className="text-xl font-semibold">{status?.initialized ? "登录 MCP Platform" : "初始化管理员"}</h1><p className="mt-2 text-sm text-copy">{status?.initialized ? "使用平台管理账号登录。" : "首次启动，请创建独立的平台管理员账号。"}</p><p className="mt-2 rounded-ui bg-surface-muted px-3 py-2 text-xs text-muted">这是 Console 管理身份，用于控制可管理的 MCP；不是 Playground 模拟用户。</p>{!status?.initialized && <label className="mt-5 block text-sm">显示名称<input name="displayName" className="mt-1 w-full rounded-ui border border-border bg-surface px-3 py-2" /></label>}<label className="mt-4 block text-sm">账号<input required name="username" autoComplete="username" className="mt-1 w-full rounded-ui border border-border bg-surface px-3 py-2" /></label><label className="mt-4 block text-sm">密码<input required minLength={8} maxLength={72} type="password" name="password" autoComplete={status?.initialized ? "current-password" : "new-password"} className="mt-1 w-full rounded-ui border border-border bg-surface px-3 py-2" /></label>{error && <p className="mt-3 text-sm text-danger">{error}</p>}<button disabled={busy || !status} className="primary-button mt-5 w-full justify-center">{busy ? "处理中…" : status?.initialized ? "登录" : "创建管理员"}</button></form></main>;
  }
  const logout = async () => { await json("/api/auth/logout", { method: "POST", body: "{}" }); await refresh(); };
  return <AuthContext.Provider value={{ account: status.account!, refresh, logout }}><ManagementQueryProvider scope={managementScope(status.account!)}>{children}</ManagementQueryProvider></AuthContext.Provider>;
}
export function usePlatformAuth() { const value = useContext(AuthContext); if (!value) throw new Error("PlatformAuthProvider is missing"); return value; }
