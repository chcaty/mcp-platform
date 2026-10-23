import { readFileSync } from "node:fs";
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { RepositoryDeployKeyPanel } from "../src/features/settings/repository-deploy-key";
import { SettingsView } from "../src/features/settings";
import type { PlatformMode, RepositorySshKeyResult, SshPublicKeyResult } from "../src/model";

const source = (relative: string) => readFileSync(new URL(relative, import.meta.url), "utf8");

const platformMode: PlatformMode = {
  mode: "git",
  detectedBy: "auto",
  localSourcesEnabled: false,
  runtimeControlEnabled: false,
  capabilities: {
    localSupervisor: false,
    sourceDiscovery: false,
    repositories: true,
    builds: true,
    deployments: true,
    pipelines: true,
    runtimeInfrastructure: false,
  },
};

/** What the user actually reads: markup and its attributes stripped away. */
const visibleText = (html: string): string => html.replace(/<[^>]*>/g, " ").replace(/\s+/g, " ").trim();

const key: RepositorySshKeyResult = {
  repoId: "my-mcps",
  secretRef: "/app/state/ssh/repos/my-mcps/id_ed25519",
  managed: true,
  publicKey: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIB2wGxKfQq0Zc0hF6hZ1pQ repo",
  created: true,
};

/** The platform-wide key a repository without one of its own is pulled with. */
const platformKey: SshPublicKeyResult = {
  secretRef: "/app/state/ssh/id_ed25519",
  managed: true,
  publicKey: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIPlatformWideDefaultKey platform",
};

const panel = (props: Partial<React.ComponentProps<typeof RepositoryDeployKeyPanel>> = {}) => renderToStaticMarkup(
  React.createElement(RepositoryDeployKeyPanel, {
    repoId: "", idValid: false, busy: false, copied: false,
    onGenerate: () => undefined, onCopy: () => undefined,
    ...props,
  }),
);

describe("Settings repository page", () => {
  it("drops the standalone SSH public key tab and keeps the Git repository tab", () => {
    const text = visibleText(renderToStaticMarkup(React.createElement(SettingsView, {
      platformMode,
      onOpenServices: () => undefined,
      onExternalServersChanged: () => undefined,
      onRepositoriesChanged: () => undefined,
    })));

    expect(text).toContain("Git 仓库");
    expect(text).toContain("账号与权限");
    // The platform-wide key page is gone; the per-repository key replaces it.
    expect(text).not.toContain("拉取仓库使用的公钥");
    expect(text).not.toContain("按指定私钥查看");
  });

  it("shows account management in local mode without a Git repository tab", () => {
    const html = renderToStaticMarkup(React.createElement(SettingsView, {
      platformMode: { ...platformMode, mode: "local", capabilities: { ...platformMode.capabilities, repositories: false } },
      onOpenServices: () => undefined,
      onExternalServersChanged: () => undefined,
      onRepositoriesChanged: () => undefined,
    }));
    const tabs = html.match(/<div[^>]*aria-label="平台设置分类"[^>]*>(.*?)<\/div>/)?.[1] ?? "";
    expect(tabs).toContain("服务接入");
    expect(tabs).toContain("账号与权限");
    expect(tabs).not.toContain("Git 仓库");
    expect(html).toContain("本地托管模式");
  });
});

describe("Repository deploy key panel", () => {
  it("asks for the repository id before offering to generate a key", () => {
    const text = visibleText(panel());
    expect(text).toContain("仓库专属部署密钥");
    expect(text).toContain("填写仓库 ID 后即可生成");
    // The id doubles as a directory name, so an unusable one cannot generate.
    expect(panel().match(/<button[^>]*>生成密钥对<\/button>/)?.[0]).toContain("disabled");
  });

  it("generates from the form without submitting it", () => {
    const button = panel({ repoId: "my-mcps", idValid: true }).match(/<button[^>]*>生成密钥对<\/button>/)?.[0];
    expect(button).toBeDefined();
    expect(button).toContain('type="button"');
    expect(button).not.toContain("disabled");
  });

  it("shows the public key to copy and how to use it once generated", () => {
    // Regression guard: the prop is `deployKey` because React swallows a prop
    // named `key`, which silently left the panel without the generated key.
    const html = panel({ repoId: "my-mcps", idValid: true, deployKey: key });
    const text = visibleText(html);

    // The authorized_keys line must be visible, not hidden behind a tooltip.
    expect(text).toContain(key.publicKey);
    expect(text).toContain("复制公钥");
    expect(text).toContain("重新生成");
    // Every repository needs its own key: one deploy key binds to one repository.
    expect(text).toContain("只能绑一个仓库");
  });

  it("confirms a copy and surfaces failures instead of failing silently", () => {
    // A plain-HTTP console cannot use the Clipboard API, so a copy attempt that
    // did not land has to say so rather than look successful.
    expect(visibleText(panel({ repoId: "my-mcps", idValid: true, deployKey: key, copied: true }))).toContain("已复制");
    expect(visibleText(panel({ repoId: "my-mcps", idValid: true, deployKey: key, error: "浏览器不允许自动复制" })))
      .toContain("浏览器不允许自动复制");
    // Rotation invalidates the key already configured on the Git host.
    expect(visibleText(panel({ repoId: "my-mcps", idValid: true, deployKey: key, notice: "Git 服务上该仓库的旧公钥已失效" })))
      .toContain("旧公钥已失效");
  });

  it("shows the platform-wide fallback key while the repository has no key of its own", () => {
    const text = visibleText(panel({ repoId: "my-mcps", idValid: true, platformKey, onCopyPlatformKey: () => undefined }));

    // No dedicated key means the platform pulls with the platform-wide key, so
    // its public half has to be readable here — the SSH 公钥 page that used to
    // show it is gone, and without it there is nothing to paste into the host.
    expect(text).toContain("平台默认公钥");
    expect(text).toContain(platformKey.publicKey);
    expect(text).toContain("复制公钥");
    // The whole fallback order is spelled out, not just the last step.
    expect(text).toContain("MCP_GIT_SSH_SECRET");
    expect(text).toContain("本仓库专属密钥");
  });

  it("reports a failure to read the fallback key instead of silently omitting it", () => {
    const text = visibleText(panel({ repoId: "my-mcps", idValid: true, platformKeyError: "密钥生成失败" }));
    expect(text).toContain("未能读取平台默认公钥");
    expect(text).toContain("密钥生成失败");
  });

  it("does not repeat the fallback key once the repository has its own", () => {
    const text = visibleText(panel({ repoId: "my-mcps", idValid: true, deployKey: key, platformKey }));
    expect(text).not.toContain("平台默认公钥");
  });
});

describe("Repository credential form", () => {
  const settings = source("../src/features/settings/index.tsx");

  it("offers the Secret 引用 field for https-token only", () => {
    // ssh-key pulls with the repository's own deploy key or the platform key and
    // the server ignores secretRef for it, so offering the field would invite an
    // operator to configure something that never takes effect.
    const lines = settings.split("\n").filter((line) => line.includes("Secret 引用"));
    expect(lines).toHaveLength(1);
    expect(lines[0]).toContain('draft.auth === "https-token"');
  });

  it("reads the fallback key from the settings API and hands it to the panel", () => {
    expect(source("../src/features/settings/repository-keys.ts"))
      .toContain('api<SshPublicKeyResult>("/api/settings/ssh-public-key"');
    expect(settings).toContain("platformKey={platformKey}");
    expect(settings).toContain("onCopyPlatformKey=");
  });
});

describe("Repository list refresh", () => {
  const settings = source("../src/features/settings/index.tsx");
  const entry = source("../src/app/console-app.tsx");
  const repositoryList = source("../src/features/repositories/use-repository-list.ts");

  it("refreshes the console-wide list on every repository write", () => {
    // The 仓库页 and the sidebar render the list main.tsx owns, so refreshing only
    // this page's copy leaves a newly registered repository invisible until the
    // operator reloads the page by hand. All three writes (register/edit, sync,
    // delete) go through one helper, so a new write path cannot skip it.
    expect(settings).toMatch(/const refreshRepositories = async \(\) => \{\s*await loadRepos\(\);\s*await onRepositoriesChanged\(\);/);
    expect(settings.match(/await refreshRepositories\(\)/g)).toHaveLength(3);
  });

  it("passes that refresh down from the console shell and re-reads on entry", () => {
    expect(entry).toContain("onRepositoriesChanged={loadRepos}");
    // Entering the section re-reads as well: the list can also change outside the
    // settings form (management API, another tab).
    expect(entry).toContain('section === "repositories", setError');
    expect(repositoryList).toContain('if (active || !enabled) void loadRepos();');
  });
});
