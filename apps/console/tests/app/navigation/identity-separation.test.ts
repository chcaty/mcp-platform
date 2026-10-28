import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { ConsoleSidebar } from "../../../src/app/navigation/console-sidebar";
import type { PlatformMode } from "../../../src/model";

const gitMode: PlatformMode = {
  mode: "git", detectedBy: "explicit", localSourcesEnabled: false, runtimeControlEnabled: true,
  capabilities: { localSupervisor: false, sourceDiscovery: false, repositories: true, builds: true, deployments: true, pipelines: true, runtimeInfrastructure: true },
};

describe("management and Playground identities", () => {
  it("keeps the platform account in global navigation and the simulated identity in the Playground context", () => {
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
      isAdmin: true,
      platformUsername: "platform-admin",
      platformRole: "admin",
      onLogout: () => undefined,
    }));

    expect(html).toContain("平台管理员");
    expect(html).toContain("platform-admin");
    expect(html).not.toContain("模拟用户");
    const navigation = html.match(/<nav\b[^>]*>(.*?)<\/nav>/)?.[1];
    expect(navigation).toContain("设置");
    expect(navigation).not.toContain("账号");
  });

  it("shows repository settings only to platform administrators in Git mode", () => {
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
      platformUsername: "user",
      platformRole: "project" as const,
      onLogout: () => undefined,
    };
    const project = renderToStaticMarkup(React.createElement(ConsoleSidebar, { ...props, isAdmin: false }));
    const admin = renderToStaticMarkup(React.createElement(ConsoleSidebar, { ...props, isAdmin: true }));
    expect(project).not.toContain("仓库接入设置");
    expect(admin).toContain("仓库接入设置");

    const projectServices = renderToStaticMarkup(React.createElement(ConsoleSidebar, { ...props, section: "servers", isAdmin: false }));
    const adminServices = renderToStaticMarkup(React.createElement(ConsoleSidebar, { ...props, section: "servers", isAdmin: true }));
    expect(projectServices).not.toContain("服务接入设置");
    expect(adminServices).toContain("服务接入设置");
  });
});
