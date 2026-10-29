import type { MarketEntry, MarketplaceList, PlatformMode } from "../../../src/model";

export function marketEntry(overrides: Partial<MarketEntry> = {}): MarketEntry {
  return {
    id: "repository:finance:invoice", mcpId: "invoice", displayName: "发票查询",
    metadata: { description: "按发票编号查询业务记录。", categories: ["财务"], tags: ["发票"], maintainer: "财务团队", documentationUrl: "https://docs.example.com/invoice", setupInstructions: "配置业务系统访问凭据。" },
    origins: [{ type: "repository", repoId: "finance", mcpId: "invoice", subdir: "services/invoice", commit: "source-commit" }],
    serviceIds: [], instances: [], deploymentCount: 0, observedState: "discovered",
    capabilities: { known: false, tools: 0, resources: 0, prompts: 0 }, conflicts: [], ...overrides,
  };
}

export function marketList(items = [marketEntry()], overrides: Partial<MarketplaceList> = {}): MarketplaceList {
  return { items, total: items.length, offset: 0, limit: 24, categories: ["财务"], sources: ["repository", "local", "external"], ...overrides };
}

export const gitMode = { capabilities: { repositories: true } } as PlatformMode;
