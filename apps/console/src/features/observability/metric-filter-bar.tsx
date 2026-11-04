import { Button } from "../../components/button";
import { SelectControl } from "../../components/select-control";
import { defaultMetricFilters, type MetricFilters, type ToolMetricsView } from "./model";

function includeSelection(values: string[] = [], selected: string): string[] {
  return selected && !values.includes(selected) ? [...values, selected] : values;
}

/** Keep active filters selectable when nodes restart or their available facets change. */
export function MetricFilterBar({ filters, options, serviceNames, onChange }: {
  filters: MetricFilters;
  options?: ToolMetricsView["options"];
  serviceNames: Map<string, string>;
  onChange: (filters: MetricFilters) => void;
}) {
  const serverIds = includeSelection(options?.servers, filters.serverId);
  const tools = includeSelection(options?.tools, filters.tool);
  const nodeIds = includeSelection(options?.nodes, filters.nodeId);
  const changed = Object.entries(defaultMetricFilters).some(([key, value]) => filters[key as keyof MetricFilters] !== value);
  return <div className="mb-3 grid flex-none grid-cols-2 items-center gap-2 lg:flex lg:flex-wrap">
    <SelectControl value={filters.windowMinutes} onChange={(windowMinutes) => onChange({ ...filters, windowMinutes })} ariaLabel="观测时间范围" className="min-w-0 lg:w-40" options={[
      { value: "15", label: "最近 15 分钟" }, { value: "30", label: "最近 30 分钟" }, { value: "60", label: "最近 60 分钟" },
    ]} />
    <SelectControl value={filters.serverId} onChange={(serverId) => onChange({ ...filters, serverId, tool: "" })} ariaLabel="筛选观测服务" className="min-w-0 lg:w-48" options={[
      { value: "", label: "全部服务" }, ...serverIds.map((id) => ({ value: id, label: serviceNames.get(id) ?? id })),
    ]} />
    <SelectControl value={filters.tool} onChange={(tool) => onChange({ ...filters, tool })} ariaLabel="筛选观测工具" className="min-w-0 lg:w-48" options={[
      { value: "", label: "全部工具" }, ...tools.map((tool) => ({ value: tool, label: tool })),
    ]} />
    <SelectControl value={filters.nodeId} onChange={(nodeId) => onChange({ ...filters, nodeId })} ariaLabel="筛选 Gateway 节点" className="min-w-0 lg:w-44" options={[
      { value: "", label: "全部节点" }, ...nodeIds.map((id) => ({ value: id, label: id })),
    ]} />
    {changed && <Button size="sm" onClick={() => onChange(defaultMetricFilters)}>重置筛选</Button>}
  </div>;
}
