export type ConsoleSection = "servers" | "marketplace" | "publications" | "repositories" | "observability" | "settings";
export type ServiceTab = "app" | "tools" | "resources" | "prompts" | "declarations" | "connection";

export interface ConsoleLocation {
  section: ConsoleSection;
  serviceId?: string;
  tab?: ServiceTab;
  repoId?: string;
  mcpId?: string;
  marketKind?: "mcp" | "skill";
  skillId?: string;
}

const sections: readonly string[] = ["servers", "marketplace", "publications", "repositories", "observability", "settings"];
const serviceTabs: readonly string[] = ["app", "tools", "resources", "prompts", "declarations", "connection"];

export function parseConsoleLocation(search: string): ConsoleLocation {
  const params = new URLSearchParams(search);
  const rawSection = params.get("section") ?? "servers";
  const section = (sections.includes(rawSection) ? rawSection : "servers") as ConsoleSection;
  const serviceId = section === "servers" ? params.get("service") || undefined : undefined;
  const tab = params.get("tab");
  return {
    section,
    serviceId,
    tab: serviceId && tab && serviceTabs.includes(tab) ? tab as ServiceTab : undefined,
    repoId: section === "repositories" ? params.get("repo") || undefined : undefined,
    ...(section === "marketplace" && params.get("kind") === "skill" ? { marketKind: "skill" as const, skillId: params.get("skill") || undefined } : {}),
    ...(section === "marketplace" && params.get("mcp") ? { mcpId: params.get("mcp")! } : {}),
  };
}

export function formatConsoleLocation({ section, serviceId, tab, repoId, mcpId, marketKind, skillId }: ConsoleLocation): string {
  const params = new URLSearchParams();
  if (section !== "servers") params.set("section", section);
  if (section === "servers" && serviceId) {
    params.set("service", serviceId);
    if (tab) params.set("tab", tab);
  }
  if (section === "repositories" && repoId) params.set("repo", repoId);
  if (section === "marketplace" && marketKind === "skill") {
    params.set("kind", "skill");
    if (skillId) params.set("skill", skillId);
  }
  if (section === "marketplace" && marketKind !== "skill" && mcpId) params.set("mcp", mcpId);
  const search = params.toString();
  return search ? `?${search}` : "";
}

/** Defaults and tab changes replace the entry; explicit section/selection changes can be revisited. */
export function shouldReplaceHistory(current: ConsoleLocation, next: ConsoleLocation): boolean {
  if (current.section !== next.section) return false;
  if (current.section === "marketplace") return current.marketKind === next.marketKind && current.mcpId === next.mcpId && current.skillId === next.skillId;
  const selection = (location: ConsoleLocation) => location.section === "servers" ? location.serviceId
    : location.section === "repositories" ? location.repoId : undefined;
  return !selection(current) || !selection(next) || selection(current) === selection(next);
}
