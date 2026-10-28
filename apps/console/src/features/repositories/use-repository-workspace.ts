import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { apiErrorMessage, useApi } from "../../api";
import type { BuildJob, CatalogMcp, Deployment, Pipeline, RepositoryView } from "../../model";
import { createDeploymentWatch } from "./deployment-watch";
import { deploymentOverrides, resourceInputErrors } from "./deployment-inputs";
import { logQuery, type ByteLogCursor, type LogSlice } from "./log-tailing";
import { repositorySyncNotice, type RepositorySyncNotice } from "./repository-sync";
import { legacyRepositorySummary } from "./source-revision";
import type { WatchTask } from "./task-dialog";
import { useRepositoryRuntime } from "./use-repository-runtime";
import { usePublishDraft } from "./use-publish-draft";

/** Composes account-scoped runtime state, publication drafts and task operations. */
export function useRepositoryWorkspace({ repos, repoId, live = false, onReposChanged }: {
  repos: RepositoryView[];
  repoId?: string;
  live?: boolean;
  onReposChanged: () => Promise<void>;
}) {
  const api = useApi();
  const { overview, repoBuilds, repoDeployments, visibleBuilds, visibleDeployments, buildsComplete, deploymentsComplete, buildPage, deploymentPage, setBuildPage, setDeploymentPage, runtimeBusy, runtimeLoaded, buildsLoaded, deploymentsLoaded, runtimeError, loadRuntime } = useRepositoryRuntime(api, repoId, live);

  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [syncing, setSyncing] = useState(false);
  const [task, setTask] = useState<WatchTask>();
  const [syncNotice, setSyncNotice] = useState<RepositorySyncNotice>();
  // Bumped on every (re)start so TaskDialog remounts and re-polls a retried run
  // even when it watches the same instance id.
  const [taskSeq, setTaskSeq] = useState(0);
  const operationVersion = useRef(0);
  const deploymentRequest = useRef(0);

  const selected = repos.find((entry) => entry.spec.id === repoId);

  const repoMcps: CatalogMcp[] = useMemo(() => selected?.checkout?.mcps ?? [], [selected]);
  const currentCommit = overview?.sourceCommit ?? selected?.checkout?.commit;
  const runtimeSummary = useMemo(() => overview?.summary ?? legacyRepositorySummary(repoMcps, repoBuilds, repoDeployments), [overview, repoMcps, repoBuilds, repoDeployments]);

  const publish = usePublishDraft({ api, repoId, repoMcps, repoBuilds, currentCommit, setError });
  const { openPublish, publishMcp, setPublishOpen, activeDeployId, deployCpus, deployMemory,
    deployVolumeSizes, deployEnvOverrides, deployTag, pipIndexPreset } = publish;

  useEffect(() => setSyncNotice(undefined), [repoId]);
  const dismissSyncNotice = useCallback(() => setSyncNotice(undefined), []);
  // Late mutations must not replace feedback after the selected repository changes.
  useEffect(() => {
    operationVersion.current += 1;
    deploymentRequest.current += 1;
    setTask(undefined);
    setBusy(false);
    setSyncing(false);
    setError(undefined);
  }, [repoId]);

  const withError = async (action: () => Promise<void>) => {
    const version = operationVersion.current;
    setBusy(true); setError(undefined);
    try { await action(); }
    catch (reason) { if (version === operationVersion.current) setError(apiErrorMessage(reason)); }
    finally { if (version === operationVersion.current) setBusy(false); }
  };

  const sync = async (id: string) => {
    const version = operationVersion.current;
    setSyncing(true);
    try {
      await withError(async () => {
        const next = await api<RepositoryView>(`/api/repositories/${encodeURIComponent(id)}/sync`, { method: "POST" });
        await onReposChanged();
        await loadRuntime();
        if (version === operationVersion.current) setSyncNotice(repositorySyncNotice(selected, next));
      });
    } finally {
      if (version === operationVersion.current) setSyncing(false);
    }
  };

  const fail = apiErrorMessage;

  // The synchronous POST owns completion. GET can still expose the previous
  // run during Git sync, so every deploy/rollback/retry carries its own gate.
  const startDeployment = (id: string, title: string, path: string, options: RequestInit = {}) => {
    const request = ++deploymentRequest.current;
    const version = operationVersion.current;
    setBusy(true); setError(undefined);
    const completion = api<Deployment>(path, { ...options, method: "POST" });
    setTask(createDeploymentWatch(id, title, completion));
    void completion.catch((reason) => {
      if (request === deploymentRequest.current && version === operationVersion.current) setError(fail(reason));
    }).finally(() => {
      if (request === deploymentRequest.current && version === operationVersion.current) {
        setBusy(false);
        void loadRuntime();
      }
    });
  };

  /**
   * Reject a deploy whose declared volume size cannot be parsed. The dialog
   * shows the same problem inline and disables its buttons; this guard keeps the
   * request from being sent when the click comes from anywhere else.
   */
  const volumeSizeError = (invalid: string[]): string | undefined => invalid.length
    ? `卷 ${invalid.join("、")} 的容量格式不合法，请填写如 5Gi / 500Mi 的容量值。`
    : undefined;

  const buildMcp = () => {
    if (!repoId || !publishMcp) { setError("请选择要构建的 MCP。"); return; }
    // Validation passed: hand the screen over to the live log dialog.
    setPublishOpen(false);
    setBusy(true); setError(undefined);
    const version = operationVersion.current;
    void api<BuildJob>("/api/builds", { method: "POST", body: JSON.stringify({ repoId, mcpId: publishMcp.id, ref: publishMcp.commit, ...(pipIndexPreset ? { pipIndexPreset } : {}) }) })
      .then((job) => { if (version === operationVersion.current) setTask({ kind: "build", id: job.id, title: `构建 ${publishMcp.displayName ?? publishMcp.id}` }); })
      .catch((reason) => { if (version === operationVersion.current) setError(fail(reason)); })
      .finally(() => { if (version === operationVersion.current) { setBusy(false); void loadRuntime(); } });
  };

  const deployMcp = () => {
    if (!repoId || !publishMcp) { setError("请选择要部署的 MCP。"); return; }
    if (!deployTag.trim()) { setError("请填写镜像 tag（默认使用构建生成的时间戳 tag）。"); return; }
    const resources = resourceInputErrors(deployCpus, deployMemory);
    if (resources.cpus || resources.memory) { setError(resources.cpus ?? resources.memory); return; }
    const options = deploymentOverrides({ mcp: publishMcp, activeDeployId, cpus: deployCpus, memory: deployMemory, volumeSizes: deployVolumeSizes, envOverrides: deployEnvOverrides });
    const invalidSizes = volumeSizeError(options.invalidVolumeSizes);
    if (invalidSizes) { setError(invalidSizes); return; }
    setPublishOpen(false);
    const watchId = options.overrides.id ?? publishMcp.id;
    startDeployment(watchId, `部署 ${publishMcp.displayName ?? publishMcp.id} @ ${deployTag.trim()}`, "/api/deployments", {
      method: "POST", body: JSON.stringify({ repoId, mcpId: publishMcp.id, tag: deployTag.trim(), ...options.overrides }),
    });
  };

  const pipelineMcp = () => {
    if (!repoId || !publishMcp) { setError("请选择要发布的 MCP。"); return; }
    const resources = resourceInputErrors(deployCpus, deployMemory);
    if (resources.cpus || resources.memory) { setError(resources.cpus ?? resources.memory); return; }
    const options = deploymentOverrides({ mcp: publishMcp, activeDeployId, cpus: deployCpus, memory: deployMemory, volumeSizes: deployVolumeSizes, envOverrides: deployEnvOverrides });
    const invalidSizes = volumeSizeError(options.invalidVolumeSizes);
    if (invalidSizes) { setError(invalidSizes); return; }
    setPublishOpen(false);
    setBusy(true); setError(undefined);
    const version = operationVersion.current;
    void api<Pipeline>("/api/pipelines", {
      method: "POST", body: JSON.stringify({ repoId, mcpId: publishMcp.id, ref: publishMcp.commit, ...(pipIndexPreset ? { pipIndexPreset } : {}), ...options.overrides }),
    }).then((pipeline) => { if (version === operationVersion.current) setTask({ kind: "pipeline", id: pipeline.id, title: `一键部署 ${publishMcp.displayName ?? publishMcp.id}` }); })
      .catch((reason) => { if (version === operationVersion.current) setError(fail(reason)); })
      .finally(() => { if (version === operationVersion.current) { setBusy(false); void loadRuntime(); } });
  };

  /** Deploy a successfully built image directly from its build record. */
  const deployBuild = (job: BuildJob) => {
    const mcp = repoMcps.find((item) => item.id === job.mcpId);
    if (!mcp) { setError(`当前仓库中找不到 MCP “${job.mcpId}”，无法配置部署。`); return; }
    void openPublish(mcp, job.tag);
  };

  /**
   * Read a slice of a build log for the in-page viewer. The popup tails it, so
   * it asks for the lines *after* the ones it already has; the reply carries the
   * file's total line count so a replaced log can be detected.
   */
  const readBuildLog = (jobId: string, offset: number, cursor?: ByteLogCursor, signal?: AbortSignal): Promise<LogSlice> =>
    api<LogSlice>(`/api/builds/${encodeURIComponent(jobId)}/log?${logQuery(offset, cursor, 400)}`, { signal });

  const act = (action: "rollback" | "remove", id: string) => {
    if (action === "rollback") {
      startDeployment(id, `回滚 ${id}`, `/api/deployments/${encodeURIComponent(id)}/rollback`);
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
    if (task.kind === "deploy") {
      startDeployment(task.id, task.title, `/api/deployments/${encodeURIComponent(task.id)}/retry`);
      return;
    }
    setBusy(true); setError(undefined);
    const version = operationVersion.current;
    const run = async (): Promise<WatchTask> => {
      if (task.kind === "build") {
        const job = await api<BuildJob>(`/api/builds/${encodeURIComponent(task.id)}/retry`, { method: "POST" });
        return { kind: "build", id: job.id, title: task.title };
      }
      const pipeline = await api<Pipeline>(`/api/pipelines/${encodeURIComponent(task.id)}/retry`, { method: "POST" });
      return { kind: "pipeline", id: pipeline.id, title: task.title };
    };
    run()
      .then((next) => { if (version === operationVersion.current) { setTask(next); setTaskSeq((seq) => seq + 1); void loadRuntime(); } })
      .catch((reason) => { if (version === operationVersion.current) setError(fail(reason)); })
      .finally(() => { if (version === operationVersion.current) setBusy(false); });
  };

  /** Retry a failed build record: a new build job reuses the warm BuildKit cache. */
  const retryBuild = (job: BuildJob) => {
    setBusy(true); setError(undefined);
    const version = operationVersion.current;
    void api<BuildJob>(`/api/builds/${encodeURIComponent(job.id)}/retry`, { method: "POST" })
      .then((next) => {
        if (version !== operationVersion.current) return;
        setTask({ kind: "build", id: next.id, title: `重新构建 ${job.mcpId}` });
        setTaskSeq((seq) => seq + 1);
        void loadRuntime();
      })
      .catch((reason) => { if (version === operationVersion.current) setError(fail(reason)); })
      .finally(() => { if (version === operationVersion.current) setBusy(false); });
  };

  /** Cancel a running build and keep its final state visible in the task log. */
  const cancelBuild = (job: BuildJob) => {
    const version = operationVersion.current;
    void withError(async () => {
      await api<BuildJob>(`/api/builds/${encodeURIComponent(job.id)}/cancel`, { method: "POST" });
      if (version !== operationVersion.current) return;
      setTask({ kind: "build", id: job.id, title: `取消构建 ${job.mcpId}` });
      await loadRuntime();
    });
  };

  /** Retry a failed deployment from where it stopped (container kept if it runs the same image). */
  const retryDeployment = (item: Deployment) => {
    startDeployment(item.id, `重试部署 ${item.id}`, `/api/deployments/${encodeURIComponent(item.id)}/retry`);
  };

  return {
    api,
    data: { selected, repoMcps, currentCommit, runtimeSummary, overview, repoBuilds, repoDeployments,
      visibleBuilds, visibleDeployments, buildsComplete, deploymentsComplete, buildPage, deploymentPage,
      setBuildPage, setDeploymentPage, runtimeBusy, runtimeLoaded, buildsLoaded, deploymentsLoaded, runtimeError, loadRuntime },
    feedback: { error, busy, syncing, syncNotice, dismissSyncNotice },
    publish,
    taskState: { task, taskSeq, setTask, retryTask },
    actions: { sync, deployBuild, retryBuild, cancelBuild, readBuildLog, act, retryDeployment, buildMcp, deployMcp, pipelineMcp },
  };
}
