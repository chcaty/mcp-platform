import type { PlatformMode, ServerSnapshot, ToolPublication, ToolPublicationDraftBinding } from "../../model";
import { isAppOnlyTool } from "../../lib/mcp-capabilities";

export type PublicationForm = {
  id: string;
  displayName: string;
  description: string;
  enabled: boolean;
  draft: ToolPublicationDraftBinding[];
};

export const blankForm = (): PublicationForm => ({ id: "", displayName: "", description: "", enabled: true, draft: [] });

export function isAppOnlyBinding(binding: ToolPublicationDraftBinding, servers: ServerSnapshot[]): boolean {
  const source = servers.find((server) => server.id === binding.sourceServerId);
  const tool = source?.tools.find((candidate) => candidate.name === binding.sourceToolName);
  return Boolean(tool && isAppOnlyTool(tool));
}

export function toForm(publication: ToolPublication): PublicationForm {
  return {
    id: publication.id,
    displayName: publication.displayName,
    description: publication.description ?? "",
    enabled: publication.enabled,
    draft: structuredClone(publication.draft),
  };
}

export function hasUnpublishedDraftChanges(publication: ToolPublication): boolean {
  if (!publication.activeRevision) return false;
  const signature = (binding: ToolPublicationDraftBinding) => JSON.stringify([
    binding.sourceServerId, binding.sourceToolName, binding.exposedName, binding.title ?? "", binding.description ?? "",
  ]);
  const draft = publication.draft.map(signature).sort();
  const active = publication.activeRevision.tools.map(signature).sort();
  return draft.length !== active.length || draft.some((binding, index) => binding !== active[index]);
}

export function publicationAddress(publication: ToolPublication, platformMode?: PlatformMode): string {
  const base = platformMode?.gatewayPublicBaseUrl ?? platformMode?.gatewayClusterUrl;
  const path = `/mcp/publish/${encodeURIComponent(publication.id)}`;
  return base ? `${base.replace(/\/+$/, "")}${path}` : path;
}
