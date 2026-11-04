// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { onlineManager } from "@tanstack/react-query";
import { ApiError, type ApiClient } from "../../../src/api";
import { ObservabilityView } from "../../../src/features/observability";
import type { ToolMetricsView } from "../../../src/features/observability/model";
import { managementQueries } from "../../helpers/management-queries";

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
});
afterEach(async () => { await act(async () => root.unmount()); host.remove(); onlineManager.setOnline(true); vi.restoreAllMocks(); vi.unstubAllGlobals(); });

function snapshot(count = 2, windowMinutes: 15 | 30 | 60 = 60): ToolMetricsView {
  const generatedAt = 1_800_000_000_000;
  const summary = { count, success: count, error: 0, durationSum: count * .2, errorRate: 0, averageDurationMs: count ? 200 : 0, callsPerMinute: count / windowMinutes };
  return {
    generatedAt, from: generatedAt - (windowMinutes - 1) * 60_000, to: generatedAt, windowMinutes,
    nodes: [{ id: "gateway-1", status: "ok", enabled: true, prometheusEnabled: false, series: [], recent: [], calls: [] }],
    summary, cumulative: summary,
    series: count ? [{ serverId: "service", tool: "sensitive_lookup", ...summary }] : [],
    recent: [], calls: count ? [{ timestamp: generatedAt, serverId: "service", tool: "sensitive_lookup", status: "success", durationMs: 200, nodeId: "gateway-1" }] : [],
    sampledCallsCount: count ? 1 : 0,
    coverage: { total: 1, available: 1, disabled: 0, failed: 0, legacy: 0, callsAvailable: true, callsTruncated: false },
    options: { nodes: ["gateway-1"], servers: ["service"], tools: ["sensitive_lookup"] },
  };
}
const render = async (api: ApiClient) => act(async () => root.render(managementQueries(React.createElement(ObservabilityView, { api, servers: [] }))));
async function click(text: string) {
  const button = [...host.querySelectorAll("button")].find((item) => item.textContent === text);
  expect(button).toBeTruthy();
  await act(async () => button!.click());
}
async function choose(label: string, text: string) {
  const trigger = host.querySelector<HTMLButtonElement>(`[aria-label="${label}"]`);
  expect(trigger).toBeTruthy();
  await act(async () => trigger!.click());
  const option = [...document.querySelectorAll('[role="option"]')].find((item) => item.textContent === text);
  expect(option).toBeTruthy();
  await act(async () => (option as HTMLElement).click());
}

it("shows no invented success rate for zero calls and works without public Prometheus", async () => {
  await render(vi.fn(async () => snapshot(0)) as ApiClient);
  const label = [...host.querySelectorAll("dt")].find((item) => item.textContent === "成功率");
  expect(label?.nextElementSibling?.textContent).toBe("—");
  expect(host.textContent).not.toContain("请设置 GATEWAY_METRICS_ENABLED");
  await click("Gateway 节点");
  expect(host.textContent).toContain("已启用");
  expect(host.textContent).toContain("未开放");
});

it("keeps the calls workspace while changing its query and pausing refresh", async () => {
  const api = vi.fn(async (path: string) => snapshot(2, Number(new URL(path, "https://test.invalid").searchParams.get("windowMinutes")) as 15 | 30 | 60));
  await render(api as ApiClient);
  await click("近期调用");
  await choose("筛选调用状态", "仅错误");
  expect(host.querySelector('[role="tab"][aria-selected="true"]')?.textContent).toBe("近期调用");
  await choose("筛选调用耗时", "耗时 ≥ 5 秒");
  const requested = new URL(api.mock.calls.at(-1)![0], "https://test.invalid");
  expect(requested.searchParams.get("status")).toBe("error");
  expect(requested.searchParams.get("minDurationMs")).toBe("5000");
  await choose("观测时间范围", "最近 15 分钟");
  expect(host.querySelector('[role="tab"][aria-selected="true"]')?.textContent).toBe("近期调用");
  await click("暂停更新");
  expect(host.textContent).toContain("已暂停自动更新");
});

it("retains stale data for a temporary failure but hides it after access is denied", async () => {
  let status = 200;
  const api = vi.fn(async () => { if (status !== 200) throw new ApiError("Unavailable", status); return snapshot(); });
  await render(api as ApiClient);
  expect(host.textContent).toContain("sensitive_lookup");
  status = 500; await click("刷新");
  expect(host.textContent).toContain("保留上次成功读取的数据");
  expect(host.textContent).toContain("sensitive_lookup");
  status = 403; await click("刷新");
  expect(host.textContent).not.toContain("sensitive_lookup");
  expect(host.textContent).toContain("HTTP 403");
});

it("reports an outdated Manager without crashing into a missing summary", async () => {
  await render(vi.fn(async () => ({ nodes: [] })) as ApiClient);
  expect(host.textContent).toContain("Manager 尚未提供聚合调用指标");
  expect(host.querySelector('[aria-label="调用观测内容"]')).toBeNull();
});

it("does not mistake unavailable nodes for an outdated call-record capability", async () => {
  const data = snapshot(0);
  data.nodes = [{ id: "gateway-1", status: "error", error: "unavailable", series: [] }];
  data.coverage = { ...data.coverage, available: 0, failed: 1, callsAvailable: false };
  await render(vi.fn(async () => data) as ApiClient);
  await click("近期调用");
  expect(host.textContent).toContain("当前没有可用的 Gateway 调用数据");
  expect(host.textContent).not.toContain("部分可用节点不支持近期调用记录");
});

it("keeps the selected overview sort while the next window is loading and labels the previous result", async () => {
  let finish!: (value: ToolMetricsView) => void;
  const api = vi.fn(async (path: string) => {
    if (new URL(path, "https://test.invalid").searchParams.get("windowMinutes") === "15") {
      return new Promise<ToolMetricsView>((resolve) => { finish = resolve; });
    }
    return snapshot();
  });
  await render(api as ApiClient);
  await choose("工具排行排序", "按平均耗时");
  await choose("观测时间范围", "最近 15 分钟");
  expect(host.textContent).toContain("暂时显示上一次筛选结果");
  expect(host.querySelector('[aria-label="工具排行排序"]')?.textContent).toContain("按平均耗时");
  expect(host.querySelector('[role="tab"][aria-selected="true"]')?.textContent).toBe("概览");
  await act(async () => finish(snapshot(4, 15)));
  expect(host.textContent).not.toContain("暂时显示上一次筛选结果");
  expect(host.querySelector('[aria-label="工具排行排序"]')?.textContent).toContain("按平均耗时");
  expect(host.querySelector('[aria-label="最近 15 分钟调用汇总"]')).not.toBeNull();
});

it("keeps selected service, tool and node options after facets disappear or a new filter read fails", async () => {
  let fail = false;
  const api = vi.fn(async (path: string) => {
    if (fail) throw new ApiError("metrics offline", 503);
    const params = new URL(path, "https://test.invalid").searchParams;
    const data = snapshot();
    if (params.has("serverId") && params.has("tool") && params.has("nodeId")) {
      data.options = { nodes: [], servers: [], tools: [] };
    }
    return data;
  });
  await render(api as ApiClient);
  await choose("筛选 Gateway 节点", "gateway-1");
  await choose("筛选观测服务", "service");
  await choose("筛选观测工具", "sensitive_lookup");
  const selections = [["筛选观测服务", "service"], ["筛选观测工具", "sensitive_lookup"], ["筛选 Gateway 节点", "gateway-1"]];
  const verifyOptions = async () => {
    for (const [label, value] of selections) {
      const trigger = host.querySelector<HTMLButtonElement>(`[aria-label="${label}"]`)!;
      await act(async () => trigger.click());
      const option = [...document.querySelectorAll('[role="option"]')].find((item) => item.textContent === value);
      expect(option).toBeTruthy();
      await act(async () => trigger.click());
    }
  };
  await verifyOptions();
  fail = true;
  await choose("观测时间范围", "最近 15 分钟");
  expect(host.textContent).toContain("metrics offline");
  await verifyOptions();
  await click("重置筛选");
  expect(host.querySelector('[aria-label="筛选观测服务"]')?.textContent).toContain("全部服务");
});

it("pauses automatic reconnect refresh but still permits a manual refresh", async () => {
  let calls = 0;
  const api = vi.fn(async () => snapshot(++calls));
  await render(api as ApiClient);
  await click("暂停更新");
  vi.spyOn(Date, "now").mockReturnValue(Date.now() + 60_000);
  await act(async () => { onlineManager.setOnline(false); onlineManager.setOnline(true); });
  expect(api).toHaveBeenCalledOnce();
  await click("刷新");
  expect(api).toHaveBeenCalledTimes(2);
  expect(host.textContent).toContain("已暂停自动更新");
});
