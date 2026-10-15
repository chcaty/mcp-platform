import { lazy, Suspense, useCallback, useEffect, useState } from "react";
import { Tab, TabGroup, TabList, TabPanel, TabPanels } from "@headlessui/react";
import { ArrowRight, Cloud, FolderCog, GitBranch, Plus, RefreshCw, UsersRound } from "lucide-react";
import { useApi } from "../../api";
import { primaryTabClass, primaryTabListClass, SelectControl, ToggleField } from "../../components/common";
import { FormDialog } from "../../components/form-dialog";
import { EntityCard } from "../../components/entity-card";
import { EmptyState } from "../../components/empty-state";
import { TextField } from "../../components/form-fields";
import { InlineNotice } from "../../components/inline-notice";
import { PageIntro } from "../../components/page-intro";
import { RepositoryDeployKeyPanel } from "./repository-deploy-key";
import { RuntimeStatusStrip } from "./runtime-status-strip";
import { ExternalServersPanel } from "../external-servers";
import type { PlatformMode, RepositorySpec, RepositoryView } from "../../model";
import { useInfrastructureStatus } from "./infrastructure-status";
import { REPOSITORY_ID_PATTERN, useRepositoryKeys } from "./repository-keys";

const AccountsView = lazy(() => import("../accounts").then((module) => ({ default: module.AccountsView })));

const emptySpec = (): RepositorySpec => ({
  id: "", url: "", auth: "ssh-key", ref: "main", enabled: true,
});

export function SettingsView({ platformMode, initialTab = "services", onOpenServices, onExternalServersChanged, onRepositoriesChanged }: {
  platformMode?: PlatformMode;
  initialTab?: "services" | "repositories" | "accounts";
  onOpenServices: () => void;
  /**
   * Refresh the console's service overview after an external service is saved or
   * deleted here — the management list is inline on this page now, so the
   * settings page owns those writes.
   */
  onExternalServersChanged: () => void | Promise<void>;
  /**
   * Refresh the console-wide repository list after a repository is registered,
   * synced or deleted here. That list is owned by main.tsx, which renders it on
   * the 仓库页 and filters it for the sidebar, so without this callback a newly
   * added repository only shows up after a full page reload.
   */
  onRepositoriesChanged: () => void | Promise<void>;
}) {
  const api = useApi();
  const [entries, setEntries] = useState<RepositoryView[]>([]);
  const [draft, setDraft] = useState<RepositorySpec>(emptySpec());
  const [editingId, setEditingId] = useState<string>();
  const [repositoryEditorOpen, setRepositoryEditorOpen] = useState(false);
  const [activeTab, setActiveTab] = useState(initialTab);

  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const repositoryEnabled = platformMode?.capabilities.repositories === true;
  const repositoriesManaged = platformMode?.repositoriesManaged === true;
  const localSupervisorEnabled = platformMode?.capabilities.localSupervisor === true;
  const runtimeInfrastructureEnabled = platformMode?.capabilities.runtimeInfrastructure === true;
  const { infra, infraBusy, infraError, loadInfra } = useInfrastructureStatus(api, runtimeInfrastructureEnabled);

  useEffect(() => setActiveTab(initialTab), [initialTab]);
  const {
    repoKey, repoKeyBusy, repoKeyError, repoKeyNotice, repoKeyCopied,
    platformKey, platformKeyBusy, platformKeyError, platformCopied,
    clearRepoKey, generateRepoKey, copyRepoKey, copyPlatformKey,
  } = useRepositoryKeys(api, draft.id.trim(), draft.auth === "ssh-key",
    entries.some((entry) => entry.spec.id === draft.id.trim()), repositoryEditorOpen);

  const loadRepos = useCallback(async () => {
    try {
      setEntries(await api<RepositoryView[]>("/api/repositories"));
      setError(undefined);
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    }
  }, [api]);

  // Refresh both copies of the list after a write: this page renders its own
  // entries, while the sidebar and the 仓库页 render the one main.tsx owns.
  const refreshRepositories = async () => {
    await loadRepos();
    await onRepositoriesChanged();
  };

  useEffect(() => {
    if (!repositoryEnabled) return;
    void loadRepos();
  }, [repositoryEnabled, loadRepos]);

  const startEdit = (spec: RepositorySpec) => {
    setError(undefined);
    setDraft({ ...spec });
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
    setEditingId(undefined);
    clearRepoKey();
    setRepositoryEditorOpen(true);
  };

  const setField = (patch: Partial<RepositorySpec>) => setDraft((current) => ({ ...current, ...patch }));

  const save = async () => {
    if (!draft.id.trim() || !draft.url.trim()) {
      setError("请填写仓库 id 与 Git URL。");
      return;
    }
    // secretRef is optional for ssh-key: the platform falls back to its
    // auto-generated deploy key when left empty.
    setBusy(true); setError(undefined);
    try {
      await api(`/api/repositories/${encodeURIComponent(draft.id.trim())}`, {
        method: "PUT", body: JSON.stringify({ ...draft, id: draft.id.trim() }),
      });
      reset();
      await refreshRepositories();
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    } finally { setBusy(false); }
  };

  const sync = async (id: string) => {
    setBusy(true); setError(undefined);
    try {
      await api(`/api/repositories/${encodeURIComponent(id)}/sync`, { method: "POST" });
      await refreshRepositories();
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    } finally { setBusy(false); }
  };

  const remove = async (id: string) => {
    setBusy(true); setError(undefined);
    try {
      await api(`/api/repositories/${encodeURIComponent(id)}`, { method: "DELETE" });
      if (editingId === id) reset();
      await refreshRepositories();
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    } finally { setBusy(false); }
  };

  return <div className="flex min-h-0 w-full flex-1 flex-col">
    {error && !repositoryEditorOpen && <InlineNotice className="mb-4" tone="danger">{error}</InlineNotice>}
    {!platformMode && <div className="flex min-w-0 items-center gap-2 rounded-card border border-border bg-surface p-6 text-copy shadow-card"><RefreshCw size={17} className="spin" /><span>正在识别平台部署模式…</span></div>}

    {platformMode && <>
    {/* Runtime status is pinned above the tabs: it is platform-wide health, not a
        settings category, and hiding it behind a tab also hid the failures it
        exists to surface. */}
    {runtimeInfrastructureEnabled && <RuntimeStatusStrip
      infra={infra}
      busy={infraBusy}
      error={infraError}
      onRefresh={() => void loadInfra(true)}
    />}
    <TabGroup className="flex min-h-0 flex-1 flex-col" selectedIndex={activeTab === "services" ? 0 : activeTab === "repositories" && repositoryEnabled ? 1 : repositoryEnabled ? 2 : 1} onChange={(index) => setActiveTab(index === 0 ? "services" : repositoryEnabled && index === 1 ? "repositories" : "accounts")}>
      <div className="mb-4 flex flex-none items-center gap-3 max-sm:items-stretch">
        <TabList className={`min-w-0 flex-1 ${primaryTabListClass}`} aria-label="平台设置分类">
          <Tab className={primaryTabClass}><Cloud size={15} />服务接入</Tab>
          {repositoryEnabled && <Tab className={primaryTabClass}><GitBranch size={15} />Git 仓库</Tab>}
          <Tab className={primaryTabClass}><UsersRound size={15} />账号与权限</Tab>
        </TabList>
        <span className="inline-flex min-h-9 flex-none items-center self-center rounded-control border border-border bg-surface px-3 text-xs font-medium text-accent shadow-sm max-sm:hidden">{platformMode.mode === "git" ? "镜像部署模式" : "本地托管模式"}</span>
      </div>
      <TabPanels className="min-h-0 flex-1">
      <TabPanel className="h-full overflow-auto pb-1 outline-none">
      <ExternalServersPanel
        api={api}
        onChanged={onExternalServersChanged}
        eyebrow={<span className="flex items-center gap-2">服务接入{localSupervisorEnabled && <span className="rounded-full border border-accent/20 bg-accent-soft px-2 py-0.5 font-sans text-[11px] font-medium text-accent">本地托管模式</span>}</span>}
        leading={localSupervisorEnabled ? <div className="mb-3 flex min-w-0 items-center gap-3 rounded-card border border-border bg-surface px-5 py-4 shadow-card max-sm:flex-wrap">
          <span className="grid size-9 flex-none place-items-center rounded-ui border border-border bg-surface-subtle text-copy"><FolderCog aria-hidden="true" size={17} /></span>
          <div className="min-w-0 flex-1"><strong className="text-sm font-semibold">本地源码</strong><p className="mt-0.5 text-xs leading-5 text-copy">平台从本机目录扫描得到的服务。</p></div>
          <button className="secondary-button max-sm:w-full" onClick={onOpenServices}>查看服务<ArrowRight aria-hidden="true" size={15} /></button>
        </div> : undefined}
      />
    </TabPanel>

    {repositoryEnabled && <>
    <TabPanel className="h-full overflow-auto pb-1 outline-none">

    <PageIntro id="repository-settings" className="mb-4" eyebrow="源码部署 · Git 仓库" title="仓库列表" actions={repositoriesManaged ? undefined : <button className="primary-button" onClick={startCreate}><Plus aria-hidden="true" size={15} />新增仓库</button>} />
    {repositoriesManaged && <InlineNotice tone="info">仓库定义由配置文件管理。修改文件并重启 Manager 后生效；这里仍可手动同步。</InlineNotice>}

    <FormDialog open={repositoryEditorOpen} onClose={() => { if (!busy) reset(); }} icon={GitBranch} title={editingId ? `编辑仓库 ${editingId}` : "新增源码仓库"} description="配置代码来源、访问凭据和自动同步。" closeLabel="关闭仓库配置" panelClassName="max-w-[760px]" footer={<><button type="button" className="secondary-button" onClick={reset} disabled={busy}>取消</button><button type="button" className="primary-button" onClick={() => void save()} disabled={busy}>{busy ? "处理中…" : editingId ? "保存更新" : "注册仓库"}</button></>}>
          <form className="grid grid-cols-2 items-start gap-4 max-sm:grid-cols-1" onSubmit={(event) => { event.preventDefault(); void save(); }}>
            {error && <InlineNotice className="col-span-full max-sm:col-span-1" tone="danger">{error}</InlineNotice>}
            <TextField label="仓库 ID" indicator="必填" value={draft.id} placeholder="my-mcps" onChange={(event) => setField({ id: event.target.value })} disabled={Boolean(editingId)} />
            <TextField label="分支或标签" value={draft.ref} placeholder="main" onChange={(event) => setField({ ref: event.target.value })} />
            <TextField className="col-span-full max-sm:col-span-1" label="Git URL" indicator="必填" value={draft.url} placeholder="git@gitee.com:org/mcps.git 或 https://…" onChange={(event) => setField({ url: event.target.value })} />
            <div className="col-span-full mt-1 flex items-center gap-3 text-xs text-muted after:h-px after:flex-1 after:bg-border-subtle"><span>访问凭据</span></div>
            <div className="form-field"><span className="form-field__label">认证方式</span><SelectControl value={draft.auth} options={[{ value: "ssh-key", label: "SSH Key" }, { value: "https-token", label: "HTTPS Token" }]} onChange={(auth) => setField({ auth })} ariaLabel="仓库认证方式" /></div>
            {draft.auth === "https-token" && <TextField label="用户名" indicator="可选" value={draft.username ?? ""} placeholder="Git 用户名" onChange={(event) => setField({ username: event.target.value || undefined })} />}

            {/* The deploy key lives in this form, not on a settings page: a Git
                host binds one deploy key to one repository. */}
            {draft.auth === "ssh-key" && <RepositoryDeployKeyPanel
              repoId={draft.id.trim()}
              idValid={REPOSITORY_ID_PATTERN.test(draft.id.trim())}
              deployKey={repoKey}
              busy={repoKeyBusy}
              copied={repoKeyCopied}
              notice={repoKeyNotice}
              error={repoKeyError}
              onGenerate={(regenerate) => void generateRepoKey(regenerate)}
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
                value={draft.mcpSelection?.mcpIds.join(", ") ?? ""}
                placeholder="例如：weather-mcp, order-mcp"
                onChange={(event) => {
                  const mcpIds = Array.from(new Set(event.target.value.split(/[\s,]+/).map((id) => id.trim()).filter(Boolean)));
                  setField({ mcpSelection: mcpIds.length > 0 ? { mcpIds } : undefined });
                }}
              />
            <div className="col-span-full rounded-ui border border-border-subtle bg-surface-subtle p-3"><ToggleField checked={draft.enabled} onChange={(enabled) => setField({ enabled })} label="启用自动同步" /></div>
          </form>
    </FormDialog>

    {entries.length === 0 ? <EmptyState icon={GitBranch} title={repositoriesManaged ? "配置文件中暂无仓库" : "还没有注册的仓库"} text={repositoriesManaged ? "在仓库配置文件中添加仓库并重启 Manager。" : "注册 Git 仓库后，可在这里查看连接与同步状态。"} /> : <section className="flex flex-col gap-3">
      {entries.map(({ spec }) => (
        <EntityCard key={spec.id} className={editingId === spec.id ? "border-border-strong" : undefined}
          eyebrow={spec.auth === "ssh-key" ? "SSH Key" : "HTTPS Token"}
          title={spec.displayName ?? spec.id}
          description={<span className="mono">{spec.url} · 分支 {spec.ref}</span>}
          actions={<>
              {!repositoriesManaged && <button className="secondary-button" onClick={() => startEdit(spec)} disabled={busy}>{editingId === spec.id ? "编辑中" : "编辑"}</button>}
              <button className="secondary-button" onClick={() => void sync(spec.id)} disabled={busy || !spec.enabled}>同步</button>
              {!repositoriesManaged && <button className="secondary-button danger" onClick={() => void remove(spec.id)} disabled={busy}>删除</button>}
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
    </TabPanel></>}
    <TabPanel className="h-full overflow-auto pb-1 outline-none">
      <Suspense fallback={<div className="grid min-h-52 place-items-center rounded-card border border-border bg-surface text-sm text-muted">正在加载账号管理…</div>}>
        <AccountsView api={api} />
      </Suspense>
    </TabPanel>
    </TabPanels>
    </TabGroup>
    </>}
  </div>;
}
