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

export function visiblePublicationDraft(draft: ToolPublicationDraftBinding[], servers: ServerSnapshot[]): ToolPublicationDraftBinding[] {
  return draft.filter((binding) => {
    const source = servers.find((server) => server.id === binding.sourceServerId);
    const tool = source?.tools.find((candidate) => candidate.name === binding.sourceToolName);
    return !tool || !isAppOnlyTool(tool);
  });
}

export function toForm(publication: ToolPublication, servers: ServerSnapshot[]): PublicationForm {
  return {
    id: publication.id,
    displayName: publication.displayName,
    description: publication.description ?? "",
    enabled: publication.enabled,
    draft: structuredClone(visiblePublicationDraft(publication.draft, servers)),
  };
}

export function publicationAddress(publication: ToolPublication, platformMode?: PlatformMode): string {
  const base = platformMode?.gatewayPublicBaseUrl ?? platformMode?.gatewayClusterUrl;
  const path = `/mcp/publish/${encodeURIComponent(publication.id)}`;
  return base ? `${base.replace(/\/+$/, "")}${path}` : path;
}
