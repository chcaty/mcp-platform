import { useCallback, useEffect, useMemo, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ApiError, apiErrorMessage, type ApiClient } from "../../api";
import { useManagementScope } from "../../app/management-queries";
import type { BuildJob } from "../../model";
import { ACTIVE_RUNTIME_POLL_MS, IDLE_RUNTIME_POLL_MS, BUILD_PAGE_SIZE, DEPLOYMENT_PAGE_SIZE,
  buildHistoryQuery, deploymentHistoryQuery, buildPollInterval, deploymentPollInterval, repositoryKeys, repositoryOverviewQuery } from "./repository-queries";

export { BUILD_PAGE_SIZE, DEPLOYMENT_PAGE_SIZE } from "./repository-queries";

/** The overview and each history page have independent, account-scoped queries. */
export function useRepositoryRuntime(api: ApiClient, repoId = "", live = false) {
  const scope = useManagementScope();
  const client = useQueryClient();
  const [buildPaging, setBuildPaging] = useState({ repoId, page: 0 });
  const [deploymentPaging, setDeploymentPaging] = useState({ repoId, page: 0 });
  const buildPage = buildPaging.repoId === repoId ? buildPaging.page : 0;
  const deploymentPage = deploymentPaging.repoId === repoId ? deploymentPaging.page : 0;

  const summary = useQuery({ ...repositoryOverviewQuery(api, scope, repoId),
    refetchInterval: (query) => live ? false : query.state.data?.hasActiveJobs ? ACTIVE_RUNTIME_POLL_MS : IDLE_RUNTIME_POLL_MS,
    refetchOnWindowFocus: !live,
  });
  const overview = summary.error instanceof ApiError && [401, 403, 404].includes(summary.error.status) ? undefined : summary.data ?? undefined;
  const legacy = summary.isSuccess && summary.data === null;
  const builds = useQuery({ ...buildHistoryQuery(api, scope, repoId, buildPage), refetchInterval: (query) => live ? false : buildPollInterval(query.state.data, overview?.hasActiveJobs), refetchOnWindowFocus: !live });
  const deployments = useQuery({ ...deploymentHistoryQuery(api, scope, repoId, deploymentPage), refetchInterval: (query) => live ? false : deploymentPollInterval(query.state.data, overview?.hasActiveJobs), refetchOnWindowFocus: !live });
  const latestBuilds = useQuery({ ...buildHistoryQuery(api, scope, repoId, 0), enabled: Boolean(repoId) && legacy && buildPage > 0, refetchInterval: (query) => live ? false : buildPollInterval(query.state.data, overview?.hasActiveJobs), refetchOnWindowFocus: !live });
  const latestDeployments = useQuery({ ...deploymentHistoryQuery(api, scope, repoId, 0), enabled: Boolean(repoId) && legacy && deploymentPage > 0, refetchInterval: (query) => live ? false : deploymentPollInterval(query.state.data, overview?.hasActiveJobs), refetchOnWindowFocus: !live });

  const accessError = [summary.error, builds.error, deployments.error,
    legacy && buildPage > 0 ? latestBuilds.error : null, legacy && deploymentPage > 0 ? latestDeployments.error : null]
    .find((reason) => reason instanceof ApiError && [401, 403, 404].includes(reason.status));
  const blocked = Boolean(accessError);
  useEffect(() => {
    if (accessError) window.dispatchEvent(new Event("mcp-platform-auth-changed"));
  }, [accessError]);

  const repoBuilds = useMemo(() => blocked ? [] : overview
    ? [...new Map(overview.services.flatMap((service) => [service.latestBuild, service.currentBuild, service.deployedBuild])
      .filter((job): job is BuildJob => Boolean(job)).map((job) => [job.id, job])).values()]
    : (buildPage === 0 ? builds.data : latestBuilds.data)?.filter((job) => job.repoId === repoId) ?? [],
  [blocked, overview, buildPage, builds.data, latestBuilds.data, repoId]);
  const repoDeployments = useMemo(() => blocked ? [] : overview
    ? overview.services.flatMap((service) => service.deployment ? [service.deployment] : [])
    : (deploymentPage === 0 ? deployments.data : latestDeployments.data)?.filter((item) => item.repoId === repoId) ?? [],
  [blocked, overview, deploymentPage, deployments.data, latestDeployments.data, repoId]);
  const visibleBuilds = useMemo(() => blocked ? [] : builds.data?.filter((job) => job.repoId === repoId) ?? [], [blocked, builds.data, repoId]);
  const visibleDeployments = useMemo(() => blocked ? [] : deployments.data?.filter((item) => item.repoId === repoId) ?? [], [blocked, deployments.data, repoId]);
  const reason = accessError ?? summary.error ?? builds.error ?? deployments.error ?? (legacy && (latestBuilds.error ?? latestDeployments.error));
  const runtimeError = reason ? apiErrorMessage(reason) : undefined;
  // A background refresh with equal JSON keeps the shared object identity and
  // does not toggle page controls or replace a user's current interaction.
  const runtimeBusy = Boolean(repoId) && (summary.isLoading || builds.isLoading || deployments.isLoading);
  const runtimeLoaded = !blocked && (Boolean(overview) || legacy && builds.data !== undefined && deployments.data !== undefined);
  const buildsLoaded = !blocked && builds.data !== undefined;
  const deploymentsLoaded = !blocked && deployments.data !== undefined;
  const loadRuntime = useCallback(async () => {
    if (repoId) await client.invalidateQueries({ queryKey: repositoryKeys.all(scope, repoId) });
  }, [client, scope, repoId]);

  return {
    overview: blocked ? undefined : overview, repoBuilds, repoDeployments, visibleBuilds, visibleDeployments,
    buildsComplete: !runtimeError && (Boolean(overview) || legacy && repoBuilds.length < BUILD_PAGE_SIZE),
    deploymentsComplete: !runtimeError && (Boolean(overview) || legacy && repoDeployments.length < DEPLOYMENT_PAGE_SIZE),
    buildPage, deploymentPage,
    setBuildPage: (page: number) => setBuildPaging({ repoId, page }),
    setDeploymentPage: (page: number) => setDeploymentPaging({ repoId, page }),
    runtimeBusy, runtimeLoaded, buildsLoaded, deploymentsLoaded, runtimeError, loadRuntime,
  };
}
