import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ApiError, apiErrorMessage } from "../../api";
import { useManagementScope } from "../../app/management-queries";
import { repositoryListQuery } from "../repositories/repository-queries";
import { GitBranch, Plus, RefreshCw } from "lucide-react";
import { SelectControl } from "../../components/select-control";
import { ToggleField } from "../../components/toggle-field";
import { FormDialog } from "../../components/form-dialog";
import { ConfirmDialog } from "../../components/confirm-dialog";
import { EntityCard } from "../../components/entity-card";
import { Button } from "../../components/button";
import { EmptyState } from "../../components/empty-state";
import { TextField } from "../../components/form-fields";
import { InlineNotice } from "../../components/inline-notice";
import { PageIntro } from "../../components/page-intro";
import { RepositoryDeployKeyPanel } from "./repository-deploy-key";
import { REPOSITORY_ID_PATTERN, useRepositoryKeys } from "./repository-keys";
import type { ApiClient, RepositorySpec } from "../../model";

const emptySpec = (): RepositorySpec => ({
  id: "", url: "", auth: "ssh-key", ref: "main", enabled: true,
});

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
  const { isFetching: loading, refetch: loadRepos } = catalog;
  const [draft, setDraft] = useState<RepositorySpec>(emptySpec());
  const [mcpIdsInput, setMcpIdsInput] = useState("");
  const [editingId, setEditingId] = useState<string>();
  const [repositoryEditorOpen, setRepositoryEditorOpen] = useState(false);
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [pendingDelete, setPendingDelete] = useState<string>();
  const repoId = draft.id.trim();
  const idInUse = !editingId && entries.some((entry) => entry.spec.id === repoId);
  const showRepoKeys = draft.auth === "ssh-key" && !idInUse && (Boolean(editingId) || catalog.isSuccess);

  const {
    repoKey, repoKeyBusy, repoKeyError, repoKeyNotice, repoKeyCopied,
    platformKey, platformKeyBusy, platformKeyError, platformCopied,
    clearRepoKey, generateRepoKey, copyRepoKey, copyPlatformKey,
  } = useRepositoryKeys(api, repoId, showRepoKeys, Boolean(editingId), repositoryEditorOpen);

  const refreshRepositories = async () => {
    const filter = { queryKey: query.queryKey };
    await client.cancelQueries(filter);
    await client.invalidateQueries(filter);
  };

  const startEdit = (spec: RepositorySpec) => {
    setError(undefined);
    setDraft({ ...spec });
    setMcpIdsInput(spec.mcpSelection?.mcpIds.join(", ") ?? "");
    setEditingId(spec.id);
    setRepositoryEditorOpen(true);
  };

  const reset = () => {
    setDraft(emptySpec());
    setEditingId(undefined);
    clearRepoKey();
    setRepositoryEditorOpen(false);
  };

  const startCreate = () => {
    setError(undefined);
    setDraft(emptySpec());
    setMcpIdsInput("");
    setEditingId(undefined);
    clearRepoKey();
    setRepositoryEditorOpen(true);
  };

  const setField = (patch: Partial<RepositorySpec>) => setDraft((current) => ({ ...current, ...patch }));

  const save = async () => {
    if (busy || repositoriesManaged || idInUse) return;
    if (!draft.id.trim() || !draft.url.trim()) {
      setError("请填写仓库 id 与 Git URL。");
      return;
    }
    if (!REPOSITORY_ID_PATTERN.test(draft.id.trim())) { setError("仓库 ID 以字母/数字开头，只能包含字母、数字、-、_。"); return; }
    // secretRef is optional for ssh-key: the platform falls back to its
    // auto-generated deploy key when left empty.
    setBusy(true); setError(undefined);
    try {
      const mcpIds = [...new Set(mcpIdsInput.split(/[\s,]+/).filter(Boolean))];
      await api(`/api/repositories/${encodeURIComponent(repoId)}`, {
        method: "PUT", body: JSON.stringify({ ...draft, id: repoId, url: draft.url.trim(), mcpSelection: mcpIds.length ? { mcpIds } : undefined }),
        ...(!editingId ? { headers: { "If-None-Match": "*" } } : {}),
      });
      reset();
      await refreshRepositories();
    } catch (reason) {
      if (!editingId && reason instanceof ApiError && reason.status === 412) {
        setError(`仓库 ID ${repoId} 已被占用。请更换 ID，或返回列表编辑已有仓库。`);
        void loadRepos();
      } else {
        setError(apiErrorMessage(reason));
      }
    } finally { setBusy(false); }
  };

  const sync = async (id: string) => {
    if (busy) return;
    setBusy(true); setError(undefined);
    try {
      await api(`/api/repositories/${encodeURIComponent(id)}/sync`, { method: "POST" });
      await refreshRepositories();
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    } finally { setBusy(false); }
  };

  const remove = async (id: string) => {
    if (busy || repositoriesManaged) return;
    setBusy(true); setError(undefined);
    try {
      await api(`/api/repositories/${encodeURIComponent(id)}`, { method: "DELETE" });
      await onRepositoryRemoved?.(id);
      if (editingId === id) reset();
      setPendingDelete(undefined);
      await refreshRepositories();
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    } finally { setBusy(false); }
  };

  return <>
    {error && !repositoryEditorOpen && <InlineNotice className="mb-4" tone="danger">{error}</InlineNotice>}
    <PageIntro id="repository-settings" className="mb-4" eyebrow="源码部署 · Git 仓库" title="仓库列表" actions={<><Button onClick={() => void loadRepos()} disabled={busy || loading}><RefreshCw aria-hidden="true" size={15} />刷新</Button>{!repositoriesManaged && <Button variant="primary" onClick={startCreate} disabled={busy}><Plus aria-hidden="true" size={15} />新增仓库</Button>}</>} />
    {repositoriesManaged && <InlineNotice tone="info">仓库定义由配置文件管理。修改文件并重启 Manager 后生效；这里仍可手动同步。</InlineNotice>}

    <FormDialog open={repositoryEditorOpen} onClose={() => { if (!busy) reset(); }} icon={GitBranch} title={editingId ? `编辑仓库 ${editingId}` : "新增源码仓库"} description="配置代码来源、访问凭据和自动同步。" closeLabel="关闭仓库配置" panelClassName="max-w-[760px]" footer={<><Button type="button" onClick={reset} disabled={busy}>取消</Button><Button type="button" variant="primary" onClick={() => void save()} disabled={busy || idInUse}>{busy ? "处理中…" : editingId ? "保存更新" : "注册仓库"}</Button></>}>
          <form onSubmit={(event) => { event.preventDefault(); void save(); }}><fieldset disabled={busy} className="grid min-w-0 grid-cols-2 items-start gap-4 border-0 p-0 max-sm:grid-cols-1">
            {error && !idInUse && <InlineNotice className="col-span-full max-sm:col-span-1" tone="danger">{error}</InlineNotice>}
            {idInUse && <InlineNotice className="col-span-full" tone="danger">仓库 ID {repoId} 已被占用，请更换 ID 或返回列表编辑已有仓库。</InlineNotice>}
            <TextField label="仓库 ID" indicator="必填" value={draft.id} placeholder="my-mcps" onChange={(event) => { setError(undefined); setField({ id: event.target.value }); }} disabled={Boolean(editingId)} />
            <TextField label="分支或标签" value={draft.ref} placeholder="main" onChange={(event) => setField({ ref: event.target.value })} />
            <TextField className="col-span-full max-sm:col-span-1" label="Git URL" indicator="必填" value={draft.url} placeholder="git@gitee.com:org/mcps.git 或 https://…" onChange={(event) => setField({ url: event.target.value })} />
            <div className="col-span-full mt-1 flex items-center gap-3 text-xs text-muted after:h-px after:flex-1 after:bg-border-subtle"><span>访问凭据</span></div>
            <div className="form-field"><span className="form-field__label">认证方式</span><SelectControl value={draft.auth} options={[{ value: "ssh-key", label: "SSH Key" }, { value: "https-token", label: "HTTPS Token" }]} onChange={(auth) => setField({ auth })} ariaLabel="仓库认证方式" /></div>
            {draft.auth === "https-token" && <TextField label="用户名" indicator="可选" value={draft.username ?? ""} placeholder="Git 用户名" onChange={(event) => setField({ username: event.target.value || undefined })} />}

            {/* The deploy key lives in this form, not on a settings page: a Git
                host binds one deploy key to one repository. */}
            {showRepoKeys && <RepositoryDeployKeyPanel
              repoId={draft.id.trim()}
              idValid={REPOSITORY_ID_PATTERN.test(draft.id.trim())}
              deployKey={repoKey}
              busy={repoKeyBusy}
              copied={repoKeyCopied}
              notice={repoKeyNotice}
              error={repoKeyError}
              onGenerate={() => void generateRepoKey(false)}
              onRegenerate={editingId ? () => void generateRepoKey(true) : undefined}
              onCopy={() => void copyRepoKey()}
              platformKey={platformKey}
              platformKeyBusy={platformKeyBusy}
              platformKeyError={platformKeyError}
              platformCopied={platformCopied}
              onCopyPlatformKey={() => void copyPlatformKey()}
            />}

            {/* ssh-key stores no secret reference: it pulls with the repository's own
                deploy key or the platform key, and the server ignores secretRef for
                this mode. https-token still needs one for its token. */}
            {draft.auth === "https-token" && <TextField className="col-span-full max-sm:col-span-1" label="Secret 引用" indicator="可选" value={draft.secretRef ?? ""} placeholder="env:GIT_TOKEN 或 Docker Secret 名称" onChange={(event) => setField({ secretRef: event.target.value || undefined })} hint="仅保存 Secret 引用，不在页面中保存 Token 明文。" />}
            <TextField className="col-span-full max-sm:col-span-1" label="仅检出的 MCP" indicator="可选" hint="填写仓库顶层 MCP 目录名，以逗号或空格分隔。留空则检出并扫描整个仓库。"
                value={mcpIdsInput}
                placeholder="例如：weather-mcp, order-mcp"
                onChange={(event) => setMcpIdsInput(event.target.value)}
              />
            <div className="col-span-full rounded-ui border border-border-subtle bg-surface-subtle p-3"><ToggleField checked={draft.enabled} onChange={(enabled) => setField({ enabled })} label="启用自动同步" /></div>
          </fieldset></form>
    </FormDialog>

    {loadError && entries.length > 0 && <InlineNotice className="mb-4" tone="danger">刷新仓库失败：{loadError}</InlineNotice>}
    {entries.length === 0 ? loading ? <p className="inline-note">正在加载仓库…</p> : loadError ? <EmptyState icon={GitBranch} title="仓库加载失败" text={loadError} action={<Button onClick={() => void loadRepos()}>重试加载</Button>} /> : <EmptyState icon={GitBranch} title={repositoriesManaged ? "配置文件中暂无仓库" : "还没有注册的仓库"} text={repositoriesManaged ? "在仓库配置文件中添加仓库并重启 Manager。" : "注册 Git 仓库后，可在这里查看连接与同步状态。"} /> : <section className="flex flex-col gap-3">
      {entries.map(({ spec }) => (
        <EntityCard key={spec.id} className={editingId === spec.id ? "border-border-strong" : undefined}
          eyebrow={spec.auth === "ssh-key" ? "SSH Key" : "HTTPS Token"}
          title={spec.displayName ?? spec.id}
          description={<span className="mono">{spec.url} · 分支 {spec.ref}</span>}
          actions={<>
              {!repositoriesManaged && <Button onClick={() => startEdit(spec)} disabled={busy}>{editingId === spec.id ? "编辑中" : "编辑"}</Button>}
              <Button onClick={() => void sync(spec.id)} disabled={busy || !spec.enabled}>同步</Button>
              {!repositoriesManaged && <Button tone="danger" onClick={() => setPendingDelete(spec.id)} disabled={busy}>删除</Button>}
            </>}
          meta={<>
            {/* ssh-key never reports a secretRef: the server ignores it for this mode,
                so a value left over from before must not be shown as the credential. */}
            <span className="mono">{spec.auth === "ssh-key" ? "本仓库专属密钥（无则用平台密钥）" : spec.secretRef ?? "无 Secret"}</span>
            <span className="mono">{spec.mcpSelection?.mcpIds.length ? `仅检出：${spec.mcpSelection.mcpIds.join(", ")}` : "全量检出"}</span>
            <span>{spec.enabled ? "启用同步" : "已停用"}</span>
          </>}
        />
      ))}
    </section>}
    <ConfirmDialog open={Boolean(pendingDelete)} title="删除源码仓库" description={`删除仓库 ${pendingDelete ?? ""} 的配置前，请确认不再需要同步该来源。`} confirmLabel="删除仓库" busy={busy} onClose={() => setPendingDelete(undefined)} onConfirm={() => { if (pendingDelete) void remove(pendingDelete); }} />
  </>;
}
