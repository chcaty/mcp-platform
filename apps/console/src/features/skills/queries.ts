import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../../api";
import type { SkillDetail, SkillFileContent, SkillList } from "../../model";

export const skillKeys = {
  all: (scope: string) => ["management", scope, "skills"] as const,
};

export function skillsQuery(api: ApiClient, scope: string, query: string, repoId: string, page: number) {
  const params = new URLSearchParams({ q: query, repoId, offset: String(page * 24), limit: "24" });
  return queryOptions({
    queryKey: [...skillKeys.all(scope), "list", query, repoId, page],
    queryFn: ({ signal }) => api<SkillList>(`/api/skills?${params}`, { signal }),
    staleTime: 0,
  });
}

export function skillQuery(api: ApiClient, scope: string, id: string) {
  return queryOptions({
    queryKey: [...skillKeys.all(scope), id],
    queryFn: ({ signal }) => api<SkillDetail>(`/api/skills/${encodeURIComponent(id)}`, { signal }),
    staleTime: 0,
  });
}

export function skillFileQuery(api: ApiClient, scope: string, id: string, commit: string, path: string) {
  const params = new URLSearchParams({ commit, path });
  return queryOptions({
    queryKey: [...skillKeys.all(scope), id, commit, path],
    queryFn: ({ signal }) => api<SkillFileContent>(`/api/skills/${encodeURIComponent(id)}/file?${params}`, { signal }),
    staleTime: Infinity,
  });
}
