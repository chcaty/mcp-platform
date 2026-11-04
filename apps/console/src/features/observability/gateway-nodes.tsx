import { SectionHeading } from "../../components/section-heading";
import { EmptyState } from "../../components/empty-state";
import type { ToolMetricsView } from "./model";

export function GatewayNodes({ snapshot, selectedNode }: { snapshot: ToolMetricsView; selectedNode: string }) {
  return <section>
    <SectionHeading title="Gateway 节点" description="平台内部统计默认采集；Prometheus 导出是独立的可选能力。" />
    {snapshot.nodes.length ? <div className="mt-3 overflow-x-auto"><table className="w-full min-w-[600px] text-left text-[13px]">
      <thead className="border-b border-border text-xs text-muted"><tr>
        <th className="py-2 pr-4 font-medium">节点</th><th className="px-3 py-2 font-medium">平台统计</th>
        <th className="px-3 py-2 font-medium">分钟趋势</th><th className="px-3 py-2 font-medium">近期记录</th><th className="py-2 pl-3 font-medium">Prometheus</th>
      </tr></thead><tbody>{snapshot.nodes.map((node) => <tr key={node.id} className="border-b border-border-subtle text-copy">
        <td className="py-3 pr-4"><code className="text-xs text-ink">{node.id}</code>{selectedNode === node.id && <span className="ml-2 text-xs text-muted">已筛选</span>}
          {node.error && <p className="mt-1 max-w-lg break-words text-xs text-danger">{node.error}</p>}</td>
        <td className={`px-3 py-3 ${node.status === "error" ? "text-danger" : ""}`}>{node.status === "error" ? "读取失败" : node.enabled ? "已启用" : "未启用"}</td>
        <td className="px-3 py-3">{node.status !== "ok" ? "—" : Array.isArray(node.recent) ? "支持" : "需更新节点"}</td>
        <td className="px-3 py-3">{node.status !== "ok" ? "—" : Array.isArray(node.calls) ? "支持" : "需更新节点"}</td>
        <td className="py-3 pl-3">{node.status !== "ok" || node.prometheusEnabled == null ? "未知" : node.prometheusEnabled ? "已开放" : "未开放"}</td>
      </tr>)}</tbody>
    </table></div> : <EmptyState className="min-h-0 py-10" title="没有可查询的 Gateway 节点，请检查节点地址配置。" />}
    <p className="mt-4 text-xs leading-5 text-muted">新版 Gateway 的导出状态不会影响平台调用观测。Prometheus 告警需要另外配置采集及告警规则。</p>
  </section>;
}
