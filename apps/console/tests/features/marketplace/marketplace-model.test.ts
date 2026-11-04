import { describe, expect, it } from "vitest";
import { documentationHref, marketplacePath, marketServices, primaryUsageAction, serviceUsageActions, type MarketService } from "../../../src/features/marketplace/model";
import { marketEntryQuery } from "../../../src/features/marketplace/marketplace-queries";
import { marketEntry } from "./fixtures";

describe("Marketplace requests and public links", () => {
  it("sends search, facets and pagination to the Manager without treating the source key as an MCP ID", () => {
    const path = new URL(marketplacePath({ query: "  业务 / 财务?  ", category: "财务 & 审计", source: "repository", page: 2 }), "https://manager.test");
    expect(path.pathname).toBe("/api/marketplace");
    expect(Object.fromEntries(path.searchParams)).toEqual({ offset: "48", limit: "24", q: "业务 / 财务?", category: "财务 & 审计", source: "repository" });
    const query = marketEntryQuery(async () => { throw new Error("not called"); }, "console", "repo:finance/invoice?one");
    expect(query.queryKey.at(-1)).toBe("repo:finance/invoice?one");
  });

  it.each([undefined, "javascript:alert(1)", "data:text/html,hello", "/docs", "https://token:password@docs.example.com"])('keeps unsafe or incomplete documentation links inactive: %s', (value) => {
    expect(documentationHref(value)).toBeUndefined();
  });

  it("allows normal HTTP and HTTPS documentation links", () => {
    expect(documentationHref("https://docs.example.com/setup?q=one#install")).toBe("https://docs.example.com/setup?q=one#install");
    expect(documentationHref("http://docs.internal/setup")).toBe("http://docs.internal/setup");
  });
});

describe("Marketplace service usage", () => {
  const service: MarketService = { id: "invoice", observedState: "connected", capabilities: { known: true, tools: 4, apps: 1, playgroundTools: 1, resources: 1, prompts: 0 } };

  it("uses only each route's connected capability snapshot for App and tool navigation", () => {
    expect(serviceUsageActions(service)).toEqual([{ label: "打开 App", tab: "app" }, { label: "使用工具", tab: "tools" }]);
    expect(serviceUsageActions({ ...service, observedState: "error" })).toEqual([]);
    expect(serviceUsageActions({ ...service, capabilities: { ...service.capabilities, known: false } })).toEqual([]);
    expect(serviceUsageActions({ ...service, capabilities: { ...service.capabilities, playgroundTools: 0 } })).not.toContainEqual({ label: "使用工具", tab: "tools" });
  });

  it("does not choose an endpoint when a listing contains multiple existing routes", () => {
    expect(primaryUsageAction(marketEntry({ services: [service] }))?.service.id).toBe("invoice");
    expect(primaryUsageAction(marketEntry({ services: [service, { ...service, id: "invoice-dev" }] }))).toBeUndefined();
  });

  it("keeps legacy route navigation without attributing aggregate capabilities to a route", () => {
    const entry = marketEntry({ serviceIds: ["invoice"], capabilities: { known: true, tools: 9, apps: 3, playgroundTools: 2, resources: 1, prompts: 0 } });
    expect(marketServices(entry)[0]?.capabilities.known).toBe(false);
    expect(primaryUsageAction(entry)).toBeUndefined();
  });
});
