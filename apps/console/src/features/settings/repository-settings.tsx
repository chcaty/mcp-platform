import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { GitBranch, Plus, RefreshCw } from "lucide-react";
import { ApiError, apiErrorMessage } from "../../api";
import { useManagementScope } from "../../app/management-queries";
import { Button } from "../../components/button";
import { ConfirmDialog } from "../../components/confirm-dialog";
import { EmptyState } from "../../components/empty-state";
import { EntityCard } from "../../components/entity-card";
import { InlineNotice } from "../../components/inline-notice";
import { PageIntro } from "../../components/page-intro";
import type { ApiClient, RepositorySpec, RepositoryView } from "../../model";
import { repositoryListQuery } from "../repositories/repository-queries";
import { RepositoryEditor } from "./repository-editor";

export function RepositorySettings({ api, repositoriesManaged, onRepositoryRemoved }: {
  api: ApiClient;
  repositoriesManaged: boolean;
  onRepositoryRemoved?: (id: string) => void | Promise<void>;
}) {
  const client = useQueryClient();
  const scope = useManagementScope();
  const query = repositoryListQuery(api, scope);
  const catalog = useQuery(query);
  const blocked = catalog.error instanceof ApiError && [401, 403, 404].includes(catalog.error.status);
  const entries = blocked ? [] : catalog.data ?? [];
  const loadError = catalog.error ? apiErrorMessage(catalog.error) : undefined;
  const [editor, setEditor] = useState<{ initial?: RepositorySpec }>();
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [pendingDelete, setPendingDelete] = useState<string>();

  async function refreshRepositories(updated?: RepositoryView) {
    const filter = { queryKey: query.queryKey };
    await client.cancelQueries(filter);
    if (updated) {
      client.setQueryData<RepositoryView[]>(query.queryKey, (current) => {
        if (!current) return [updated];
        return current.some(({ spec }) => spec.id === updated.spec.id)
          ? current.map((entry) => entry.spec.id === updated.spec.id ? updated : entry)
          : [...current, updated];
      });
    }
    await client.invalidateQueries(filter);
  }

  function openEditor(initial?: RepositorySpec) {
    setError(undefined);
    setEditor({ initial });
  }

  async function sync(id: string) {
    if (busy) return;
    setBusy(true); setError(undefined);
    try {
      const result = await api<RepositoryView>(`/api/repositories/${encodeURIComponent(id)}/sync`, { method: "POST" });
      await refreshRepositories(result);
    } catch (reason) {
      setError(apiErrorMessage(reason));
    } finally { setBusy(false); }
  }

  async function remove(id: string) {
    if (busy || repositoriesManaged) return;
    setBusy(true); setError(undefined);
    try {
      await api(`/api/repositories/${encodeURIComponent(id)}`, { method: "DELETE" });
      setPendingDelete(undefined);
      try {
        await onRepositoryRemoved?.(id);
      } finally {
        await refreshRepositories();
      }
    } catch (reason) {
      setError(apiErrorMessage(reason));
      setPendingDelete(undefined);
    } finally { setBusy(false); }
  }

  return <>
    {error && <InlineNotice className="mb-4" tone="danger">{error}</InlineNotice>}
    <PageIntro id="repository-settings" className="mb-4" eyebrow="源码部署 · Git 仓库" title="仓库列表" actions={<>
      <Button onClick={() => void catalog.refetch()} disabled={busy || catalog.isFetching}><RefreshCw aria-hidden="true" size={15} />刷新</Button>
      {!repositoriesManaged && <Button variant="primary" onClick={() => openEditor()} disabled={busy}><Plus aria-hidden="true" size={15} />新增仓库</Button>}
    </>} />
    {repositoriesManaged && <InlineNotice tone="info">仓库定义由配置文件管理。修改文件并重启 Manager 后生效；这里仍可手动同步。</InlineNotice>}
    {editor && !repositoriesManaged && <RepositoryEditor api={api} initial={editor.initial} entries={entries}
      catalogReady={catalog.isSuccess} onClose={() => setEditor(undefined)} onConflict={() => { void catalog.refetch(); }}
      onSaved={async (updated) => { await refreshRepositories(updated); setEditor(undefined); }} />}
    {loadError && entries.length > 0 && <InlineNotice className="mb-4" tone="danger">刷新仓库失败：{loadError}</InlineNotice>}
    {entries.length === 0 ? catalog.isFetching ? <p className="inline-note">正在加载仓库…</p>
      : loadError ? <EmptyState icon={GitBranch} title="仓库加载失败" text={loadError} action={<Button onClick={() => void catalog.refetch()}>重试加载</Button>} />
      : <EmptyState icon={GitBranch} title={repositoriesManaged ? "配置文件中暂无仓库" : "还没有注册的仓库"} text={repositoriesManaged ? "在仓库配置文件中添加仓库并重启 Manager。" : "注册 Git 仓库后，可在这里查看连接与同步状态。"} />
      : <section className="flex flex-col gap-3">
        {entries.map(({ spec, checkout }) => (
          <EntityCard key={spec.id} className={editor?.initial?.id === spec.id ? "border-border-strong" : undefined}
            eyebrow={spec.auth === "ssh-key" ? "SSH Key" : "HTTPS Token"} title={spec.displayName ?? spec.id}
            description={<span className="mono">{spec.url} · 分支 {spec.ref}</span>}
            actions={<>
              {!repositoriesManaged && <Button onClick={() => openEditor(spec)} disabled={busy}>{editor?.initial?.id === spec.id ? "编辑中" : "编辑"}</Button>}
              <Button onClick={() => void sync(spec.id)} disabled={busy || !spec.enabled}>同步</Button>
              {!repositoriesManaged && <Button tone="danger" onClick={() => setPendingDelete(spec.id)} disabled={busy}>删除</Button>}
            </>}
            meta={<>
              <span className="mono">{spec.auth === "ssh-key" ? "本仓库专属密钥（无则用平台密钥）" : spec.secretRef ?? "无 Secret"}</span>
              {spec.mcpSelection?.mcpIds.length
                ? <span className="inline-flex flex-wrap items-baseline gap-1">MCP 目录{spec.mcpSelection.mcpIds.map((id) => <code key={id} className="rounded bg-surface-subtle px-1">{id}</code>)}</span>
                : <span>全量检出</span>}
              <span>{spec.content === "skill" ? "Skills" : spec.content === "both" ? "MCP 与 Skills" : "MCP"} · {checkout?.skills?.length ?? 0} 个 Skill</span>
              <span>{spec.enabled ? "启用同步" : "已停用"}</span>
              {checkout?.error && <InlineNotice className="w-full" tone="warning">检出失败：{checkout.error}</InlineNotice>}
            </>}
          />
        ))}
      </section>}
    <ConfirmDialog open={Boolean(pendingDelete)} title="删除源码仓库" description={`删除仓库 ${pendingDelete ?? ""} 的配置前，请确认不再需要同步该来源。`} confirmLabel="删除仓库"
      busy={busy} onClose={() => setPendingDelete(undefined)} onConfirm={() => { if (pendingDelete) void remove(pendingDelete); }} />
  </>;
}
