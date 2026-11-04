import { queryOptions, type QueryClient } from "@tanstack/react-query";
import type { ApiClient, ToolPublication } from "../../model";

export const publicationKey = (scope: string) => ["management", scope, "tool-publications"] as const;

export function publicationsQuery(api: ApiClient, scope: string) {
  return queryOptions({
    queryKey: publicationKey(scope),
    queryFn: ({ signal }) => api<ToolPublication[]>("/api/tool-publications", { signal }),
  });
}

/** An accepted write wins over older list reads, only while its owner is current. */
export async function updatePublicationCache(client: QueryClient, scope: string, update: (items: ToolPublication[]) => ToolPublication[], current: () => boolean): Promise<boolean> {
  if (!current()) return false;
  const queryKey = publicationKey(scope);
  await client.cancelQueries({ queryKey });
  if (!current()) return false;
  client.setQueryData<ToolPublication[]>(queryKey, (items = []) => update(items));
  return true;
}
