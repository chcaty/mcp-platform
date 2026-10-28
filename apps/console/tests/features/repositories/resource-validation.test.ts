// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { resourceInputErrors } from "../../../src/features/repositories/deployment-inputs";
import { McpPublishDialog } from "../../../src/features/repositories/mcp-publish-dialog";

let root: Root;
let host: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
});
afterEach(async () => { await act(async () => root.unmount()); host.remove(); vi.unstubAllGlobals(); });

it.each([
  ["", "", {}], ["0.5", "512M", {}], ["2", "2g", {}],
  ["-1", "", { cpus: expect.any(String) }], ["NaN", "", { cpus: expect.any(String) }],
  ["0", "", { cpus: expect.any(String) }], ["", "512 MB", { memory: expect.any(String) }],
  ["", "0m", { memory: expect.any(String) }],
])("validates CPU %s and memory %s without silently using defaults", (cpus, memory, expected) => {
  expect(resourceInputErrors(cpus, memory)).toEqual(expected);
});

it.each([["wrong", "512m", "CPU 核数必须"], ["1", "512 MB", "内存格式不合法"]])(
  "blocks deployment for invalid resources while still allowing a build", async (cpus, memory, problem) => {
    const deploy = vi.fn();
    const pipeline = vi.fn();
    const noChange = () => undefined;
    await act(async () => { root.render(React.createElement(McpPublishDialog, {
      mcp: { repoId: "repo", id: "weather", displayName: "Weather", commit: "commit", subdir: "", manifestPath: "mcp.yaml", dockerfilePresent: true, build: {}, runtime: { port: 3000, replicas: 1 }, imageRepository: "weather" },
      pipIndexPreset: "", setPipIndexPreset: noChange, mcpIdDraft: "weather", setMcpIdDraft: noChange,
      deployTag: "v1", setDeployTag: noChange, deployCpus: cpus, setDeployCpus: noChange,
      deployMemory: memory, setDeployMemory: noChange, deployVolumeSizes: {}, setDeployVolumeSizes: noChange,
      envOverrides: {}, setEnvOverrides: noChange, invalidVolumeSizeNames: [], build: noChange,
      deploy, oneClick: pipeline, busy: false, onClose: noChange,
    })); });
    expect(document.body.textContent).toContain(problem);
    const buttons = [...document.querySelectorAll<HTMLButtonElement>('[role="dialog"] button')];
    for (const label of ["部署已有镜像", "构建并部署"]) {
      const button = buttons.find((item) => item.textContent?.includes(label));
      expect(button?.disabled).toBe(true);
      await act(async () => button?.click());
    }
    expect(deploy).not.toHaveBeenCalled();
    expect(pipeline).not.toHaveBeenCalled();
    expect(buttons.find((item) => item.textContent?.includes("仅构建"))?.disabled).toBe(false);
  },
);
