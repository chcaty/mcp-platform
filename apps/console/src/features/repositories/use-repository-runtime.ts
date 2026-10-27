import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { ApiError, apiErrorMessage, type ApiClient } from "../../api";
import { createSelectionRequests } from "../../lib/selection-requests";
import type { BuildJob, Deployment, RepositoryRuntime } from "../../model";

export const BUILD_PAGE_SIZE = 50;
export const DEPLOYMENT_PAGE_SIZE = 100;

/** Keep the current repository overview fresh while history pages move independently. */
export function useRepositoryRuntime(api: ApiClient, repoId?: string) {
  const [builds, setBuilds] = useState<BuildJob[]>([]);
  const [deployments, setDeployments] = useState<Deployment[]>([]);
  const [runtime, setRuntime] = useState<RepositoryRuntime>();
  const overview = runtime?.repoId === repoId ? runtime : undefined;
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
        const summary = api<RepositoryRuntime>(`/api/repositories/${encodeURIComponent(repoId)}/runtime`, { signal: controller.signal })
          .catch((reason: unknown) => { if (reason instanceof ApiError && reason.status === 404 && reason.message !== "Unknown repository") return undefined; throw reason; });
        const [nextOverview, jobPage, instancePage] = await Promise.all([
          summary,
          api<BuildJob[]>(`/api/builds?${query(BUILD_PAGE_SIZE, buildPage)}`, { signal: controller.signal }),
          api<Deployment[]>(`/api/deployments?${query(DEPLOYMENT_PAGE_SIZE, deploymentPage)}`, { signal: controller.signal }),
        ]);
        // Legacy Managers lack the summary route. Keep a bounded compatibility
        // window while their independent history pages are being browsed.
        const [jobs, instances]: [BuildJob[], Deployment[]] = nextOverview ? [
          [...new Map(nextOverview.services.flatMap((service) => [service.latestBuild, service.currentBuild, service.deployedBuild])
            .filter((job): job is BuildJob => Boolean(job)).map((job) => [job.id, job])).values()],
          nextOverview.services.flatMap((service) => service.deployment ? [service.deployment] : []),
        ] : await Promise.all([
          buildPage === 0 ? jobPage : api<BuildJob[]>(`/api/builds?${query(BUILD_PAGE_SIZE, 0)}`, { signal: controller.signal }),
          deploymentPage === 0 ? instancePage : api<Deployment[]>(`/api/deployments?${query(DEPLOYMENT_PAGE_SIZE, 0)}`, { signal: controller.signal }),
        ]);
        if (!isCurrent()) return;
        setRuntime(nextOverview);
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

  const hasActiveRuntime = overview?.hasActiveJobs ?? (builds.some((job) => ["queued", "cloning", "building", "pushing"].includes(job.phase)) || deployments.some((item) => item.state === "starting"));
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

  const repoBuilds = useMemo(() => {
    const scoped = builds.filter((job) => job.repoId === repoId);
    return overview ? scoped : scoped.slice(0, BUILD_PAGE_SIZE);
  }, [builds, repoId, overview]);
  const repoDeployments = useMemo(() => deployments.filter((item) => item.repoId === repoId), [deployments, repoId]);
  const visibleBuilds = buildHistory.filter((item) => item.repoId === repoId);
  const visibleDeployments = deploymentHistory.filter((item) => item.repoId === repoId);
  const buildsComplete = runtimeRepo === repoId && !runtimeError && (Boolean(overview) || repoBuilds.length < BUILD_PAGE_SIZE);
  const deploymentsComplete = runtimeRepo === repoId && !runtimeError && (Boolean(overview) || repoDeployments.length < DEPLOYMENT_PAGE_SIZE);
  return {
    overview,
    repoBuilds, repoDeployments, visibleBuilds, visibleDeployments,
    buildsComplete, deploymentsComplete, buildPage, deploymentPage,
    setBuildPage: (page: number) => setBuildPaging({ repoId, page }),
    setDeploymentPage: (page: number) => setDeploymentPaging({ repoId, page }),
    runtimeBusy, runtimeError, loadRuntime,
  };
}
