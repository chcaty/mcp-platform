import { useCallback, useMemo, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ApiError, apiErrorMessage, type ApiClient } from "../../api";
import { useManagementScope } from "../../app/management-queries";
import { ACTIVE_RUNTIME_POLL_MS, IDLE_RUNTIME_POLL_MS,
  buildHistoryQuery, deploymentHistoryQuery, buildPollInterval, deploymentPollInterval, repositoryKeys, repositoryOverviewQuery } from "./repository-queries";

export { BUILD_PAGE_SIZE, DEPLOYMENT_PAGE_SIZE } from "./repository-queries";

/** The overview and each history page have independent Console queries. */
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
  const builds = useQuery({ ...buildHistoryQuery(api, scope, repoId, buildPage), refetchInterval: (query) => live ? false : buildPollInterval(query.state.data, summary.data?.hasActiveJobs), refetchOnWindowFocus: !live });
  const deployments = useQuery({ ...deploymentHistoryQuery(api, scope, repoId, deploymentPage), refetchInterval: (query) => live ? false : deploymentPollInterval(query.state.data, summary.data?.hasActiveJobs), refetchOnWindowFocus: !live });

  const accessError = [summary.error, builds.error, deployments.error]
    .find((reason) => reason instanceof ApiError && [401, 403, 404].includes(reason.status));
  const blocked = Boolean(accessError);

  const overview = blocked ? undefined : summary.data ?? undefined;
  const visibleBuilds = useMemo(() => blocked ? [] : builds.data?.filter((job) => job.repoId === repoId) ?? [], [blocked, builds.data, repoId]);
  const visibleDeployments = useMemo(() => blocked ? [] : deployments.data?.filter((item) => item.repoId === repoId) ?? [], [blocked, deployments.data, repoId]);
  const reason = accessError ?? summary.error ?? builds.error ?? deployments.error;
  const runtimeError = reason ? apiErrorMessage(reason) : undefined;
  // A background refresh with equal JSON keeps the shared object identity and
  // does not toggle page controls or replace a user's current interaction.
  const runtimeBusy = Boolean(repoId) && (summary.isLoading || builds.isLoading || deployments.isLoading);
  const buildsLoaded = !blocked && builds.data !== undefined;
  const deploymentsLoaded = !blocked && deployments.data !== undefined;
  const loadRuntime = useCallback(async () => {
    if (repoId) await client.invalidateQueries({ queryKey: repositoryKeys.all(scope, repoId) });
  }, [client, scope, repoId]);

  return {
    overview, visibleBuilds, visibleDeployments,
    overviewUnavailable: !blocked && summary.isSuccess && summary.data === null,
    canManage: Boolean(overview) && !reason,
    buildPage, deploymentPage,
    setBuildPage: (page: number) => setBuildPaging({ repoId, page }),
    setDeploymentPage: (page: number) => setDeploymentPaging({ repoId, page }),
    runtimeBusy, buildsLoaded, deploymentsLoaded, runtimeError, loadRuntime,
  };
}
