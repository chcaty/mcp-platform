import { useCallback, useEffect, useState } from "react";
import { Tab, TabGroup, TabList, TabPanel, TabPanels } from "@headlessui/react";
import { ArrowRight, Cloud, FolderCog, GitBranch, Plus, RefreshCw } from "lucide-react";
import { useApi } from "../../api";
import { copyText, cx, primaryTabClass, primaryTabListClass, SelectControl, ToggleField } from "../../components/common";
import { FormDialog } from "../../components/form-dialog";
import { InlineNotice } from "../../components/inline-notice";
import { PageIntro } from "../../components/page-intro";
import { RepositoryDeployKeyPanel } from "../../components/repository-deploy-key";
import { RuntimeStatusStrip } from "../../components/runtime-status-strip";
import { ExternalServersPanel } from "../external-servers";
import type { InfraStatus, PlatformMode, RepositorySshKeyResult, RepositorySpec, RepositoryView, SshPublicKeyResult } from "../../model";

const emptySpec = (): RepositorySpec => ({
  id: "", url: "", auth: "ssh-key", ref: "main", enabled: true,
});
/** Repository ids double as directory names; mirrors the server-side validation. */
const REPOSITORY_ID_PATTERN = /^[a-zA-Z0-9][a-zA-Z0-9_-]*$/;

export function SettingsView({ platformMode, onOpenServices, onExternalServersChanged, onRepositoriesChanged }: {
  platformMode?: PlatformMode;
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

  // Deploy key of the repository currently in the form. A Git host scopes a
  // deploy key to one repository (Gitea rejects reusing one), so the key pair is
  // generated per repository and belongs to this form rather than a settings page.
  const [repoKey, setRepoKey] = useState<RepositorySshKeyResult>();
  const [repoKeyBusy, setRepoKeyBusy] = useState(false);
  const [repoKeyError, setRepoKeyError] = useState<string>();
  const [repoKeyNotice, setRepoKeyNotice] = useState<string>();
  const [repoKeyCopied, setRepoKeyCopied] = useState(false);

  // Public half of the platform-wide fallback key. Without it an operator who
  // does not generate a per-repository key has nothing to paste into the Git
  // host, because removing the SSH 公钥 tab removed the only page that showed it.
  const [platformKey, setPlatformKey] = useState<SshPublicKeyResult>();
  const [platformKeyBusy, setPlatformKeyBusy] = useState(false);
  const [platformKeyError, setPlatformKeyError] = useState<string>();
  const [platformCopied, setPlatformCopied] = useState(false);

  const [infra, setInfra] = useState<InfraStatus>();
  const [infraBusy, setInfraBusy] = useState(false);
  const [infraError, setInfraError] = useState<string>();

  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const repositoryEnabled = platformMode?.capabilities.repositories === true;
  const repositoriesManaged = platformMode?.repositoriesManaged === true;
  const localSupervisorEnabled = platformMode?.capabilities.localSupervisor === true;
  const runtimeInfrastructureEnabled = platformMode?.capabilities.runtimeInfrastructure === true;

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

  // Load the repository's own key when the form points at one that already has
  // it. Unknown/unregistered ids are left alone so typing an id does not spam
  // the API with 404s; the operator clicks 生成密钥对 instead.
  const loadRepoKey = useCallback(async (repoId: string) => {
    setRepoKeyBusy(true); setRepoKeyError(undefined); setRepoKeyNotice(undefined); setRepoKeyCopied(false);
    try {
      setRepoKey(await api<RepositorySshKeyResult>(`/api/repositories/${encodeURIComponent(repoId)}/ssh-key`));
    } catch {
      // 404 means "this repository has no dedicated key yet" — not an error.
      setRepoKey(undefined);
    } finally { setRepoKeyBusy(false); }
  }, [api]);

  /**
   * Read the platform-wide fallback key. It is the credential an ssh-key
   * repository without a key of its own is pulled with, so its public half must
   * be reachable from the repository form (the SSH 公钥 page used to show it).
   */
  const loadPlatformKey = useCallback(async () => {
    setPlatformKeyBusy(true); setPlatformKeyError(undefined); setPlatformCopied(false);
    try {
      setPlatformKey(await api<SshPublicKeyResult>("/api/settings/ssh-public-key", { method: "GET" }));
    } catch (reason) {
      setPlatformKey(undefined);
      setPlatformKeyError(reason instanceof Error ? reason.message : String(reason));
    } finally { setPlatformKeyBusy(false); }
  }, [api]);

  useEffect(() => {
    if (!repositoryEnabled) return;
    void loadRepos();
  }, [repositoryEnabled, loadRepos]);

  useEffect(() => {
    const id = draft.id.trim();
    if (draft.auth !== "ssh-key" || !entries.some((entry) => entry.spec.id === id)) return;
    void loadRepoKey(id);
  }, [draft.id, draft.auth, entries, loadRepoKey]);

  // Fetch the fallback key as soon as an ssh-key repository is open without a
  // key of its own: that is exactly when the operator has to copy it.
  useEffect(() => {
    if (!repositoryEditorOpen || draft.auth !== "ssh-key" || repoKey) return;
    void loadPlatformKey();
  }, [repositoryEditorOpen, draft.auth, repoKey, loadPlatformKey]);

  // Gateway / BuildKit runtime status: refreshed while the page is visible, so
  // a multi-node gateway shows per-node health without a manual reload.
  const loadInfra = useCallback(async (manual = false) => {
    if (manual) setInfraBusy(true);
    try {
      setInfra(await api<InfraStatus>("/api/settings/infra-status"));
      setInfraError(undefined);
    } catch (reason) {
      setInfraError(reason instanceof Error ? reason.message : String(reason));
    } finally {
      if (manual) setInfraBusy(false);
    }
  }, [api]);

  useEffect(() => {
    if (!runtimeInfrastructureEnabled) return;
    void loadInfra();
    const timer = setInterval(() => void loadInfra(), 5_000);
    return () => clearInterval(timer);
  }, [runtimeInfrastructureEnabled, loadInfra]);

  /**
   * Generate (or rotate) the repository's own deploy key. Generating before the
   * repository is saved is allowed, so the public key can be configured on the
   * Git host first.
   */
  const generateRepoKey = async (regenerate: boolean) => {
    const id = draft.id.trim();
    if (!REPOSITORY_ID_PATTERN.test(id)) { setRepoKeyError("请先填写合法的仓库 ID（字母/数字开头，可含 - 和 _）。"); return; }
    setRepoKeyBusy(true); setRepoKeyError(undefined); setRepoKeyCopied(false);
    try {
      const key = await api<RepositorySshKeyResult>(`/api/repositories/${encodeURIComponent(id)}/ssh-key`, {
        method: "POST", body: JSON.stringify({ regenerate }),
      });
      setRepoKey(key);
      setRepoKeyNotice(regenerate
        ? "已生成新的密钥对：Git 服务上该仓库的旧公钥已失效，请粘贴下面的新公钥。"
        : key.created === false ? "该仓库已有专属密钥，已直接复用；如需更换请点“重新生成”。" : undefined);
    } catch (reason) {
      setRepoKeyError(reason instanceof Error ? reason.message : String(reason));
    } finally { setRepoKeyBusy(false); }
  };

  const copyRepoKey = async () => {
    if (!repoKey?.publicKey) return;
    if (await copyText(repoKey.publicKey)) {
      setRepoKeyCopied(true);
      setTimeout(() => setRepoKeyCopied(false), 1500);
    } else {
      setRepoKeyError("浏览器不允许自动复制，请手动选中公钥文本复制。");
    }
  };

  const copyPlatformKey = async () => {
    if (!platformKey?.publicKey) return;
    if (await copyText(platformKey.publicKey)) {
      setPlatformCopied(true);
      setTimeout(() => setPlatformCopied(false), 1500);
    } else {
      setPlatformKeyError("浏览器不允许自动复制，请手动选中公钥文本复制。");
    }
  };

  const startEdit = (spec: RepositorySpec) => {
    setError(undefined);
    setDraft({ ...spec });
    setEditingId(spec.id);
    setRepositoryEditorOpen(true);
  };

  const reset = () => {
    setDraft(emptySpec());
    setEditingId(undefined);
    setRepoKey(undefined);
    setRepoKeyError(undefined);
    setRepoKeyNotice(undefined);
    setRepositoryEditorOpen(false);
  };

  const startCreate = () => {
    setError(undefined);
    setDraft(emptySpec());
    setEditingId(undefined);
    // A fresh form must not inherit the deploy key of the repository that was
    // last edited: the key is per repository, and the load effect only fills it
    // in again once the typed id matches an already registered repository.
    setRepoKey(undefined);
    setRepoKeyError(undefined);
    setRepoKeyNotice(undefined);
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
    <TabGroup className="flex min-h-0 flex-1 flex-col">
      <div className={cx("mb-4 flex flex-none items-center gap-3 max-sm:items-stretch", !repositoryEnabled && "sr-only")}>
        <TabList className={`min-w-0 flex-1 ${primaryTabListClass}`} aria-label="平台设置分类">
          <Tab className={primaryTabClass}><Cloud size={15} />服务接入</Tab>
          {repositoryEnabled && <Tab className={primaryTabClass}><GitBranch size={15} />Git 仓库</Tab>}
        </TabList>
        <span className="inline-flex min-h-9 flex-none items-center self-center rounded-control border border-border bg-surface px-3 text-xs font-medium text-accent shadow-sm max-sm:hidden">镜像部署模式</span>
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

    <PageIntro id="repository-settings" className="mb-4 px-1" eyebrow="源码部署 · Git 仓库" title="仓库列表" actions={repositoriesManaged ? undefined : <button className="primary-button" onClick={startCreate}><Plus aria-hidden="true" size={15} />新增仓库</button>} />
    {repositoriesManaged && <InlineNotice tone="info">仓库定义由配置文件管理。修改文件并重启 Manager 后生效；这里仍可手动同步。</InlineNotice>}

    <FormDialog open={repositoryEditorOpen} onClose={() => { if (!busy) reset(); }} icon={GitBranch} title={editingId ? `编辑仓库 ${editingId}` : "新增源码仓库"} description="配置代码来源、访问凭据和自动同步。" closeLabel="关闭仓库配置" panelClassName="max-w-[760px]" footer={<><button type="button" className="secondary-button" onClick={reset} disabled={busy}>取消</button><button type="button" className="primary-button" onClick={() => void save()} disabled={busy}>{busy ? "处理中…" : editingId ? "保存更新" : "注册仓库"}</button></>}>
          <form className="grid grid-cols-2 items-start gap-4 max-sm:grid-cols-1 [&>label]:flex [&>label]:min-w-0 [&>label]:flex-col [&>label]:gap-1.5 [&>label]:text-xs [&>label]:font-medium [&>label]:text-copy [&>label>span:first-child]:flex [&>label>span:first-child]:items-center [&>label>span:first-child]:gap-2 [&_label_em]:text-xs [&_label_em]:font-normal [&_label_em]:not-italic [&_label_em]:text-muted [&_label_small]:text-xs [&_label_small]:font-normal [&_label_small]:leading-[18px] [&_label_small]:text-muted [&_input]:h-10 [&_input]:w-full [&_input]:rounded-control [&_input]:border [&_input]:border-border [&_input]:bg-surface [&_input]:px-3 [&_input]:text-[13px] [&_input]:text-ink [&_input]:outline-none [&_input:focus]:border-border-strong [&_input:focus]:ring-2 [&_input:focus]:ring-accent/30" onSubmit={(event) => { event.preventDefault(); void save(); }}>
            {error && <InlineNotice className="col-span-full max-sm:col-span-1" tone="danger">{error}</InlineNotice>}
            <label><span>仓库 ID <em>必填</em></span><input value={draft.id} placeholder="my-mcps" onChange={(event) => setField({ id: event.target.value })} disabled={Boolean(editingId)} /></label>
            <label><span>分支或标签</span><input value={draft.ref} placeholder="main" onChange={(event) => setField({ ref: event.target.value })} /></label>
            <label className="col-span-full max-sm:col-span-1"><span>Git URL <em>必填</em></span><input value={draft.url} placeholder="git@gitee.com:org/mcps.git 或 https://…" onChange={(event) => setField({ url: event.target.value })} /></label>
            <div className="col-span-full mt-1 flex items-center gap-3 text-xs text-muted after:h-px after:flex-1 after:bg-border-subtle"><span>访问凭据</span></div>
            <div className="flex min-w-0 flex-col gap-1.5 text-xs font-medium text-copy"><span>认证方式</span><SelectControl value={draft.auth} options={[{ value: "ssh-key", label: "SSH Key" }, { value: "https-token", label: "HTTPS Token" }]} onChange={(auth) => setField({ auth })} ariaLabel="仓库认证方式" /></div>
            {draft.auth === "https-token" && <label>用户名（可选）<input value={draft.username ?? ""} placeholder="Git 用户名" onChange={(event) => setField({ username: event.target.value || undefined })} /></label>}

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
            {draft.auth === "https-token" && <label className="col-span-full max-sm:col-span-1"><span>Secret 引用 <em className="field-optional">可选</em></span><input value={draft.secretRef ?? ""} placeholder="env:GIT_TOKEN 或 Docker Secret 名称" onChange={(event) => setField({ secretRef: event.target.value || undefined })} /><small>仅保存 Secret 引用，不在页面中保存 Token 明文。</small></label>}
            <label className="col-span-full max-sm:col-span-1">
              <span>仅检出的 MCP <em className="field-optional">可选</em></span>
              <input
                value={draft.mcpSelection?.mcpIds.join(", ") ?? ""}
                placeholder="例如：weather-mcp, order-mcp"
                onChange={(event) => {
                  const mcpIds = Array.from(new Set(event.target.value.split(/[\s,]+/).map((id) => id.trim()).filter(Boolean)));
                  setField({ mcpSelection: mcpIds.length > 0 ? { mcpIds } : undefined });
                }}
              />
              <small>填写仓库顶层 MCP 目录名，以逗号或空格分隔。保存后 Git sparse checkout 和目录扫描都只处理这些 MCP；留空则检出并扫描整个仓库。</small>
            </label>
            <div className="col-span-full rounded-ui border border-border-subtle bg-surface-subtle p-3"><ToggleField checked={draft.enabled} onChange={(enabled) => setField({ enabled })} label="启用自动同步" /></div>
          </form>
    </FormDialog>

    {entries.length === 0 ? <div className="flex min-h-72 flex-col items-center justify-center rounded-card border border-dashed border-border bg-surface p-8 text-center"><strong className="text-sm font-medium text-ink">{repositoriesManaged ? "配置文件中暂无仓库" : "还没有注册的仓库"}</strong></div> : <section className="flex flex-col gap-3">
      {entries.map(({ spec }) => (
        <div className={cx("panel repo-card", editingId === spec.id && "border-accent")} key={spec.id}>
          <div className="panel-heading">
            <div><span className="section-kicker">{spec.auth === "ssh-key" ? "SSH Key" : "HTTPS Token"}</span><h2>{spec.displayName ?? spec.id}</h2><p className="mono">{spec.url} · 分支 {spec.ref}</p></div>
            <div className="repo-actions">
              {!repositoriesManaged && <button className="secondary-button" onClick={() => startEdit(spec)} disabled={busy}>{editingId === spec.id ? "编辑中" : "编辑"}</button>}
              <button className="secondary-button" onClick={() => void sync(spec.id)} disabled={busy || !spec.enabled}>同步</button>
              {!repositoriesManaged && <button className="secondary-button danger" onClick={() => void remove(spec.id)} disabled={busy}>删除</button>}
            </div>
          </div>
          <div className="repo-state">
            {/* ssh-key never reports a secretRef: the server ignores it for this mode,
                so a value left over from before must not be shown as the credential. */}
            <span className="mono">{spec.auth === "ssh-key" ? "本仓库专属密钥（无则用平台密钥）" : spec.secretRef ?? "无 Secret"}</span>
            <span className="mono">{spec.mcpSelection?.mcpIds.length ? `仅检出：${spec.mcpSelection.mcpIds.join(", ")}` : "全量检出"}</span>
            <span>{spec.enabled ? "启用同步" : "已停用"}</span>
          </div>
        </div>
      ))}
    </section>}
    </TabPanel></>}
    </TabPanels>
    </TabGroup>
    </>}
  </div>;
}
