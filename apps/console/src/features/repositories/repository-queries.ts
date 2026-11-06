import { queryOptions } from "@tanstack/react-query";
import { ApiError, type ApiClient } from "../../api";
import type { BuildJob, Deployment, RepositoryRuntime, RepositoryView } from "../../model";

export const BUILD_PAGE_SIZE = 50;
export const DEPLOYMENT_PAGE_SIZE = 100;
export const ACTIVE_RUNTIME_POLL_MS = 2_500;
export const IDLE_RUNTIME_POLL_MS = 12_000;

export function buildPollInterval(jobs: BuildJob[] | undefined, active = false): number {
  return active || jobs?.some((job) => ["queued", "cloning", "building", "pushing", "canceling"].includes(job.phase)) ? ACTIVE_RUNTIME_POLL_MS : IDLE_RUNTIME_POLL_MS;
}

export function deploymentPollInterval(items: Deployment[] | undefined, active = false): number {
  return active || items?.some((item) => item.state === "starting") ? ACTIVE_RUNTIME_POLL_MS : IDLE_RUNTIME_POLL_MS;
}

export const repositoryKeys = {
  list: (scope: string) => ["management", scope, "repositories"] as const,
  all: (scope: string, repoId: string) => ["management", scope, "repository", repoId] as const,
  overview: (scope: string, repoId: string) => [...repositoryKeys.all(scope, repoId), "runtime"] as const,
  builds: (scope: string, repoId: string, page: number) => [...repositoryKeys.all(scope, repoId), "builds", page] as const,
  deployments: (scope: string, repoId: string, page: number) => [...repositoryKeys.all(scope, repoId), "deployments", page] as const,
};

export function repositoryListQuery(api: ApiClient, scope: string) {
  return queryOptions({
    queryKey: repositoryKeys.list(scope),
    queryFn: ({ signal }) => api<RepositoryView[]>("/api/repositories", { signal }),
    staleTime: 0,
  });
}

export function repositoryOverviewQuery(api: ApiClient, scope: string, repoId: string) {
  return queryOptions({
    queryKey: repositoryKeys.overview(scope, repoId),
    enabled: Boolean(repoId),
    queryFn: async ({ signal }): Promise<RepositoryRuntime | null> => {
      try { return await api<RepositoryRuntime>(`/api/repositories/${encodeURIComponent(repoId)}/runtime`, { signal }); }
      catch (reason) {
        if (reason instanceof ApiError && reason.status === 404 && ["Unknown route", "Not found"].includes(reason.message)) return null;
        throw reason;
      }
    },
  });
}

function historyPath(kind: "builds" | "deployments", repoId: string, page: number, limit: number): string {
  return `/api/${kind}?repoId=${encodeURIComponent(repoId)}&limit=${limit}&offset=${page * limit}`;
}

export function buildHistoryQuery(api: ApiClient, scope: string, repoId: string, page: number) {
  return queryOptions({
    queryKey: repositoryKeys.builds(scope, repoId, page),
    enabled: Boolean(repoId),
    queryFn: ({ signal }) => api<BuildJob[]>(historyPath("builds", repoId, page, BUILD_PAGE_SIZE), { signal }),
  });
}

export function deploymentHistoryQuery(api: ApiClient, scope: string, repoId: string, page: number) {
  return queryOptions({
    queryKey: repositoryKeys.deployments(scope, repoId, page),
    enabled: Boolean(repoId),
    queryFn: ({ signal }) => api<Deployment[]>(historyPath("deployments", repoId, page, DEPLOYMENT_PAGE_SIZE), { signal }),
  });
}
