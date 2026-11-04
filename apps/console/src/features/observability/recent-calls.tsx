import { SelectControl } from "../../components/select-control";
import { InlineNotice } from "../../components/inline-notice";
import { EmptyState } from "../../components/empty-state";
import { SectionHeading } from "../../components/section-heading";
import { formatDuration, shortTime, type CallStatus, type MinimumDuration, type ToolMetricsView } from "./model";

export function RecentCalls({ snapshot, serviceNames, status, minimumDuration, onStatus, onMinimumDuration }: {
  snapshot: ToolMetricsView;
  serviceNames: Map<string, string>;
  status: CallStatus;
  minimumDuration: MinimumDuration;
  onStatus: (value: CallStatus) => void;
  onMinimumDuration: (value: MinimumDuration) => void;
}) {
  return <section>
    <SectionHeading title="近期调用" description="按完成时间倒序查看工具请求；状态与耗时条件只筛选下方记录。" />
    <div className="my-4 flex flex-wrap items-center gap-2">
      <SelectControl value={status} onChange={onStatus} ariaLabel="筛选调用状态" className="w-36" options={[
        { value: "all", label: "全部状态" }, { value: "error", label: "仅错误" }, { value: "success", label: "仅成功" },
      ]} />
      <SelectControl value={minimumDuration} onChange={onMinimumDuration} ariaLabel="筛选调用耗时" className="w-40" options={[
        { value: "0", label: "全部耗时" }, { value: "1000", label: "耗时 ≥ 1 秒" }, { value: "5000", label: "耗时 ≥ 5 秒" }, { value: "10000", label: "耗时 ≥ 10 秒" },
      ]} />
      <span className="text-xs text-muted">显示 {snapshot.calls.length} 条{snapshot.coverage.callsTruncated ? "（已截断）" : ""}</span>
    </div>
    {snapshot.coverage.available > 0 && !snapshot.coverage.callsAvailable && <InlineNotice tone="warning" className="mb-3">部分可用节点不支持近期调用记录，列表可能不完整。请更新这些 Gateway 节点。</InlineNotice>}
    {snapshot.calls.length ? <div className="overflow-x-auto"><table className="w-full min-w-[680px] text-left text-[13px]">
      <thead className="border-b border-border text-xs text-muted"><tr>
        <th className="py-2 pr-4 font-medium">完成时间</th><th className="px-3 py-2 font-medium">服务 / 工具</th>
        <th className="px-3 py-2 font-medium">Gateway</th><th className="px-3 py-2 font-medium">状态</th>
        <th className="py-2 pl-3 text-right font-medium">耗时</th>
      </tr></thead><tbody>{snapshot.calls.map((call, index) => <tr key={JSON.stringify([call.nodeId, call.timestamp, call.serverId, call.tool, index])} className="border-b border-border-subtle text-copy">
        <td className="py-3 pr-4 tabular-nums" title={new Date(call.timestamp).toLocaleString("zh-CN")}>{shortTime.format(call.timestamp)}</td>
        <td className="px-3 py-3"><div className="font-medium text-ink">{serviceNames.get(call.serverId) ?? call.serverId}</div><code className="text-xs text-muted">{call.tool}</code></td>
        <td className="px-3 py-3 font-mono text-xs">{call.nodeId}</td>
        <td className={`px-3 py-3 ${call.status === "error" ? "text-danger" : "text-copy"}`}>{call.status === "error" ? "错误" : "成功"}</td>
        <td className="py-3 pl-3 text-right tabular-nums">{formatDuration(call.durationMs)}</td>
      </tr>)}</tbody>
    </table></div> : <EmptyState className="min-h-0 py-10" title={snapshot.coverage.available > 0 ? "所选条件下没有可显示的近期调用记录。" : "当前没有可用的 Gateway 调用数据，请检查节点状态。"} />}
    <p className="mt-4 text-xs leading-5 text-muted">每个节点保留最近 60 分钟内最多 500 条，列表最多显示最新 200 条。记录保存在内存中，重启后清空，不替代持久审计日志。</p>
  </section>;
}
