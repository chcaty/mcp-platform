import type { ServerSnapshot, ServiceCatalogEntry } from "../../model";

export interface ServiceItem {
  id: string;
  displayName: string;
  live?: ServerSnapshot;
  catalog?: ServiceCatalogEntry;
  searchText: string;
}

export type ServiceFilter = "all" | "online" | "error";

/** Catalog failures override a usable old connection; otherwise the live state wins. */
export function serviceItemState(item: ServiceItem): string {
  const observed = item.catalog?.observedState;
  return observed === "error" || observed === "degraded"
    ? observed : item.live?.status ?? observed ?? "disabled";
}

/** Deliberate stops and disabled entries are lifecycle states, not failures. */
function isServiceAbnormal(item: ServiceItem): boolean {
  const state = serviceItemState(item);
  return Boolean(item.catalog?.conflicts.length) || state === "error" || state === "degraded";
}

export function matchesServiceStatus(item: ServiceItem, filter: ServiceFilter): boolean {
  if (filter === "all") return true;
  if (filter === "error") return isServiceAbnormal(item);
  return !isServiceAbnormal(item) && serviceItemState(item) === "connected";
}

function searchableText(item: Omit<ServiceItem, "searchText">): string {
  const live = item.live;
  const catalog = item.catalog?.capabilities;
  const words = [item.id, item.displayName,
    ...(item.catalog?.origins.flatMap((origin) => "repoId" in origin ? [origin.repoId] : []) ?? []),
    ...[...(live?.tools ?? []), ...(catalog?.tools ?? [])].flatMap((tool) => [tool.name, tool.title, tool.description]),
    ...[...(live?.resources ?? []), ...(catalog?.resources ?? [])].flatMap((resource) =>
      [resource.uri, resource.name, resource.title, resource.description]),
    ...[...(live?.prompts ?? []), ...(catalog?.prompts ?? [])].flatMap((prompt) =>
      [prompt.name, prompt.title, prompt.description]),
  ];
  return words.filter((word): word is string => typeof word === "string").join(" ").normalize("NFKC").toLocaleLowerCase();
}

export function serviceItems(servers: ServerSnapshot[], catalogEntries: ServiceCatalogEntry[]): ServiceItem[] {
  const liveById = new Map(servers.map((server) => [server.id, server]));
  const catalogById = new Map(catalogEntries.map((entry) => [entry.id, entry]));
  return [
    ...catalogEntries.map((catalog) => ({ id: catalog.id, displayName: catalog.displayName,
      live: liveById.get(catalog.id), catalog })),
    ...servers.filter((server) => !catalogById.has(server.id)).map((server) =>
      ({ id: server.id, displayName: server.config.displayName, live: server })),
  ].map((item) => ({ ...item, searchText: searchableText(item) }))
    .sort((left, right) => left.displayName.localeCompare(right.displayName, "zh-CN"));
}

export function matchesServiceQuery(item: ServiceItem, query: string): boolean {
  const tokens = query.trim().normalize("NFKC").toLocaleLowerCase().split(/\s+/).filter(Boolean);
  return tokens.every((token) => item.searchText.includes(token));
}

export function matchesServiceSource(item: ServiceItem, source: string): boolean {
  if (source === "all") return true;
  const origins = item.catalog?.origins ?? [];
  if (source.startsWith("repo:")) return origins.some((origin) =>
    "repoId" in origin && origin.repoId === source.slice(5));
  if (source === "other") return origins.length === 0 || origins.some((origin) => origin.type === "unknown");
  return origins.some((origin) => origin.type === source);
}

export function serviceSourceOptions(items: ServiceItem[]): Array<{ value: string; label: string }> {
  const repoIds = new Set<string>();
  const origins = new Set<string>();
  for (const item of items) {
    if (!item.catalog?.origins.length) origins.add("other");
    for (const origin of item.catalog?.origins ?? []) {
      if ("repoId" in origin && origin.repoId) repoIds.add(origin.repoId);
      if (origin.type === "unknown") origins.add("other");
      else if (origin.type !== "repository" && origin.type !== "deployment") origins.add(origin.type);
    }
  }
  const options = [{ value: "all", label: "全部来源" },
    ...[...repoIds].sort((a, b) => a.localeCompare(b, "zh-CN"))
      .map((id) => ({ value: `repo:${id}`, label: `仓库 · ${id}` }))];
  for (const [value, label] of [["external", "外部接入"], ["local", "本地源码"],
    ["registry", "Registry"], ["other", "其他来源"]] as const) {
    if (origins.has(value)) options.push({ value, label });
  }
  return options;
}
