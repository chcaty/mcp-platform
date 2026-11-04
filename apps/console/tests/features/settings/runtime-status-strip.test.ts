import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { RuntimeStatusStrip } from "../../../src/features/settings/runtime-status-strip";
import type { InfraStatus } from "../../../src/model";

const infra: InfraStatus = {
  gateway: {
    nodes: [
      { id: "mcp-gateway-6db6bb5849-4th8f", url: "http://10.1.243.244:8090", status: "ok", latencyMs: 4 },
      { id: "mcp-gateway-6db6bb5849-vfwwq", url: "http://10.1.243.240:8090", status: "error", error: "HTTP 503" },
    ],
  },
  buildkit: { builder: "mcp-builder", status: "ok", detail: "driver: remote · status: running" },
};

const render = (props: Partial<React.ComponentProps<typeof RuntimeStatusStrip>> = {}) => renderToStaticMarkup(
  React.createElement(RuntimeStatusStrip, { infra, busy: false, onRefresh: () => undefined, ...props }),
);

/** What the user actually reads: markup and its attributes stripped away. */
const visibleText = (html: string): string => html.replace(/<[^>]*>/g, " ").replace(/\s+/g, " ").trim();

describe("Settings runtime status strip", () => {
  it("lists every gateway replica with a health count", () => {
    const html = render();
    expect(html).toContain("1/2");        // one healthy of two
    expect(html).toContain("4ms");        // per-replica latency
    expect(html).toContain("异常");        // failing replica is visible, not hidden
    const text = visibleText(html);
    expect(text).toContain("mcp-gateway-6db6bb5849-4th8f");
    expect(text).toContain("mcp-gateway-6db6bb5849-vfwwq");
    expect(text).toContain("BuildKit");
  });

  it("renders each replica address as visible text, not tooltip-only", () => {
    const html = render();
    const text = visibleText(html);
    // Regression guard: the panel's whole point is the address, so it has to
    // survive stripping the markup — a `title`-only address reads as "no address
    // shown at all" on screen.
    expect(text).toContain("http://10.1.243.244:8090");
    expect(text).toContain("http://10.1.243.240:8090");
    expect(text).toContain("driver: remote · status: running");
  });

  it("keeps long names and addresses from reflowing into ragged lines", () => {
    const html = render();
    // Values that can be long are truncated rather than wrapped…
    expect(html).toContain("truncate");
    // …their full value stays reachable through the tooltip…
    expect(html).toContain("title=");
    // …and nothing breaks mid-word the way an unbroken URL error would.
    expect(html).not.toContain("break-all");
    expect(html).toContain("whitespace-nowrap");
  });

  it("reports probing, empty and failed platform states without a separate tab", () => {
    expect(render({ infra: undefined })).toContain("探测中…");
    expect(render({ infra: { gateway: { nodes: [] }, buildkit: infra.buildkit } })).toContain("无可探测节点");
    // A failed /api/settings/infra-status call must surface here, not vanish.
    expect(render({ infra: undefined, error: "获取失败" })).toContain("获取失败");
  });

  it("disables the refresh control while a probe is in flight", () => {
    expect(render({ busy: true })).toContain("disabled");
  });

  it("keeps healthy node details collapsed until requested", () => {
    const html = render({ infra: { ...infra, gateway: { nodes: [infra.gateway.nodes[0]!] } } });
    expect(html).toContain("查看详情");
    expect(html).not.toContain('id="runtime-status-details"');
    expect(html).toContain('aria-expanded="false"');
    expect(html).toContain("1/1");
  });
});
