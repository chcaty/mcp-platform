import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { apiErrorMessage, type ApiClient } from "../../api";
import { createSelectionRequests } from "../../lib/selection-requests";
import type { BuildJob, Deployment } from "../../model";

export const BUILD_PAGE_SIZE = 50;
export const DEPLOYMENT_PAGE_SIZE = 100;

/** Keep the current repository overview fresh while history pages move independently. */
export function useRepositoryRuntime(api: ApiClient, repoId?: string) {
  const [builds, setBuilds] = useState<BuildJob[]>([]);
  const [deployments, setDeployments] = useState<Deployment[]>([]);
  const [buildHistory, setBuildHistory] = useState<BuildJob[]>([]);
  const [deploymentHistory, setDeploymentHistory] = useState<Deployment[]>([]);
  const [buildPaging, setBuildPaging] = useState({ repoId, page: 0 });
  const [deploymentPaging, setDeploymentPaging] = useState({ repoId, page: 0 });
  const buildPage = buildPaging.repoId === repoId ? buildPaging.page : 0;
  const deploymentPage = deploymentPaging.repoId === repoId ? deploymentPaging.page : 0;
  const [runtimeBusy, setRuntimeBusy] = useState(false);
  const [runtimeError, setRuntimeError] = useState<string>();
  const [runtimeRepo, setRuntimeRepo] = useState<string>();
  const runtimeRequests = useRef(createSelectionRequests());
  const runtimeRequest = useRef<{ key: string; controller: AbortController; promise: Promise<void> } | undefined>(undefined);
  const runtimeKey = `${repoId ?? ""}:${buildPage}:${deploymentPage}`;
  runtimeRequests.current.select(runtimeKey);
  const currentRuntimeKey = useRef(runtimeKey);
  currentRuntimeKey.current = runtimeKey;

  const loadRuntime = useCallback((): Promise<void> => {
    if (!repoId || currentRuntimeKey.current !== runtimeKey) return Promise.resolve();
    if (runtimeRequest.current?.key === runtimeKey) return runtimeRequest.current.promise;
    runtimeRequest.current?.controller.abort();
    const controller = new AbortController();
    const isCurrent = runtimeRequests.current.begin();
    setRuntimeBusy(true);
    const promise = (async () => {
      try {
        const query = (limit: number, page: number) => `repoId=${encodeURIComponent(repoId)}&limit=${limit}&offset=${page * limit}`;
        // Overview always uses the newest bounded window. Browsing an older
        // history page must not replace the service's known current detail.
        const newestBuilds = api<BuildJob[]>(`/api/builds?${query(BUILD_PAGE_SIZE, 0)}`, { signal: controller.signal });
        const newestDeployments = api<Deployment[]>(`/api/deployments?${query(DEPLOYMENT_PAGE_SIZE, 0)}`, { signal: controller.signal });
        const [jobs, instances, jobPage, instancePage] = await Promise.all([
          newestBuilds, newestDeployments,
          buildPage === 0 ? newestBuilds : api<BuildJob[]>(`/api/builds?${query(BUILD_PAGE_SIZE, buildPage)}`, { signal: controller.signal }),
          deploymentPage === 0 ? newestDeployments : api<Deployment[]>(`/api/deployments?${query(DEPLOYMENT_PAGE_SIZE, deploymentPage)}`, { signal: controller.signal }),
        ]);
        if (!isCurrent()) return;
        setBuilds(jobs);
        setDeployments(instances);
        setBuildHistory(jobPage);
        setDeploymentHistory(instancePage);
        setRuntimeRepo(repoId);
        setRuntimeError(undefined);
      } catch (reason) {
        if (isCurrent()) setRuntimeError(apiErrorMessage(reason));
      } finally {
        if (isCurrent()) setRuntimeBusy(false);
        if (runtimeRequest.current?.controller === controller) runtimeRequest.current = undefined;
      }
    })();
    runtimeRequest.current = { key: runtimeKey, controller, promise };
    return promise;
  }, [api, repoId, buildPage, deploymentPage, runtimeKey]);

  const hasActiveRuntime = builds.some((job) => ["queued", "building", "pushing"].includes(job.phase)) || deployments.some((item) => item.state === "starting");
  const runtimePollMs = useRef(12_000);
  runtimePollMs.current = hasActiveRuntime ? 2_500 : 12_000;

  useEffect(() => {
    let cancelled = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const tick = async (initial = false) => {
      if (initial || document.visibilityState === "visible") await loadRuntime();
      if (!cancelled) timer = setTimeout(() => void tick(), runtimePollMs.current);
    };
    void tick(true);
    return () => {
      cancelled = true;
      if (timer) clearTimeout(timer);
      runtimeRequests.current.invalidate();
      runtimeRequest.current?.controller.abort();
      runtimeRequest.current = undefined;
    };
  }, [loadRuntime]);

  const repoBuilds = useMemo(() => builds.filter((job) => job.repoId === repoId).slice(0, BUILD_PAGE_SIZE), [builds, repoId]);
  const repoDeployments = useMemo(() => deployments.filter((item) => item.repoId === repoId), [deployments, repoId]);
  const visibleBuilds = buildHistory.filter((item) => item.repoId === repoId);
  const visibleDeployments = deploymentHistory.filter((item) => item.repoId === repoId);
  const buildsComplete = runtimeRepo === repoId && !runtimeError && repoBuilds.length < BUILD_PAGE_SIZE;
  const deploymentsComplete = runtimeRepo === repoId && !runtimeError && repoDeployments.length < DEPLOYMENT_PAGE_SIZE;
  return {
    repoBuilds, repoDeployments, visibleBuilds, visibleDeployments,
    buildsComplete, deploymentsComplete, buildPage, deploymentPage,
    setBuildPage: (page: number) => setBuildPaging({ repoId, page }),
    setDeploymentPage: (page: number) => setDeploymentPaging({ repoId, page }),
    runtimeBusy, runtimeError, loadRuntime,
  };
}
