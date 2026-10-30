// @vitest-environment jsdom
import React, { act, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { McpWorkspace } from "../src/features/repositories/mcp-workspace";
import type { CatalogMcp } from "../src/model";

const noop = () => undefined;

function mcp(id: string, displayName: string): CatalogMcp {
  return {
    repoId: "demo",
    commit: "0f1e2d3c4b5a69788796a5b4c3d2e1f00f1e2d3c",
    subdir: id,
    id,
    displayName,
    manifestPath: `${id}/mcp.yaml`,
    dockerfilePresent: true,
    build: {},
    runtime: { port: 8080, replicas: 1 },
    imageRepository: `registry.local/mcp/${id}`,
    imageTags: [],
    endpoints: [],
  };
}

const mcps = [mcp("alpha", "Alpha"), mcp("beta", "Beta")];

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => { root.unmount(); });
  host.remove();
});

type WorkspaceProps = React.ComponentProps<typeof McpWorkspace>;

async function render(props: Partial<WorkspaceProps> = {}) {
  await act(async () => {
    root.render(React.createElement(McpWorkspace, {
      repoMcps: mcps,
      builds: [],
      deployments: [],
      selectedMcpId: "alpha",
      onSelect: noop,
      onPublish: noop,
      issues: [],
      ...props,
    }));
  });
}

function button(label: string): HTMLButtonElement {
  const found = [...host.querySelectorAll("button")].find((item) => item.getAttribute("aria-label") === label);
  expect(found, `button ${label}`).toBeDefined();
  return found as HTMLButtonElement;
}

const cards = (): HTMLElement[] => [...host.querySelectorAll<HTMLElement>("article")];
const card = (index: number): HTMLElement => {
  const found = cards()[index];
  expect(found, `card ${index}`).toBeDefined();
  return found as HTMLElement;
};
const pressed = (index: number) => card(index).querySelector("button[aria-pressed]")!.getAttribute("aria-pressed");

describe("repository MCP roster selection", () => {
  it("marks only the selected service", async () => {
    await render({ selectedMcpId: "beta" });
    expect(pressed(0)).toBe("false");
    expect(pressed(1)).toBe("true");
    // The highlight follows the same state the dialog uses, not the first row.
    expect(card(0).className).not.toContain("border-accent");
    expect(card(1).className).toContain("border-accent");
  });

  it("selects a service when its card is clicked instead of opening publish", async () => {
    const onSelect = vi.fn();
    const onPublish = vi.fn();
    await render({ onSelect, onPublish });

    await act(async () => { button("选择 Beta").click(); });

    expect(onSelect).toHaveBeenCalledTimes(1);
    expect(onSelect.mock.calls[0]![0]).toMatchObject({ id: "beta" });
    // Regression guard: the old card only had a publish action, so clicking a
    // row never moved the selection away from the first service.
    expect(onPublish).not.toHaveBeenCalled();
  });

  it("keeps publishing a separate card action", async () => {
    const onSelect = vi.fn();
    const onPublish = vi.fn();
    await render({ onSelect, onPublish });

    await act(async () => { button("发布 Alpha").click(); });

    expect(onPublish).toHaveBeenCalledTimes(1);
    expect(onPublish.mock.calls[0]![0]).toMatchObject({ id: "alpha" });
    expect(onSelect).not.toHaveBeenCalled();
  });

  it("moves the highlight to the clicked card", async () => {
    function Container() {
      const [selected, setSelected] = useState("alpha");
      return React.createElement(McpWorkspace, {
        repoMcps: mcps,
        builds: [],
        deployments: [],
        selectedMcpId: selected,
        onSelect: (item: CatalogMcp) => setSelected(item.id),
        onPublish: noop,
        issues: [],
      });
    }
    await act(async () => { root.render(React.createElement(Container)); });
    expect(pressed(0)).toBe("true");

    await act(async () => { button("选择 Beta").click(); });

    expect(pressed(0)).toBe("false");
    expect(pressed(1)).toBe("true");
  });
});
