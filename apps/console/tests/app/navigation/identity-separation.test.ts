import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { ConsoleSidebar } from "../../../src/app/navigation/console-sidebar";
import type { PlatformMode } from "../../../src/model";

const gitMode: PlatformMode = {
  mode: "git", detectedBy: "explicit", localSourcesEnabled: false, runtimeControlEnabled: true,
  capabilities: { localSupervisor: false, sourceDiscovery: false, repositories: true, builds: true, deployments: true, pipelines: true, runtimeInfrastructure: true },
};

describe("Console navigation and Playground identity", () => {
  it("opens management without an account and keeps simulated identity out of global navigation", () => {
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
      onManageRepositories: () => undefined,
    }));

    expect(html).not.toContain("平台管理员");
    expect(html).not.toContain("项目账号");
    expect(html).not.toContain("退出平台账号");
    expect(html).not.toContain("模拟用户");
    const navigation = html.match(/<nav\b[^>]*>(.*?)<\/nav>/)?.[1];
    expect(navigation).toContain("设置");
    expect(navigation).toContain("市场");
    expect(navigation).toContain("工具组合");
    expect(navigation).toContain("调用观测");
    expect(navigation).not.toContain("账号");
  });

  it("shows repository settings in Git mode", () => {
    const props = {
      section: "repositories" as const,
      platformMode: gitMode,
      servers: [], catalogEntries: [], query: "", repos: [], filteredRepos: [], repoQuery: "",
      onSectionChange: () => undefined,
      onSelectServer: () => undefined,
      onQueryChange: () => undefined,
      onSelectRepo: () => undefined,
      onRepoQueryChange: () => undefined,
      onManageRepositories: () => undefined,
    };
    const html = renderToStaticMarkup(React.createElement(ConsoleSidebar, props));
    expect(html).toContain("仓库接入设置");
  });
});
