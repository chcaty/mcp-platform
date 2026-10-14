import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { ConsoleSidebar } from "../src/components/console-sidebar";

describe("management and Playground identities", () => {
  it("renders the platform account and simulated MCP user as separate controls", () => {
    const html = renderToStaticMarkup(React.createElement(ConsoleSidebar, {
      section: "servers",
      servers: [],
      catalogEntries: [],
      query: "",
      repos: [],
      filteredRepos: [],
      repoQuery: "",
      onSectionChange: () => undefined,
      onSelectServer: () => undefined,
      onQueryChange: () => undefined,
      onSelectRepo: () => undefined,
      onRepoQueryChange: () => undefined,
      simulatedUser: {
        subject: "mcp-user-1",
        username: "simulated-alice",
        groups: [],
        roles: [],
      },
      onOpenSimulation: () => undefined,
      isAdmin: true,
      platformUsername: "platform-admin",
      platformRole: "admin",
      onLogout: () => undefined,
    }));

    expect(html).toContain("平台账号");
    expect(html).toContain("platform-admin");
    expect(html).toContain("Playground 模拟用户");
    expect(html).toContain("simulated-alice");
    expect(html).toContain("不影响平台账号权限");
    const navigation = html.match(/<nav\b[^>]*>(.*?)<\/nav>/)?.[1];
    expect(navigation).toContain("设置");
    expect(navigation).not.toContain("账号");
  });
});
