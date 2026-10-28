import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { Globe, Plus, RefreshCw } from "lucide-react";
import { FormDialog } from "../../components/form-dialog";
import { ConfirmDialog } from "../../components/confirm-dialog";
import { EntityCard } from "../../components/entity-card";
import { EmptyState } from "../../components/empty-state";
import { InlineNotice } from "../../components/inline-notice";
import { PageIntro } from "../../components/page-intro";
import type { ApiClient, ExternalServerEntry } from "../../model";

import { ExternalServerForm } from "./external-server-form";

export function ExternalServersDialog({ open, onClose, api, onChanged, inline = false, eyebrow, leading }: {
  open: boolean;
  onClose: () => void;
  api: ApiClient;
  /** Called after a successful save/delete so the service overview refreshes. */
  onChanged: () => void | Promise<void>;
  /** Render the management list inline (Settings page) instead of in a dialog. */
  inline?: boolean;
  /** Inline only: kicker shown beside the 接入方式 title. */
  eyebrow?: ReactNode;
  /** Inline only: row rendered above the list, e.g. the local-source entry. */
  leading?: ReactNode;
}) {
  const [entries, setEntries] = useState<ExternalServerEntry[]>([]);
  const [error, setError] = useState<string>();
  const [notice, setNotice] = useState<string>();
  const [noticeTone, setNoticeTone] = useState<"success" | "warning">("success");
  const [busy, setBusy] = useState(false);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<string>();
  const pendingLoad = useRef<AbortController>(undefined);
  const [editingId, setEditingId] = useState<string>();
  const [pendingDeleteId, setPendingDeleteId] = useState<string>();

  const loadEntries = useCallback(async () => {
    pendingLoad.current?.abort();
    const controller = new AbortController();
    pendingLoad.current = controller;
    setLoading(true); setLoadError(undefined);
    try {
      const list = await api<ExternalServerEntry[]>("/api/external-servers", { signal: controller.signal });
      if (!controller.signal.aborted) setEntries(list);
    } catch (reason) {
      if (!controller.signal.aborted) setLoadError(reason instanceof Error ? reason.message : String(reason));
    } finally { if (!controller.signal.aborted) setLoading(false); }
  }, [api]);

  useEffect(() => {
    if (open) { setEditingId(undefined); setNotice(undefined); void loadEntries(); }
    return () => pendingLoad.current?.abort();
  }, [open, loadEntries]);
  const dismissNotice = useCallback(() => setNotice(undefined), []);
  if (!open) return null;

  const beginEdit = (id: string) => { setEditingId(id); setNotice(undefined); setError(undefined); };
  const beginNew = () => { setEditingId(""); setNotice(undefined); setError(undefined); };

  const removeServer = async (id: string) => {
    setBusy(true); setError(undefined); setNotice(undefined);
    try {
      await api(`/api/servers/${encodeURIComponent(id)}`, { method: "DELETE" });
      setPendingDeleteId(undefined);
      await loadEntries(); await onChanged();
      setNoticeTone("success"); setNotice(`已删除 ${id}。`);
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    } finally { setBusy(false); }
  };

  // Editing stays a modal in both modes, so the list keeps its place underneath.
  const editor = editingId === undefined ? null : <ExternalServerForm
    key={editingId}
    api={api}
    id={editingId}
    entry={entries.find((item) => item.id === editingId)}
    onCancel={() => { setEditingId(undefined); }}
    onSaved={async () => { await loadEntries(); setEditingId(undefined); await onChanged(); }}
    onError={setError}
    error={error}
    notify={(message, tone = "success") => { setNoticeTone(tone); setNotice(message); }}
  />;
  const confirmDelete = <ConfirmDialog
    open={Boolean(pendingDeleteId)}
    title="删除外部 MCP 服务"
    description={`删除 ${pendingDeleteId ?? "当前服务"} 后，其 ACL、下游认证配置和服务注册会一并移除。`}
    confirmLabel="删除服务"
    busy={busy}
    onClose={() => setPendingDeleteId(undefined)}
    onConfirm={() => { if (pendingDeleteId) void removeServer(pendingDeleteId); }}
  />;

  // Cards mirror the Git repository list: kicker, name, url, then the actions.
  // Inline mode owns the whole tab, so its empty state leans on the page-level
  // 注册外部服务 button rather than repeating one.
  const list = entries.length === 0 && loadError
    ? <EmptyState icon={Globe} title="外部服务加载失败" text={loadError} action={<button className="secondary-button" onClick={() => void loadEntries()} disabled={loading}>重试加载</button>} />
    : entries.length === 0 && !loading
    ? <EmptyState icon={Globe} title="还没有外部服务" text="接入已有的 Streamable HTTP MCP 服务。" action={!inline && <button className="primary-button" onClick={beginNew} disabled={busy}><Plus size={15} />注册外部服务</button>} />
    : <section className="flex flex-col gap-3">
      {entries.map(({ id, config }) => (
        <EntityCard key={id} className={editingId === id ? "border-border-strong" : undefined}
          eyebrow={config.authentication ? config.authentication.type === "bearer" ? "Bearer Token" : `API Key · ${config.authentication.header}` : "无下游认证"}
          title={config.displayName}
          description={<span className="mono">{config.url}</span>}
          actions={<>
              <button className="secondary-button" onClick={() => beginEdit(id)} disabled={busy}>{editingId === id ? "编辑中" : "编辑"}</button>
              <button className="secondary-button danger" onClick={() => setPendingDeleteId(id)} disabled={busy}>删除</button>
            </>}
          meta={<>
            <span className="mono">{id}</span>
            <span>{config.enabled ? "已启用" : "已停用"} · {Object.keys(config.headers ?? {}).length} 个请求头</span>
          </>}
        />
      ))}
    </section>;

  if (inline) {
    return <>
      <PageIntro
        className="mb-4"
        eyebrow={eyebrow}
        title="接入方式"
        actions={<><button className="secondary-button" onClick={() => void loadEntries()} disabled={busy || loading}><RefreshCw aria-hidden="true" size={15} />刷新</button><button className="primary-button" onClick={beginNew} disabled={busy}><Plus aria-hidden="true" size={15} />注册外部服务</button></>}
      />
      {error && editingId === undefined && <InlineNotice className="mb-4" tone="danger">{error}</InlineNotice>}
      {loadError && entries.length > 0 && <InlineNotice className="mb-4" tone="danger">刷新外部服务失败：{loadError}</InlineNotice>}
      {notice && <InlineNotice className="mb-4" tone={noticeTone} onDismiss={dismissNotice} autoDismissMs={noticeTone === "success" ? 4_000 : undefined}>{notice}</InlineNotice>}
      {leading}
      {loading && entries.length === 0 && <p className="inline-note">加载中…</p>}
      {list}
      {editor}
      {confirmDelete}
    </>;
  }

  // ---- editor, in a dialog ----
  if (editingId !== undefined) return <>{editor}{confirmDelete}</>;

  // ---- management list, in a dialog ----
  return <><FormDialog open={open} onClose={onClose} icon={Globe} title="外部 MCP 服务" closeLabel="关闭外部 MCP 服务" panelClassName="max-w-[780px]" bodyClassName="flex flex-col">
      {error && <InlineNotice className="mb-3 flex-none" tone="danger">{error}</InlineNotice>}
      {loadError && entries.length > 0 && <InlineNotice className="mb-3 flex-none" tone="danger">刷新外部服务失败：{loadError}</InlineNotice>}
      {notice && <InlineNotice className="mb-3 flex-none" tone={noticeTone} onDismiss={dismissNotice} autoDismissMs={noticeTone === "success" ? 4_000 : undefined}>{notice}</InlineNotice>}

      {(entries.length > 0 || loading) && <div className="mb-3 flex flex-none items-center justify-between">
        {entries.length > 0 ? <><span className="text-xs text-muted">共 {entries.length} 个服务</span><div className="flex gap-2"><button className="secondary-button compact" onClick={() => void loadEntries()} disabled={busy || loading}><RefreshCw aria-hidden="true" size={14} />刷新</button><button className="primary-button" onClick={beginNew} disabled={busy}><Plus size={15} />注册外部服务</button></div></> : <span />}
        {loading && <span className="inline-note">加载中…</span>}
      </div>}

      <div className="min-h-0 flex-1 overflow-auto pr-1">{list}</div>
  </FormDialog>{confirmDelete}</>;
}

/** Management list rendered inline on the Settings page's 服务接入 tab. */
export function ExternalServersPanel({ api, onChanged, eyebrow, leading }: {
  api: ApiClient;
  onChanged: () => void | Promise<void>;
  /** Kicker shown beside the 接入方式 title. */
  eyebrow?: ReactNode;
  /** Row rendered above the list, e.g. the local-source entry. */
  leading?: ReactNode;
}) {
  return <ExternalServersDialog open inline onClose={() => undefined} api={api} onChanged={onChanged} eyebrow={eyebrow} leading={leading} />;
}
