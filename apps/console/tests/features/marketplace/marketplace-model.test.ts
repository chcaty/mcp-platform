import { describe, expect, it } from "vitest";
import { documentationHref, marketplacePath } from "../../../src/features/marketplace/model";
import { marketEntryQuery } from "../../../src/features/marketplace/marketplace-queries";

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
