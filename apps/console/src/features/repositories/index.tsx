import { useCallback, useEffect, useMemo, useState } from "react";
import { Tab, TabGroup, TabList, TabPanel, TabPanels } from "@headlessui/react";
import { BookOpen, Boxes, Hammer, RefreshCw, Rocket, Settings2 } from "lucide-react";
import { useApi } from "../../api";
import { primaryTabClass, primaryTabCountClass, primaryTabListClass } from "../../components/common";
import { InlineNotice } from "../../components/inline-notice";
import { PageIntro } from "../../components/page-intro";
import type { BuildJob, CatalogMcp, Deployment, DeploymentEnvOverrides, Pipeline, RepositoryView } from "../../model";
import { BuildsPanel } from "./builds-panel";
import { DeploymentsPanel } from "./deployments-panel";
import type { LogSlice } from "./log-tailing";
import { McpPublishDialog } from "./mcp-publish-dialog";
import { McpWorkspace } from "./mcp-workspace";
import { RepositorySpecDialog } from "./repository-spec-dialog";
import { sourceRevisionState } from "./source-revision";
import { TaskDialog, type WatchTask } from "./task-dialog";

const MEMORY_PATTERN = /^\d+(\.\d+)?[kmg]$/i;

/**
 * Parse deploy-time resource inputs into a resources override object. Returns
 * undefined when both fields are blank (no override, mcp.yaml/defaults apply).
 * Invalid memory is coerced to undefined with the caller responsible for UI.
 */
function parseResources(cpus: string, memory: string): { cpus?: number; memory?: string } | undefined {
  const cpuNumber = cpus.trim() ? Number(cpus.trim()) : NaN;
  const mem = memory.trim().toLowerCase();
  const hasCpus = Number.isFinite(cpuNumber) && cpuNumber > 0;
  const hasMemory = mem.length > 0 && MEMORY_PATTERN.test(mem);
  if (!hasCpus && !hasMemory) return undefined;
  const resources: { cpus?: number; memory?: string } = {};
  if (hasCpus) resources.cpus = cpuNumber;
  if (hasMemory) resources.memory = mem;
  return resources;
}

/** Kubernetes storage quantity accepted for a per-volume size override. */
const STORAGE_PATTERN = /^\d+(\.\d+)?(Ki|Mi|Gi|Ti|Pi|Ei|k|M|G|T|P|E)?$/;

/**
 * Parse per-volume size inputs into a deploy-time override. Blank fields are
 * dropped (the declared size or the platform default applies); an invalid value
 * is dropped as well, but its volume is listed in `invalid` so the caller can
 * refuse to deploy on a silent fallback to the default.
 */
export function parseVolumeSizes(values: Record<string, string>): { sizes?: Record<string, string>; invalid: string[] } {
  const volumeSizes: Record<string, string> = {};
  const invalid: string[] = [];
  for (const [name, value] of Object.entries(values)) {
    const size = value.trim();
    if (!size) continue;
    if (STORAGE_PATTERN.test(size)) volumeSizes[name] = size;
    else invalid.push(name);
  }
  return { sizes: Object.keys(volumeSizes).length ? volumeSizes : undefined, invalid };
}

/** Names whose entered size is not a Kubernetes storage quantity. */
export function invalidVolumeSizes(values: Record<string, string>): string[] {
  return parseVolumeSizes(values).invalid;
}

/**
 * Seed the size inputs from an already deployed runtime spec. A volume is either
 * a bare mount path (legacy) or {path, size}, so only the sized form contributes
 * a prefill; the rest keep the platform default as their placeholder.
 */
function deployedVolumeSizes(volumes: Record<string, string | { path: string; size?: string }> | undefined): Record<string, string> {
  const sizes: Record<string, string> = {};
  for (const [name, spec] of Object.entries(volumes ?? {})) {
    if (typeof spec !== "string" && spec.size) sizes[name] = spec.size;
  }
  return sizes;
}

/**
 * Authoring spec for MCP code repositories: how a repository must be laid out
 * and how its per-MCP `Dockerfile` + `mcp.yaml` files are written so the
 * platform scan accepts them. Keep in sync with docs/mcp-directory-spec.md.
 */
/**
 * Detail view for a single selected repository. The repository registry lives
 * in the left sidebar (managed by the shell); this component renders the
 * selected repository's MCP list, builds and deployments.
 */
export function RepositoriesView({ repos, repoId, isAdmin, onReposChanged, onOpenSettings }: {
  repos: RepositoryView[];
  repoId?: string;
  isAdmin: boolean;
  onReposChanged: () => Promise<void>;
  onOpenSettings: () => void;
}) {
  const api = useApi();
  const [builds, setBuilds] = useState<BuildJob[]>([]);
  const [deployments, setDeployments] = useState<Deployment[]>([]);

  // MCP master-detail state within the "mcps" tab.
  const [selectedMcpId, setSelectedMcpId] = useState<string>();
  const [mcpIdDraft, setMcpIdDraft] = useState("");
  // The publish panel is a modal (same 880×620 box as the log dialogs) rather
  // than an inline expansion under the roster.
  const [publishOpen, setPublishOpen] = useState(false);

  const [deployTag, setDeployTag] = useState("");
  const [deployCpus, setDeployCpus] = useState("");
  const [deployMemory, setDeployMemory] = useState("");
  const [deployVolumeSizes, setDeployVolumeSizes] = useState<Record<string, string>>({});
  const [deployEnvOverrides, setDeployEnvOverrides] = useState<DeploymentEnvOverrides>({});

  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [syncing, setSyncing] = useState(false);
  const [specOpen, setSpecOpen] = useState(false);
  const [task, setTask] = useState<WatchTask>();
  const [syncNotice, setSyncNotice] = useState<{ tone: "success" | "warning"; text: string }>();
  // Bumped on every (re)start so TaskDialog remounts and re-polls a retried run
  // even when it watches the same instance id.
  const [taskSeq, setTaskSeq] = useState(0);

  const loadRuntime = useCallback(async () => {
    try {
      const [jobs, instances] = await Promise.all([
        api<BuildJob[]>("/api/builds"),
        api<Deployment[]>("/api/deployments"),
      ]);
      setBuilds(jobs);
      setDeployments(instances);
      setError(undefined);
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    }
  }, [api]);

  const hasActiveRuntime = builds.some((job) => ["queued", "building", "pushing"].includes(job.phase)) || deployments.some((item) => item.state === "starting");

  useEffect(() => {
    void loadRuntime();
    const interval = hasActiveRuntime ? 2_500 : 12_000;
    const timer = setInterval(() => {
      if (document.visibilityState === "visible") void loadRuntime();
    }, interval);
    return () => clearInterval(timer);
  }, [hasActiveRuntime, loadRuntime]);

  const selected = repos.find((entry) => entry.spec.id === repoId);

  const repoMcps: CatalogMcp[] = useMemo(() => selected?.checkout?.mcps ?? [], [selected]);
  const repoBuilds = useMemo(() => builds.filter((job) => job.repoId === repoId).slice(0, 50), [builds, repoId]);
  const repoDeployments = useMemo(() => deployments.filter((item) => item.repoId === repoId), [deployments, repoId]);
  const currentCommit = selected?.checkout?.commit;
  const mcpById = useMemo(() => new Map(repoMcps.map((mcp) => [mcp.id, mcp])), [repoMcps]);
  const completedCurrentBuilds = useMemo(() => repoBuilds.filter((job) => sourceRevisionState(mcpById.get(job.mcpId), job) === "current"), [repoBuilds, mcpById]);
  const currentBuildMcpIds = useMemo(() => new Set(completedCurrentBuilds.map((job) => job.mcpId)), [completedCurrentBuilds]);
  const currentImages = useMemo(() => new Set(completedCurrentBuilds.map((job) => `${job.imageRepository}:${job.tag}`)), [completedCurrentBuilds]);
  const successfulBuildByImage = useMemo(() => new Map(repoBuilds.filter((job) => job.phase === "done").map((job) => [`${job.imageRepository}:${job.tag}`, job])), [repoBuilds]);
  const activeDeployments = useMemo(() => repoDeployments.filter((item) => item.state !== "stopped" && item.state !== "error"), [repoDeployments]);
  const currentDeploymentMcpIds = useMemo(() => new Set(activeDeployments.filter((item) => currentImages.has(item.image)).map((item) => item.mcpId)), [activeDeployments, currentImages]);
  const outdatedDeploymentMcpIds = useMemo(() => new Set(activeDeployments.filter((item) => {
    const build = successfulBuildByImage.get(item.image);
    return sourceRevisionState(mcpById.get(item.mcpId), build) === "outdated";
  }).map((item) => item.mcpId)), [activeDeployments, mcpById, successfulBuildByImage]);
  const unknownDeploymentMcpIds = useMemo(() => new Set(activeDeployments.filter((item) => sourceRevisionState(mcpById.get(item.mcpId), successfulBuildByImage.get(item.image)) === "unknown").map((item) => item.mcpId)), [activeDeployments, mcpById, successfulBuildByImage]);

  const selectedMcp = repoMcps.find((mcp) => mcp.id === selectedMcpId) ?? repoMcps[0];
  const latestCurrentBuildTag = useMemo(() => repoBuilds.find((job) => job.mcpId === selectedMcp?.id && sourceRevisionState(selectedMcp, job) === "current")?.tag, [repoBuilds, selectedMcp]);
  // The edited deploy id: fall back to the yml-derived MCP id when cleared/changed-back.
  const activeDeployId = mcpIdDraft.trim() || selectedMcp?.id || "";

  const openPublish = (mcp: CatalogMcp) => {
    const previous = repoDeployments.find((item) => item.mcpId === mcp.id && item.state !== "stopped")
      ?? repoDeployments.find((item) => item.mcpId === mcp.id);
    setSelectedMcpId(mcp.id);
    setMcpIdDraft(previous?.id ?? mcp.id);
    setDeployCpus(previous?.runtime?.docker?.resources?.cpus ? String(previous.runtime.docker.resources.cpus) : "");
    setDeployMemory(previous?.runtime?.docker?.resources?.memory ?? "");
    setDeployVolumeSizes(deployedVolumeSizes(previous?.runtime?.docker?.volumes));
    setDeployEnvOverrides(structuredClone(previous?.envOverrides ?? {}));
    setDeployTag(repoBuilds.find((job) => job.mcpId === mcp.id && sourceRevisionState(mcp, job) === "current")?.tag ?? "");
    setPublishOpen(true);
  };

  // Keep the MCP roster selection valid when the repository (or its scan) changes.
  useEffect(() => {
    const ids = repoMcps.map((mcp) => mcp.id);
    if (!ids.length) { setSelectedMcpId(undefined); return; }
    if (!selectedMcpId || !ids.includes(selectedMcpId)) setSelectedMcpId(ids[0]);
  }, [repoId, repoMcps.map((mcp) => mcp.id).join(",")]); // eslint-disable-line react-hooks/exhaustive-deps

  // Follow the selected MCP to set the editable id (default from mcp.yaml).
  useEffect(() => {
    if (selectedMcp?.id && !publishOpen) {
      setMcpIdDraft(selectedMcp.id);
    }
  }, [selectedMcp?.id, publishOpen]);

  useEffect(() => {
    if (!publishOpen) setDeployTag(latestCurrentBuildTag ?? "");
  }, [repoId, selectedMcp?.id, currentCommit, latestCurrentBuildTag, publishOpen]);

  useEffect(() => setSyncNotice(undefined), [repoId]);
  const dismissSyncNotice = useCallback(() => setSyncNotice(undefined), []);
  // Switching repositories (or losing the selected MCP from the scan) must not
  // leave a publish dialog pointing at another repository's service.
  useEffect(() => setPublishOpen(false), [repoId]);

  const withError = async (action: () => Promise<void>) => {
    setBusy(true); setError(undefined);
    try { await action(); }
    catch (reason) { setError(reason instanceof Error ? reason.message : String(reason)); }
    finally { setBusy(false); }
  };

  const sync = async (id: string) => {
    setSyncing(true);
    try {
      await withError(async () => {
        const previousCommit = selected?.checkout?.commit;
        const next = await api<RepositoryView>(`/api/repositories/${encodeURIComponent(id)}/sync`, { method: "POST" });
        await onReposChanged();
        if (next.checkout?.error) {
          setSyncNotice({ tone: "warning", text: `检查失败：${next.checkout.error}` });
        } else if (!next.checkout?.commit) {
          setSyncNotice({ tone: "warning", text: "未能确认远端源码版本。" });
        } else if (previousCommit && previousCommit !== next.checkout.commit) {
          const previousMcps = new Map((selected?.checkout?.mcps ?? []).map((mcp) => [mcp.id, mcp]));
          const nextIds = new Set(next.checkout.mcps.map((mcp) => mcp.id));
          const changed = next.checkout.mcps.filter((mcp) => {
            const previous = previousMcps.get(mcp.id);
            return !previous || Boolean(previous.sourceRevision && mcp.sourceRevision && previous.sourceRevision !== mcp.sourceRevision);
          });
          const removed = [...previousMcps.keys()].filter((id) => !nextIds.has(id));
          const unknown = next.checkout.mcps.some((mcp) => {
            const previous = previousMcps.get(mcp.id);
            return Boolean(previous && (!previous.sourceRevision || !mcp.sourceRevision));
          });
          if (changed.length || removed.length) {
            const parts = [changed.length && `${changed.length} 个 MCP 源码有变化`, removed.length && `${removed.length} 个 MCP 已移除`].filter(Boolean).join("，");
            setSyncNotice({ tone: "warning", text: `${parts}（${next.checkout.commit.slice(0, 12)}）。` });
          } else if (unknown) {
            setSyncNotice({ tone: "warning", text: `仓库已更新至 ${next.checkout.commit.slice(0, 12)}；旧记录没有 MCP 源码指纹，请按需确认一次构建。` });
          } else {
            setSyncNotice({ tone: "success", text: `仓库有新提交 ${next.checkout.commit.slice(0, 12)}，当前 MCP 的构建内容没有变化。` });
          }
        } else {
          setSyncNotice({ tone: "success", text: `已是最新版本 ${next.checkout.commit.slice(0, 12)}。` });
        }
      });
    } finally {
      setSyncing(false);
    }
  };

  const fail = (reason: unknown): string => reason instanceof Error ? reason.message : String(reason);

  /**
   * Reject a deploy whose declared volume size cannot be parsed. The dialog
   * shows the same problem inline and disables its buttons; this guard keeps the
   * request from being sent when the click comes from anywhere else.
   */
  const volumeSizeError = (invalid: string[]): string | undefined => invalid.length
    ? `卷 ${invalid.join("、")} 的容量格式不合法，请填写如 5Gi / 500Mi 的容量值。`
    : undefined;

  const buildMcp = () => {
    if (!repoId || !selectedMcp) { setError("请选择要构建的 MCP。"); return; }
    // Validation passed: hand the screen over to the live log dialog.
    setPublishOpen(false);
    setBusy(true); setError(undefined);
    void api<BuildJob>("/api/builds", { method: "POST", body: JSON.stringify({ repoId, mcpId: selectedMcp.id }) })
      .then((job) => setTask({ kind: "build", id: job.id, title: `构建 ${selectedMcp.displayName ?? selectedMcp.id}` }))
      .catch((reason) => setError(fail(reason)))
      .finally(() => { setBusy(false); void loadRuntime(); });
  };

  const deployMcp = () => {
    if (!repoId || !selectedMcp) { setError("请选择要部署的 MCP。"); return; }
    if (!deployTag.trim()) { setError("请填写镜像 tag（默认使用构建生成的时间戳 tag）。"); return; }
    const parsedVolumeSizes = parseVolumeSizes(deployVolumeSizes);
    const invalidSizes = volumeSizeError(parsedVolumeSizes.invalid);
    if (invalidSizes) { setError(invalidSizes); return; }
    setPublishOpen(false);
    // Multi-endpoint MCPs register one server per declared endpoint; their
    // server ids come from the manifest, so a custom deploy id is not allowed.
    const overridable = !selectedMcp.endpoints?.length;
    const id = overridable && activeDeployId !== selectedMcp.id ? activeDeployId : undefined;
    const watchId = id ?? selectedMcp.id;
    const resources = parseResources(deployCpus, deployMemory);
    const volumeSizes = parsedVolumeSizes.sizes;
    setBusy(true); setError(undefined);
    setTask({ kind: "deploy", id: watchId, title: `部署 ${selectedMcp.displayName ?? selectedMcp.id} @ ${deployTag.trim()}` });
    void api<Deployment>("/api/deployments", {
      method: "POST", body: JSON.stringify({ repoId, mcpId: selectedMcp.id, tag: deployTag.trim(), ...(id ? { id } : {}), ...(resources ? { resources } : {}), ...(volumeSizes ? { volumeSizes } : {}), ...(Object.keys(deployEnvOverrides).length ? { envOverrides: deployEnvOverrides } : {}) }),
    }).catch((reason) => { setError(fail(reason)); setTask(undefined); })
      .finally(() => { setBusy(false); void loadRuntime(); });
  };

  const pipelineMcp = () => {
    if (!repoId || !selectedMcp) { setError("请选择要发布的 MCP。"); return; }
    const parsedVolumeSizes = parseVolumeSizes(deployVolumeSizes);
    const invalidSizes = volumeSizeError(parsedVolumeSizes.invalid);
    if (invalidSizes) { setError(invalidSizes); return; }
    setPublishOpen(false);
    // See deployMcp: custom deploy ids are not supported for multi-endpoint MCPs.
    const overridable = !selectedMcp.endpoints?.length;
    const id = overridable && activeDeployId !== selectedMcp.id ? activeDeployId : undefined;
    const resources = parseResources(deployCpus, deployMemory);
    const volumeSizes = parsedVolumeSizes.sizes;
    setBusy(true); setError(undefined);
    void api<Pipeline>("/api/pipelines", {
      method: "POST", body: JSON.stringify({ repoId, mcpId: selectedMcp.id, ...(id ? { id } : {}), ...(resources ? { resources } : {}), ...(volumeSizes ? { volumeSizes } : {}), ...(Object.keys(deployEnvOverrides).length ? { envOverrides: deployEnvOverrides } : {}) }),
    }).then((pipeline) => setTask({ kind: "pipeline", id: pipeline.id, title: `一键部署 ${selectedMcp.displayName ?? selectedMcp.id}` }))
      .catch((reason) => setError(fail(reason)))
      .finally(() => { setBusy(false); void loadRuntime(); });
  };

  /** Deploy a successfully built image directly from its build record. */
  const deployBuild = (job: BuildJob) => {
    const mcp = repoMcps.find((item) => item.id === job.mcpId);
    if (!mcp) { setError(`当前仓库中找不到 MCP “${job.mcpId}”，无法配置部署。`); return; }
    openPublish(mcp);
    setDeployTag(job.tag);
  };

  /**
   * Read a slice of a build log for the in-page viewer. The popup tails it, so
   * it asks for the lines *after* the ones it already has; the reply carries the
   * file's total line count so a replaced log can be detected.
   */
  const readBuildLog = (jobId: string, offset: number): Promise<LogSlice> =>
    api<{ lines?: string[]; total?: number }>(`/api/builds/${encodeURIComponent(jobId)}/log?lines=400&offset=${offset}`)
      .then((value) => ({ lines: Array.isArray(value.lines) ? value.lines : [], total: value.total ?? 0 }));

  const act = (action: "rollback" | "remove", id: string) => {
    if (action === "rollback") {
      setBusy(true); setError(undefined);
      setTask({ kind: "deploy", id, title: `回滚 ${id}` });
      void api(`/api/deployments/${encodeURIComponent(id)}/rollback`, { method: "POST" })
        .catch((reason) => { setError(fail(reason)); setTask(undefined); })
        .finally(() => { setBusy(false); void loadRuntime(); });
      return;
    }
    return withError(async () => {
      await api(`/api/deployments/${encodeURIComponent(id)}`, { method: "DELETE" });
      await loadRuntime();
    });
  };

  /** “重试” from a failed run dialog, resuming from the failure point. */
  const retryTask = () => {
    if (!task) return;
    setBusy(true); setError(undefined);
    const run = async (): Promise<WatchTask> => {
      if (task.kind === "build") {
        const job = await api<BuildJob>(`/api/builds/${encodeURIComponent(task.id)}/retry`, { method: "POST" });
        return { kind: "build", id: job.id, title: task.title };
      }
      if (task.kind === "deploy") {
        await api<Deployment>(`/api/deployments/${encodeURIComponent(task.id)}/retry`, { method: "POST" });
        return { ...task };
      }
      const pipeline = await api<Pipeline>(`/api/pipelines/${encodeURIComponent(task.id)}/retry`, { method: "POST" });
      return { kind: "pipeline", id: pipeline.id, title: task.title };
    };
    run()
      .then((next) => { setTask(next); setTaskSeq((seq) => seq + 1); void loadRuntime(); })
      .catch((reason) => { setError(fail(reason)); })
      .finally(() => { setBusy(false); });
  };

  /** Retry a failed build record: a new build job reuses the warm BuildKit cache. */
  const retryBuild = (job: BuildJob) => {
    setBusy(true); setError(undefined);
    void api<BuildJob>(`/api/builds/${encodeURIComponent(job.id)}/retry`, { method: "POST" })
      .then((next) => {
        setTask({ kind: "build", id: next.id, title: `重新构建 ${job.mcpId}` });
        setTaskSeq((seq) => seq + 1);
        void loadRuntime();
      })
      .catch((reason) => { setError(fail(reason)); })
      .finally(() => { setBusy(false); });
  };

  /** Retry a failed deployment from where it stopped (container kept if it runs the same image). */
  const retryDeployment = (item: Deployment) => {
    setBusy(true); setError(undefined);
    setTask({ kind: "deploy", id: item.id, title: `重试部署 ${item.id}` });
    setTaskSeq((seq) => seq + 1);
    void api<Deployment>(`/api/deployments/${encodeURIComponent(item.id)}/retry`, { method: "POST" })
      .catch((reason) => { setError(fail(reason)); setTask(undefined); })
      .finally(() => { setBusy(false); void loadRuntime(); });
  };

  return <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden max-[1024px]:overflow-visible">
    {error && <InlineNotice className="mb-4" tone="danger">{error}</InlineNotice>}
    {!selected ? <div className="flex min-h-72 flex-col items-center justify-center p-8 text-center text-copy [&>strong]:text-sm [&>strong]:font-medium [&>strong]:text-ink [&>p]:mt-2 [&>p]:max-w-[520px] [&>p]:text-[13px]"><strong>还没有可访问的仓库</strong><p>{isAdmin ? "先在平台设置中注册 Git 仓库，之后这里会列出扫描到的 MCP。" : "请让平台管理员为当前账号分配仓库中的 MCP。"}</p><div className="mt-4 flex flex-wrap justify-center gap-2">{isAdmin && <button className="primary-button" onClick={onOpenSettings}>前往平台设置</button>}<button className="secondary-button" onClick={() => setSpecOpen(true)}><BookOpen size={15} />查看接入规范</button></div></div> : <>
      <PageIntro
        className="border-b border-border-subtle pb-4"
        eyebrow={<>{selected.spec.auth === "ssh-key" ? "SSH Key" : "HTTPS Token"} · {selected.spec.ref}</>}
        title={selected.spec.displayName ?? selected.spec.id}
        description={<p className="mono truncate">{[selected.spec.url, selected.spec.username && `@${selected.spec.username}`].filter(Boolean).join("")}</p>}
        actions={isAdmin ? <button className="secondary-button" onClick={() => void sync(selected.spec.id)} disabled={busy || !selected.spec.enabled}><RefreshCw aria-hidden="true" className={syncing ? "animate-spin" : undefined} size={15} />{syncing ? "检查中…" : "检查更新"}</button> : undefined}
      />

      <section className="mt-4 flex flex-wrap items-center gap-x-5 gap-y-2 rounded-card border border-border bg-surface px-4 py-3 text-xs text-copy shadow-card" aria-label="仓库版本概览">
        <span className="inline-flex items-center gap-2"><span className="text-muted">源码</span><strong className="font-mono font-medium text-ink">{currentCommit ? currentCommit.slice(0, 12) : selected.checkout?.error ? "检查失败" : "尚未检查"}</strong></span>
        <span className="inline-flex items-center gap-2"><span className="text-muted">服务</span><strong className="font-medium text-ink">{repoMcps.length}</strong></span>
        <span className="inline-flex items-center gap-2"><span className="text-muted">当前源码已构建</span><strong className="font-medium text-ink">{currentBuildMcpIds.size}</strong></span>
        <span className="inline-flex items-center gap-2"><span className="text-muted">当前版本运行中</span><strong className="font-medium text-ink">{currentDeploymentMcpIds.size}</strong></span>
        {outdatedDeploymentMcpIds.size > 0 && <span className="rounded-full bg-warning-soft px-2 py-0.5 font-medium text-warning">{outdatedDeploymentMcpIds.size} 个待更新</span>}
        {unknownDeploymentMcpIds.size > 0 && <span className="rounded-full bg-warning-soft px-2 py-0.5 font-medium text-warning">{unknownDeploymentMcpIds.size} 个版本来源未知</span>}
        <span className="ml-auto whitespace-nowrap text-muted max-sm:ml-0">{selected.checkout?.syncedAt ? `同步于 ${new Date(selected.checkout.syncedAt).toLocaleString()}` : `跟踪 ${selected.spec.ref}`}</span>
      </section>
      {syncNotice && <InlineNotice className="mt-3" tone={syncNotice.tone} onDismiss={dismissSyncNotice} autoDismissMs={syncNotice.tone === "success" ? 4_000 : undefined}>{syncNotice.text}</InlineNotice>}

      <TabGroup className="flex min-h-0 flex-1 flex-col">
        <TabList className={`my-4 ${primaryTabListClass}`} aria-label="仓库内容">
          <Tab className={primaryTabClass}><Boxes size={15} />服务<span className={primaryTabCountClass}>{repoMcps.length}</span></Tab>
          <Tab className={primaryTabClass}><Hammer size={15} />构建<span className={primaryTabCountClass}>{repoBuilds.length}</span></Tab>
          <Tab className={primaryTabClass}><Rocket size={15} />部署<span className={primaryTabCountClass}>{repoDeployments.length}</span></Tab>
          <Tab className={primaryTabClass}><Settings2 size={15} />仓库设置</Tab>
        </TabList>

        <TabPanels className="min-h-0 flex-1">
          <TabPanel className="h-full overflow-auto outline-none"><McpWorkspace repoMcps={repoMcps} builds={repoBuilds} deployments={repoDeployments} selectedMcpId={selectedMcp?.id} onSelect={openPublish} checkoutError={selected.checkout?.error} issues={selected.checkout?.issues ?? []} /></TabPanel>
          <TabPanel className="h-full overflow-auto outline-none">
            <section><div className="mb-3 flex items-end justify-between gap-3"><div><span className="section-kicker">镜像构建</span><h2 className="mt-1 text-base font-semibold text-ink">构建记录</h2></div><span className="rounded-full bg-surface-muted px-2 py-0.5 text-xs text-copy">{repoBuilds.length}</span></div><BuildsPanel jobs={repoBuilds} busy={busy} onDeploy={deployBuild} onRetry={retryBuild} readLog={readBuildLog} /></section>
          </TabPanel>
          <TabPanel className="h-full overflow-auto outline-none"><DeploymentsPanel deployments={repoDeployments} builds={repoBuilds} mcps={repoMcps} busy={busy} act={act} onRetry={retryDeployment} /></TabPanel>
          <TabPanel className="h-full overflow-auto outline-none">
            <section className="rounded-card border border-border bg-surface shadow-card">
              <div className="border-b border-border-subtle px-6 py-5 max-sm:px-4"><span className="section-kicker">仓库设置</span><h2 className="mt-1 text-lg font-semibold text-ink">仓库连接与同步</h2></div>
              <dl className="grid grid-cols-[140px_minmax(0,1fr)] gap-x-5 gap-y-4 px-6 py-5 text-[13px] max-sm:grid-cols-1 max-sm:gap-y-1 max-sm:px-4 [&_dt]:text-muted [&_dd]:min-w-0 [&_dd]:break-all [&_dd]:text-ink"><dt>仓库 ID</dt><dd className="font-mono">{selected.spec.id}</dd><dt>Git URL</dt><dd className="font-mono">{selected.spec.url}</dd><dt>跟踪分支</dt><dd className="font-mono">{selected.spec.ref}</dd><dt>认证方式</dt><dd>{selected.spec.auth}</dd><dt>自动同步</dt><dd>{selected.spec.enabled ? "已启用" : "已停用"}</dd></dl>
              <div className="flex flex-wrap justify-end gap-2 border-t border-border-subtle px-6 py-4 max-sm:px-4"><button className="secondary-button" onClick={() => setSpecOpen(true)}><BookOpen size={15} />查看接入规范</button>{isAdmin && <button className="primary-button" onClick={onOpenSettings}><Settings2 size={15} />编辑仓库设置</button>}</div>
            </section>
          </TabPanel>
        </TabPanels>
      </TabGroup>
    </>}

    {specOpen && <RepositorySpecDialog onClose={() => setSpecOpen(false)} />}
    {publishOpen && selectedMcp && <McpPublishDialog mcp={selectedMcp} mcpIdDraft={mcpIdDraft} setMcpIdDraft={setMcpIdDraft} deployTag={deployTag} setDeployTag={setDeployTag} deployCpus={deployCpus} setDeployCpus={setDeployCpus} deployMemory={deployMemory} setDeployMemory={setDeployMemory} deployVolumeSizes={deployVolumeSizes} setDeployVolumeSizes={setDeployVolumeSizes} invalidVolumeSizeNames={invalidVolumeSizes(deployVolumeSizes)} envOverrides={deployEnvOverrides} setEnvOverrides={setDeployEnvOverrides} build={buildMcp} deploy={deployMcp} oneClick={pipelineMcp} busy={busy} syncedAt={selected?.checkout?.syncedAt} onClose={() => setPublishOpen(false)} />}
    {task && <TaskDialog key={`${task.kind}:${task.id}:${taskSeq}`} api={api} task={task} onClose={() => { setTask(undefined); void loadRuntime(); }} onRetry={retryTask} />}
  </div>;
}
