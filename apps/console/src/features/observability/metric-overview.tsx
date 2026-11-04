import { useMemo, useState } from "react";
import { SelectControl } from "../../components/select-control";
import { SectionHeading } from "../../components/section-heading";
import { InlineNotice } from "../../components/inline-notice";
import { EmptyState } from "../../components/empty-state";
import { ToolCallChart } from "./tool-call-chart";
import { formatDuration, formatRate, number, type ToolMetricAggregate, type ToolMetricsView } from "./model";

type Sort = "count" | "error" | "averageDurationMs";
export function MetricOverview({ snapshot, serviceNames }: { snapshot: ToolMetricsView; serviceNames: Map<string, string> }) {
  const [sort, setSort] = useState<Sort>("count");
  const rows = useMemo(() => [...snapshot.series].sort((a, b) => b[sort] - a[sort]
    || a.serverId.localeCompare(b.serverId) || a.tool.localeCompare(b.tool)), [snapshot.series, sort]);
  const hasMinuteData = snapshot.coverage.available > snapshot.coverage.legacy;
  return <div className="space-y-5">
    {hasMinuteData ? <ToolCallChart recent={snapshot.recent} serviceNames={serviceNames} windowMinutes={snapshot.windowMinutes} generatedAt={snapshot.generatedAt} />
      : <InlineNotice>暂无可用的分钟统计，无法生成所选窗口的调用趋势。</InlineNotice>}
    <section>
      <SectionHeading title="工具排行" description={`所选 ${snapshot.windowMinutes} 分钟内的调用表现。`}
        aside={<SelectControl value={sort} onChange={setSort} ariaLabel="工具排行排序" className="w-40" options={[
          { value: "count", label: "按调用次数" }, { value: "error", label: "按错误次数" }, { value: "averageDurationMs", label: "按平均耗时" },
        ]} />} />
      {rows.length ? <div className="mt-3 overflow-x-auto"><table className="w-full min-w-[620px] text-left text-[13px]">
        <thead className="border-b border-border text-xs text-muted"><tr>
          <th className="py-2 pr-4 font-medium">服务 / 工具</th><th className="px-3 py-2 text-right font-medium">调用</th>
          <th className="px-3 py-2 text-right font-medium">错误</th><th className="px-3 py-2 text-right font-medium">错误率</th>
          <th className="px-3 py-2 text-right font-medium">平均耗时</th><th className="py-2 pl-3 text-right font-medium">平均每分钟</th>
        </tr></thead><tbody>{rows.map((row) => <ToolRow key={JSON.stringify([row.serverId, row.tool])} row={row} serviceName={serviceNames.get(row.serverId) ?? row.serverId} />)}</tbody>
      </table></div> : <EmptyState className="min-h-0 py-10" title={hasMinuteData ? "所选范围内没有工具调用。" : "暂无可用的分钟统计。"} />}
    </section>
    <p className="border-t border-border-subtle pt-3 text-xs leading-5 text-muted">同一筛选范围内，当前节点启动以来累计调用 {number.format(snapshot.cumulative.count)} 次，错误 {number.format(snapshot.cumulative.error)} 次；节点重启后累计值清零。</p>
  </div>;
}

function ToolRow({ row, serviceName }: { row: ToolMetricAggregate; serviceName: string }) {
  return <tr className="border-b border-border-subtle text-copy">
    <td className="py-3 pr-4"><div className="font-medium text-ink">{serviceName}</div><code className="text-xs text-muted">{row.tool}</code></td>
    <td className="px-3 py-3 text-right tabular-nums">{number.format(row.count)}</td>
    <td className="px-3 py-3 text-right tabular-nums">{number.format(row.error)}</td>
    <td className="px-3 py-3 text-right tabular-nums">{formatRate(row.errorRate)}</td>
    <td className="px-3 py-3 text-right tabular-nums">{formatDuration(row.averageDurationMs)}</td>
    <td className="py-3 pl-3 text-right tabular-nums">{number.format(row.callsPerMinute ?? 0)}</td>
  </tr>;
}
