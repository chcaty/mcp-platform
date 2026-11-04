import type { components } from "../../generated/manager-api";
import type { RepositoryView, ServiceCatalogEntry } from "../../model";

export type AuthorizationPermission = components["schemas"]["AuthorizationCodePermission"];
export type ModelAuthorization = components["schemas"]["AuthorizationCodeRecord"];
export type CreatedAuthorization = components["schemas"]["AuthorizationCodeCreated"];
export type ManagementMcpStatus = components["schemas"]["AuthorizationCodeStatus"];
export type McpOption = { id: string; label: string };

export const permissionLabels: Record<AuthorizationPermission, string> = { deploy: "部署 MCP", publish: "发布 MCP" };

/** Repository declarations include MCPs which have not been deployed yet. */
export function authorizationMcpOptions(catalog: ServiceCatalogEntry[], repositories: RepositoryView[]): McpOption[] {
  const options = new Map<string, McpOption>();
  for (const entry of catalog) {
    const sources = entry.origins.flatMap((origin) => origin.type === "repository" || origin.type === "deployment" ? [origin.mcpId] : []);
    for (const id of sources.length ? sources : [entry.id]) options.set(id, { id, label: entry.displayName || id });
  }
  for (const repository of repositories) {
    for (const mcp of repository.checkout?.mcps ?? []) options.set(mcp.id, { id: mcp.id, label: mcp.displayName || mcp.id });
  }
  return [...options.values()].sort((left, right) => left.id.localeCompare(right.id));
}
