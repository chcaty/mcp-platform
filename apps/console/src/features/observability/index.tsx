import { useMemo, useState } from "react";
import { Tab } from "@headlessui/react";
import { Activity, List, Pause, Play, RefreshCw, Server } from "lucide-react";
import type { ApiClient } from "../../api";
import type { ServerSnapshot } from "../../model";
import { Button } from "../../components/button";
import { ContentLoading } from "../../components/content-loading";
import { InlineNotice } from "../../components/inline-notice";
import { MetricStrip } from "../../components/metric-strip";
import { PageIntro } from "../../components/page-intro";
import { PageBody } from "../../components/page-shell";
import { PageTabBar, PageTabGroup, PageTabPanel, PageTabPanels, primaryTabClass } from "../../components/page-tabs";
import { GatewayNodes } from "./gateway-nodes";
import { MetricOverview } from "./metric-overview";
import { formatDuration, formatRate, number, shortTime } from "./model";
import { MetricFilterBar } from "./metric-filter-bar";
import { RecentCalls } from "./recent-calls";
import { useToolMetrics } from "./use-tool-metrics";

export function ObservabilityView({ api, servers }: { api: ApiClient; servers: ServerSnapshot[] }) {
  const { filters, setFilters, snapshot, paused, setPaused, error, loading, refreshing, showingPrevious, refresh } = useToolMetrics(api);
  const [tab, setTab] = useState(0);
  const serviceNames = useMemo(() => new Map(servers.map((server) => [server.id, server.config.displayName])), [servers]);
  const summary = snapshot?.summary;
  const available = Boolean(snapshot && snapshot.coverage.available > snapshot.coverage.legacy);
  const limitedSeries = snapshot?.nodes.some((node) => node.status === "ok" && node.enabled
    && (!filters.nodeId || node.id === filters.nodeId)
    && node.series.some((row) => row.serverId === "__other__" && row.tool === "__other__"));

  return <PageBody>
    <PageIntro className="mb-4 flex-none" title="调用趋势与排障" description="查看工具调用趋势、错误与耗时，定位服务和 Gateway 节点问题。"
      actions={<>
        <Button size="sm" onClick={() => setPaused(!paused)} aria-pressed={paused}>{paused ? <Play aria-hidden="true" size={15} /> : <Pause aria-hidden="true" size={15} />}{paused ? "恢复更新" : "暂停更新"}</Button>
        <Button size="sm" onClick={() => void refresh()} disabled={refreshing}><RefreshCw aria-hidden="true" size={15} className={refreshing ? "motion-safe:animate-spin" : undefined} />刷新</Button>
      </>} />
    <MetricFilterBar filters={filters} options={snapshot?.options} serviceNames={serviceNames} onChange={setFilters} />
    <div className="mb-4 flex flex-none flex-wrap gap-x-4 gap-y-1 text-xs text-muted" aria-label="观测更新状态">
      <span>{paused ? "已暂停自动更新" : "每 10 秒自动更新"}</span>
      {snapshot && <><span>最近更新 {shortTime.format(snapshot.generatedAt)}</span><span>可用节点 {snapshot.coverage.available}/{snapshot.coverage.total}</span></>}
    </div>

    {showingPrevious && <InlineNotice className="mb-3">正在读取所选条件，暂时显示上一次筛选结果。</InlineNotice>}
    {error && <InlineNotice tone="danger" className="mb-3">读取调用观测失败：{error}。{snapshot ? "下方保留上次成功读取的数据。" : "请检查管理权限和 Manager 连接。"}</InlineNotice>}
    {snapshot && snapshot.coverage.failed > 0 && <InlineNotice tone="warning" className="mb-3">{snapshot.coverage.failed} 个 Gateway 节点读取失败，统计可能不完整；可在“Gateway 节点”中查看原因。</InlineNotice>}
    {snapshot && snapshot.coverage.disabled > 0 && <InlineNotice tone="warning" className="mb-3">{snapshot.coverage.disabled} 个 Gateway 节点未提供平台调用统计，请更新并重启这些节点。Prometheus 导出开关不影响新版节点的内部统计。</InlineNotice>}
    {snapshot && snapshot.coverage.legacy > 0 && <InlineNotice tone="warning" className="mb-3">{snapshot.coverage.legacy} 个节点缺少分钟级数据，所选时间窗口的统计可能偏低。</InlineNotice>}
    {limitedSeries && <InlineNotice tone="warning" className="mb-3">部分节点已达到统计细分上限，超出部分归入“其他”；单个服务或工具的计数可能偏低，近期调用样本仍保留原始名称。</InlineNotice>}
    {snapshot && !available && <InlineNotice tone="warning" className="mb-3">没有可用的 Gateway 分钟统计数据。请检查节点状态，当前无法判断窗口调用是否为零。</InlineNotice>}

    {loading && !snapshot && <ContentLoading label="正在读取调用观测…" />}
    {snapshot && <>
      <MetricStrip className="mb-4 flex-none" label={`最近 ${snapshot.windowMinutes} 分钟调用汇总`} items={[
        { label: "窗口调用", value: available && summary ? number.format(summary.count) : "—" },
        { label: "成功率", value: available && summary?.count ? formatRate(1 - summary.errorRate) : "—" },
        { label: "平均耗时", value: available && summary?.count ? formatDuration(summary.averageDurationMs) : "—" },
        { label: "平均每分钟", value: available && summary ? number.format(summary.callsPerMinute ?? 0) : "—" },
      ]} />
      <PageTabGroup selectedIndex={tab} onChange={setTab}>
        <PageTabBar label="调用观测内容">
          <Tab className={primaryTabClass}><Activity aria-hidden="true" size={15} />概览</Tab>
          <Tab className={primaryTabClass}><List aria-hidden="true" size={15} />近期调用</Tab>
          <Tab className={primaryTabClass}><Server aria-hidden="true" size={15} />Gateway 节点</Tab>
        </PageTabBar>
        <PageTabPanels>
          <PageTabPanel className="pb-4"><MetricOverview snapshot={snapshot} serviceNames={serviceNames} /></PageTabPanel>
          <PageTabPanel className="pb-4"><RecentCalls snapshot={snapshot} serviceNames={serviceNames} status={filters.status} minimumDuration={filters.minDurationMs}
            onStatus={(status) => setFilters((current) => ({ ...current, status }))} onMinimumDuration={(minDurationMs) => setFilters((current) => ({ ...current, minDurationMs }))} /></PageTabPanel>
          <PageTabPanel className="pb-4"><GatewayNodes snapshot={snapshot} selectedNode={filters.nodeId} /></PageTabPanel>
        </PageTabPanels>
      </PageTabGroup>
      <p className="mt-3 flex-none text-xs leading-5 text-muted">统计来自 Gateway 的工具请求；Tasks 创建响应不代表异步任务最终结果。趋势与近期记录最多保留 60 分钟，累计计数保留至节点重启。</p>
    </>}
  </PageBody>;
}
