import { useEffect, useMemo, useState } from "react";
import { Activity, RefreshCw } from "lucide-react";
import type { ApiClient } from "../../api";
import type { ServerSnapshot } from "../../model";
import { InlineNotice } from "../../components/inline-notice";
import { PageIntro } from "../../components/page-intro";
import { SelectControl } from "../../components/common";
import { ToolCallChart, type ToolMetricMinute } from "./tool-call-chart";

interface ToolMetricSeries {
  serverId: string;
  tool: string;
  success: number;
  error: number;
  durationSum: number;
  count: number;
}

interface ToolMetricsResponse {
  nodes: Array<{
    id: string;
    status: "ok" | "error";
    enabled?: boolean;
    series: ToolMetricSeries[];
    recent?: ToolMetricMinute[];
    error?: string;
  }>;
}

const number = new Intl.NumberFormat("zh-CN");
const milliseconds = new Intl.NumberFormat("zh-CN", { maximumFractionDigits: 0 });

function aggregate(nodes: ToolMetricsResponse["nodes"]) {
  const rows = new Map<string, ToolMetricSeries>();
  for (const node of nodes) {
    if (node.status !== "ok" || !node.enabled) continue;
    for (const series of node.series) {
      const key = JSON.stringify([series.serverId, series.tool]);
      const row = rows.get(key) ?? { serverId: series.serverId, tool: series.tool,
        success: 0, error: 0, durationSum: 0, count: 0 };
      row.success += series.success;
      row.error += series.error;
      row.durationSum += series.durationSum;
      row.count += series.count;
      rows.set(key, row);
    }
  }
  return [...rows.values()].sort((a, b) => b.count - a.count || a.serverId.localeCompare(b.serverId)
    || a.tool.localeCompare(b.tool));
}

function aggregateRecent(nodes: ToolMetricsResponse["nodes"]): ToolMetricMinute[] {
  const rows = new Map<string, ToolMetricMinute>();
  for (const node of nodes) {
    if (node.status !== "ok" || !node.enabled) continue;
    for (const item of node.recent ?? []) {
      const key = JSON.stringify([item.minuteStart, item.serverId, item.tool]);
      const row = rows.get(key) ?? { ...item, success: 0, error: 0, durationSum: 0, count: 0 };
      row.success += item.success;
      row.error += item.error;
      row.durationSum += item.durationSum;
      row.count += item.count;
      rows.set(key, row);
    }
  }
  return [...rows.values()];
}

export function ObservabilityView({ api, servers }: { api: ApiClient; servers: ServerSnapshot[] }) {
  const [snapshot, setSnapshot] = useState<ToolMetricsResponse>();
  const [error, setError] = useState<string>();
  const [refreshKey, setRefreshKey] = useState(0);
  const [selectedServer, setSelectedServer] = useState("");
  const [selectedTool, setSelectedTool] = useState("");

  useEffect(() => {
    let active = true;
    let timer: ReturnType<typeof setTimeout>;
    const load = async () => {
      try {
        const result = await api<ToolMetricsResponse>("/api/settings/tool-metrics");
        if (active) { setSnapshot(result); setError(undefined); }
      } catch (reason) {
        if (active) setError(reason instanceof Error ? reason.message : String(reason));
      } finally {
        if (active) timer = setTimeout(load, 10_000);
      }
    };
    void load();
    return () => { active = false; clearTimeout(timer); };
  }, [api, refreshKey]);

  const rows = useMemo(() => aggregate(snapshot?.nodes ?? []), [snapshot]);
  const recent = useMemo(() => aggregateRecent(snapshot?.nodes ?? []), [snapshot]);
  const filtered = rows.filter((row) => (!selectedServer || row.serverId === selectedServer)
    && (!selectedTool || row.tool === selectedTool));
  const filteredRecent = recent.filter((row) => (!selectedServer || row.serverId === selectedServer)
    && (!selectedTool || row.tool === selectedTool));
  const enabledNodes = snapshot?.nodes.filter((node) => node.status === "ok" && node.enabled) ?? [];
  const failedNodes = snapshot?.nodes.filter((node) => node.status === "error") ?? [];
  const disabledNodes = snapshot?.nodes.filter((node) => node.status === "ok" && !node.enabled) ?? [];
  const legacyNodes = enabledNodes.filter((node) => !Array.isArray(node.recent));
  const calls = filtered.reduce((sum, row) => sum + row.count, 0);
  const errors = filtered.reduce((sum, row) => sum + row.error, 0);
  const serviceNames = new Map(servers.map((server) => [server.id, server.config.displayName]));
  const serverIds = [...new Set(rows.map((row) => row.serverId))].sort();
  const toolNames = [...new Set(rows.filter((row) => !selectedServer || row.serverId === selectedServer)
    .map((row) => row.tool))].sort();

  return <div className="min-h-0 space-y-4 overflow-y-auto pb-6">
    <PageIntro eyebrow="Gateway · 调用指标" title="调用趋势与明细"
      description="查看最近 60 分钟的分钟级趋势及 Gateway 节点启动以来的累计数据；节点重启后该节点数据清零，页面每 10 秒更新。"
      actions={<>
        <SelectControl value={selectedServer} options={[
          { value: "", label: "全部服务" },
          ...serverIds.map((id) => ({ value: id, label: serviceNames.get(id) ?? id })),
        ]} onChange={(value) => { setSelectedServer(value); setSelectedTool(""); }} ariaLabel="筛选服务" className="w-40" />
        <SelectControl value={selectedTool} options={[
          { value: "", label: "全部工具" },
          ...toolNames.map((name) => ({ value: name, label: name })),
        ]} onChange={setSelectedTool} ariaLabel="筛选工具" className="w-40" />
        <button className="secondary-button" onClick={() => setRefreshKey((key) => key + 1)}>
          <RefreshCw aria-hidden="true" size={15} />刷新
        </button>
      </>} />

    {error && <InlineNotice tone="danger">读取调用指标失败：{error}。
      {error === "Not found" ? "请确认 Manager 已更新并重启；当前托管模式也应提供此接口。" : snapshot ? "下方显示上次成功读取的数据。" : "请检查 Manager 与 Gateway 的连接。"}
    </InlineNotice>}
    {failedNodes.length > 0 && <InlineNotice tone="warning">
      {failedNodes.length} 个 Gateway 节点不可用，汇总值可能偏低：{failedNodes.map((node) => `${node.id}（${node.error ?? "连接失败"}）`).join("、")}
    </InlineNotice>}
    {snapshot && snapshot.nodes.length === 0 && <InlineNotice tone="warning">没有可查询的 Gateway 节点，请检查 Gateway 地址配置。</InlineNotice>}
    {disabledNodes.length > 0 && <InlineNotice tone="warning">
      {disabledNodes.length} 个 Gateway 节点未启用调用指标，汇总值可能偏低。请设置 GATEWAY_METRICS_ENABLED=true，或在 Helm 中设置 gateway.metrics.enabled=true。
    </InlineNotice>}
    {legacyNodes.length > 0 && <InlineNotice tone="warning">
      {legacyNodes.length} 个 Gateway 节点尚未提供分钟级数据，趋势图可能偏低；请更新这些 Gateway 节点。
    </InlineNotice>}

    {!snapshot && !error && <div className="rounded-card border border-border bg-surface px-4 py-12 text-center text-sm text-muted">正在读取 Gateway 调用指标…</div>}
    {snapshot && <><div className="grid grid-cols-3 gap-2 sm:gap-3">
      {[
        ["启动以来调用", number.format(calls)],
        ["启动以来错误", number.format(errors)],
        ["启动以来错误率", calls ? `${(errors / calls * 100).toFixed(1)}%` : "—"],
      ].map(([label, value]) => <div key={label} className="min-w-0 rounded-card border border-border bg-surface p-3 shadow-card sm:p-4">
        <div className="text-[11px] leading-4 text-muted sm:text-xs">{label}</div><div className="mt-1.5 truncate text-xl font-semibold tabular-nums text-ink sm:mt-2 sm:text-2xl">{value}</div>
      </div>)}
    </div>

    <ToolCallChart recent={filteredRecent} serviceNames={serviceNames} />

    <section className="rounded-card border border-border bg-surface shadow-card">
      <div className="flex flex-wrap items-center justify-between gap-3 border-b border-border-subtle px-4 py-4">
        <div><h3 className="flex items-center gap-2 text-sm font-semibold text-ink"><Activity size={16} />工具调用</h3>
          <p className="mt-1 text-xs text-muted">当前可用节点 {enabledNodes.length}/{snapshot?.nodes.length ?? 0}；下表为节点启动以来累计值，平均耗时按调用次数加权。节点重启后该节点数据清零。</p></div>
      </div>
      {filtered.length ? <div className="overflow-x-auto"><table className="w-full min-w-[640px] text-left text-[13px]">
        <thead className="bg-surface-subtle text-xs text-muted"><tr>
          <th className="px-4 py-2 font-medium">服务</th><th className="px-4 py-2 font-medium">工具</th>
          <th className="px-4 py-2 text-right font-medium">调用</th><th className="px-4 py-2 text-right font-medium">错误</th>
          <th className="px-4 py-2 text-right font-medium">错误率</th><th className="px-4 py-2 text-right font-medium">平均耗时</th>
        </tr></thead><tbody>{filtered.map((row) => <tr key={JSON.stringify([row.serverId, row.tool])} className="border-t border-border-subtle text-copy">
          <td className="px-4 py-3 font-medium text-ink">{serviceNames.get(row.serverId) ?? row.serverId}</td>
          <td className="px-4 py-3 font-mono text-xs">{row.tool}</td>
          <td className="px-4 py-3 text-right tabular-nums">{number.format(row.count)}</td>
          <td className="px-4 py-3 text-right tabular-nums">{number.format(row.error)}</td>
          <td className="px-4 py-3 text-right tabular-nums">{row.count ? `${(row.error / row.count * 100).toFixed(1)}%` : "—"}</td>
          <td className="px-4 py-3 text-right tabular-nums">{row.count ? `${milliseconds.format(row.durationSum / row.count * 1_000)} ms` : "—"}</td>
        </tr>)}</tbody>
      </table></div> : <div className="px-4 py-12 text-center text-sm text-muted">
        当前没有工具调用记录。
      </div>}
    </section>
    </>}
    <p className="text-xs leading-5 text-muted">告警规则位于 deploy/monitoring/mcp-gateway.rules.yaml；需由 Prometheus 加载并接入 Alertmanager 后才会发送通知。</p>
  </div>;
}
