import { describe, expect, it, vi } from "vitest";
import { QueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../../../src/api";
import { defaultMetricFilters, metricsPath, type ToolMetricMinute } from "../../../src/features/observability/model";
import { toolMinuteBuckets } from "../../../src/features/observability/metric-buckets";
import { toolMetricsQuery } from "../../../src/features/observability/metrics-queries";

describe("tool metrics query", () => {
  it("encodes every filter and scopes the cache to the manager account", () => {
    const filters = { ...defaultMetricFilters, windowMinutes: "15" as const, serverId: "repo/service & tools", tool: "lookup?", nodeId: "node-2", status: "error" as const, minDurationMs: "5000" as const };
    const url = new URL(metricsPath(filters), "https://example.test");
    expect(Object.fromEntries(url.searchParams)).toEqual({ windowMinutes: "15", serverId: "repo/service & tools", tool: "lookup?", nodeId: "node-2", status: "error", minDurationMs: "5000" });
    const api = vi.fn() as unknown as ApiClient;
    const one = toolMetricsQuery(api, "admin-a", filters, false);
    const other = toolMetricsQuery(api, "admin-b", filters, false);
    expect(one.queryKey).not.toEqual(other.queryKey);
    expect(toolMetricsQuery(api, "admin-a", { ...filters, status: "success" }, false).queryKey).not.toEqual(one.queryKey);
    expect(one.refetchIntervalInBackground).toBe(false);
    expect(toolMetricsQuery(api, "admin-a", filters, true)).toMatchObject({ refetchInterval: false, refetchOnWindowFocus: false, refetchOnReconnect: false });
  });

  it("passes cancellation and explains a Manager that only returns legacy node metrics", async () => {
    const api = vi.fn(async () => ({ nodes: [] }));
    const controller = new AbortController();
    const options = toolMetricsQuery(api as ApiClient, "admin", defaultMetricFilters, false);
    const queryFn = options.queryFn;
    if (typeof queryFn !== "function") throw new Error("Metrics query has no callable reader");
    await expect(queryFn({ client: new QueryClient(), queryKey: options.queryKey, meta: undefined, signal: controller.signal }))
      .rejects.toThrow("Manager 尚未提供聚合调用指标");
    expect(api).toHaveBeenCalledWith("/api/settings/tool-metrics?windowMinutes=60", { signal: controller.signal });
  });
});

it("renders the selected window against the Gateway snapshot clock", () => {
  const minute = 1_800_000_000_000;
  const series = { serverId: "service", tool: "lookup", success: 1, error: 1, count: 2, durationSum: 1 };
  const recent: ToolMetricMinute[] = [
    { ...series, minuteStart: minute },
    { ...series, serverId: "other", minuteStart: minute },
    { ...series, minuteStart: minute - 14 * 60_000 },
    { ...series, minuteStart: minute - 15 * 60_000 },
    { ...series, minuteStart: minute + 60_000 },
  ];
  const buckets = toolMinuteBuckets(recent, 15, minute + 12_345);
  expect(buckets).toHaveLength(15);
  expect(buckets[0]).toMatchObject({ minuteStart: minute - 14 * 60_000, count: 2 });
  expect(buckets[14]).toMatchObject({ minuteStart: minute, count: 4, success: 2, error: 2 });
  expect(buckets.reduce((sum, bucket) => sum + bucket.count, 0)).toBe(6);
});
