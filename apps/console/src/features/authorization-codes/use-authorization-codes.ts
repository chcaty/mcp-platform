import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiErrorMessage, type ApiClient } from "../../api";
import { useManagementScope } from "../../app/management-queries";
import type { RepositoryView, ServiceCatalogEntry } from "../../model";
import { authorizationMcpOptions, type ManagementMcpStatus, type ModelAuthorization } from "./model";

/** Keep reads and writes in the same management cache; raw codes stay in the creation dialog. */
export function useAuthorizationCodes(api: ApiClient, repositoriesEnabled: boolean, creating: boolean) {
  const scope = useManagementScope();
  const client = useQueryClient();
  const recordsKey = ["management", scope, "authorization-codes", "records"] as const;
  const records = useQuery({
    queryKey: recordsKey,
    queryFn: ({ signal }) => api<ModelAuthorization[]>("/api/authorization-codes", { signal }),
  });
  const status = useQuery({
    queryKey: ["management", scope, "authorization-codes", "status"],
    queryFn: ({ signal }) => api<ManagementMcpStatus>("/api/authorization-codes/status", { signal }),
  });
  const options = useQuery({
    queryKey: ["management", scope, "authorization-codes", "options", repositoriesEnabled],
    enabled: creating,
    queryFn: async ({ signal }) => {
      const [catalog, repositories] = await Promise.allSettled([
        api<ServiceCatalogEntry[]>("/api/service-catalog", { signal }),
        repositoriesEnabled ? api<RepositoryView[]>("/api/repositories", { signal }) : Promise.resolve([] as RepositoryView[]),
      ]);
      const failure = [catalog, repositories].find((result) => result.status === "rejected");
      return {
        items: authorizationMcpOptions(catalog.status === "fulfilled" ? catalog.value : [], repositories.status === "fulfilled" ? repositories.value : []),
        error: failure?.status === "rejected" ? `读取 MCP 范围失败：${apiErrorMessage(failure.reason)}` : undefined,
      };
    },
  });
  const write = useMutation({
    mutationFn: ({ action, item }: { action: "toggle" | "remove"; item: ModelAuthorization }) => api(`/api/authorization-codes/${encodeURIComponent(item.id)}`, action === "remove"
      ? { method: "DELETE" }
      : { method: "PUT", body: JSON.stringify({ enabled: !item.enabled }) }),
    onSuccess: async (_, { action, item }) => {
      await client.cancelQueries({ queryKey: recordsKey });
      client.setQueryData<ModelAuthorization[]>(recordsKey, (previous = []) => action === "remove"
        ? previous.filter((record) => record.id !== item.id)
        : previous.map((record) => record.id === item.id ? { ...record, enabled: !item.enabled } : record));
      await client.invalidateQueries({ queryKey: recordsKey });
    },
  });
  const addCreated = (record: ModelAuthorization) => {
    // Cancel an older list before inserting: a late pre-create read must not erase it.
    void client.cancelQueries({ queryKey: recordsKey });
    client.setQueryData<ModelAuthorization[]>(recordsKey, (previous = []) => [record, ...previous.filter((item) => item.id !== record.id)]);
    void client.invalidateQueries({ queryKey: recordsKey });
  };
  const refresh = () => { void records.refetch(); void status.refetch(); };
  return { records, status, options, write, addCreated, refresh };
}
