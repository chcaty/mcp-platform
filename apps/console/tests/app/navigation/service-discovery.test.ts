import { describe, expect, it } from "vitest";
import type { ServerSnapshot, ServiceCatalogEntry } from "../../../src/model";
import { matchesServiceQuery, matchesServiceSource, serviceItems, serviceSourceOptions } from "../../../src/app/navigation/service-discovery";

describe("service discovery in the sidebar", () => {
  const catalog = [
    { id: "finance", displayName: "财务服务", origins: [{ type: "repository", repoId: "business", mcpId: "finance", subdir: "." }],
      capabilities: { tools: [{ name: "invoice_lookup", title: "查询发票" }], resources: [], prompts: [] } },
    { id: "weather", displayName: "天气服务", origins: [{ type: "external", transport: "http", target: "https://example.test/mcp" }],
      capabilities: { tools: [], resources: [], prompts: [] } },
  ] as unknown as ServiceCatalogEntry[];

  it("finds capabilities and repository IDs as well as service names", () => {
    const items = serviceItems([] as ServerSnapshot[], catalog);
    expect(items.filter((item) => matchesServiceQuery(item, "invoice_lookup")).map((item) => item.id)).toEqual(["finance"]);
    expect(items.filter((item) => matchesServiceQuery(item, "business 发票")).map((item) => item.id)).toEqual(["finance"]);
    expect(items.filter((item) => matchesServiceQuery(item, "天气")).map((item) => item.id)).toEqual(["weather"]);
  });

  it("offers only present sources and scopes repository results", () => {
    const items = serviceItems([], catalog);
    expect(serviceSourceOptions(items)).toContainEqual({ value: "repo:business", label: "仓库 · business" });
    expect(serviceSourceOptions(items)).toContainEqual({ value: "external", label: "外部接入" });
    expect(serviceSourceOptions(serviceItems([], [...catalog, { ...catalog[0]!, id: "mystery",
      origins: [{ type: "unknown" }] }]))).toContainEqual({ value: "other", label: "其他来源" });
    expect(items.filter((item) => matchesServiceSource(item, "repo:business")).map((item) => item.id)).toEqual(["finance"]);
    expect(items.filter((item) => matchesServiceSource(item, "external")).map((item) => item.id)).toEqual(["weather"]);
  });
});
