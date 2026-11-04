import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { RemoveServerPanel } from "../../../src/features/service-detail/remove-server-panel";
import { catalogDeletionGuidance } from "../../../src/features/service-catalog/model";
import type { ServerProvenance, ServiceCatalogEntry, ServiceCatalogOrigin } from "../../../src/model";

function entry(origins: ServiceCatalogOrigin[], observedState: ServiceCatalogEntry["observedState"] = "stopped"): ServiceCatalogEntry {
  return {
    uid: "uid-1",
    id: "weather",
    displayName: "Weather",
    origins,
    desiredState: "disabled",
    observedState,
    conflicts: [],
    firstSeenAt: "2025-01-01T00:00:00.000Z",
    lastSeenAt: "2025-01-02T00:00:00.000Z",
    updatedAt: "2025-01-02T00:00:00.000Z",
  };
}

const noop = () => undefined;

function renderPanel(props: Partial<React.ComponentProps<typeof RemoveServerPanel>> = {}) {
  return renderToStaticMarkup(React.createElement(RemoveServerPanel, {
    armed: false, removing: false, onRequest: noop, onConfirm: noop, onCancel: noop, ...props,
  }));
}

const deploymentProvenance: ServerProvenance = { id: "weather", origin: "deployment", owners: ["deployment"], running: false };

describe("deleting an offline catalog service", () => {
  it("offers the purge flow when the platform owns the entry", () => {
    expect(catalogDeletionGuidance(entry([{ type: "deployment", deploymentId: "weather", repoId: "hub", mcpId: "weather", image: "registry/mcp/weather:1" }]))).toBeUndefined();
    expect(catalogDeletionGuidance(entry([{ type: "external", transport: "http", target: "https://example.com/mcp" }]))).toBeUndefined();

    const html = renderPanel({ provenance: deploymentProvenance });
    expect(html).toContain("检查并删除");
    // The confirm copy has to say that the deployment history goes with it.
    expect(html).toContain("移除此服务");
  });

  it("points local source projects at their mcp.yaml instead of offering a delete", () => {
    const guidance = catalogDeletionGuidance(entry([{ type: "local", manifestPath: "/srv/mcp-services/weather/mcp.yaml" }]));
    expect(guidance?.detail).toContain("/srv/mcp-services/weather/mcp.yaml");

    const html = renderPanel({ provenance: deploymentProvenance, guidance });
    expect(html).toContain("由本地源码托管，无法在这里删除");
    // No confirm button: the watcher would recreate the registration.
    expect(html).not.toContain("检查并删除");
    expect(html).not.toContain("确认移除注册");
  });

  it("offers to delete the data only when the instance declares volumes", () => {
    const armed = { provenance: deploymentProvenance, armed: true, purgeStorage: false, onPurgeStorageChange: noop };
    // No declared volumes: there is nothing to destroy, so no option is offered
    // and the confirm step stays a plain instance teardown.
    expect(renderPanel(armed)).not.toContain("同时删除持久化数据");
    expect(renderPanel(armed)).toContain("确认删除并停止实例");

    const withVolumes: ServerProvenance = { ...deploymentProvenance, deployment: { state: "stopped", volumes: ["data", "cache"] } };
    const html = renderPanel({ ...armed, provenance: withVolumes });
    expect(html).toContain("同时删除持久化数据");
    // The option names what would go, and says it cannot be undone.
    expect(html).toContain("data、cache");
    expect(html).toContain("不可恢复");

    // Checking it relabels the confirm button, so the destructive step is never
    // mistaken for the data-preserving one.
    expect(renderPanel({ ...armed, provenance: withVolumes, purgeStorage: true })).toContain("确认删除并清除数据");
  });

  it("points repository-only declarations at the repository", () => {
    const guidance = catalogDeletionGuidance(entry([
      { type: "repository", repoId: "hub", mcpId: "weather", subdir: "services/weather" },
    ], "discovered"));
    expect(guidance?.title).toBe("仅来自 Git 仓库声明，无法在这里删除");
    expect(guidance?.detail).toContain("hub");

    const html = renderPanel({ guidance });
    expect(html).toContain("仅来自 Git 仓库声明，无法在这里删除");
    expect(html).not.toContain("检查并删除");
  });

  it("prefers the local-source guidance when a deployment also holds the id", () => {
    // Removing the registration would not stick while mcp-services still
    // declares the MCP, so the file that owns it wins over the purge offer.
    const guidance = catalogDeletionGuidance(entry([
      { type: "deployment", deploymentId: "weather", repoId: "hub", mcpId: "weather", image: "registry/mcp/weather:1" },
      { type: "local", directory: "/srv/mcp-services/weather" },
    ]));
    expect(guidance?.title).toBe("由本地源码托管，无法在这里删除");
  });
});
