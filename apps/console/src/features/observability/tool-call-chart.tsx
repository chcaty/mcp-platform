import { useState } from "react";
import { BarChart3 } from "lucide-react";
import type { ToolMetricMinute } from "./model";

const MINUTE_MS = 60_000;
const number = new Intl.NumberFormat("zh-CN");
const time = new Intl.DateTimeFormat("zh-CN", { hour: "2-digit", minute: "2-digit" });

export function toolMinuteBuckets(recent: ToolMetricMinute[], windowMinutes: number, generatedAt: number) {
  const currentMinute = Math.floor(generatedAt / MINUTE_MS) * MINUTE_MS;
  const firstMinute = currentMinute - (windowMinutes - 1) * MINUTE_MS;
  const buckets = Array.from({ length: windowMinutes }, (_, index) => ({
    minuteStart: firstMinute + index * MINUTE_MS, success: 0, error: 0, durationSum: 0, count: 0,
  }));
  for (const item of recent) {
    const index = (item.minuteStart - firstMinute) / MINUTE_MS;
    if (!Number.isInteger(index) || index < 0 || index >= windowMinutes) continue;
    const bucket = buckets[index]!;
    bucket.success += item.success;
    bucket.error += item.error;
    bucket.durationSum += item.durationSum;
    bucket.count += item.count;
  }
  return buckets;
}

export function ToolCallChart({ recent, serviceNames, windowMinutes, generatedAt }: {
  recent: ToolMetricMinute[];
  serviceNames: Map<string, string>;
  windowMinutes: 15 | 30 | 60;
  generatedAt: number;
}) {
  const [selectedMinute, setSelectedMinute] = useState<number>();
  const buckets = toolMinuteBuckets(recent, windowMinutes, generatedAt);
  const firstMinute = buckets[0]!.minuteStart;
  const currentMinute = buckets[buckets.length - 1]!.minuteStart;
  const peak = Math.max(1, ...buckets.map((bucket) => bucket.count));
  const total = buckets.reduce((sum, bucket) => sum + bucket.count, 0);
  const errors = buckets.reduce((sum, bucket) => sum + bucket.error, 0);
  const selected = selectedMinute === undefined ? undefined : buckets.find((bucket) => bucket.minuteStart === selectedMinute);
  const details = selected ? recent.filter((item) => item.minuteStart === selected.minuteStart)
    .sort((a, b) => b.count - a.count || a.serverId.localeCompare(b.serverId) || a.tool.localeCompare(b.tool)) : [];

  return <section className="rounded-card border border-border bg-surface shadow-card" aria-label={`最近 ${windowMinutes} 分钟工具调用趋势`}>
    <div className="flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-4 py-4">
      <div>
        <h3 className="flex items-center gap-2 text-sm font-semibold text-ink"><BarChart3 aria-hidden="true" size={16} />调用趋势</h3>
        <p className="mt-1 text-xs text-muted">最近 {windowMinutes} 分钟，每柱 1 分钟。选择柱形可查看该分钟的工具明细。</p>
      </div>
      <div className="flex items-center gap-4 text-xs text-muted" aria-label="图例">
        <span className="inline-flex items-center gap-1.5"><span aria-hidden="true" className="size-2.5 rounded-sm bg-accent" />成功</span>
        <span className="inline-flex items-center gap-1.5"><span aria-hidden="true" className="size-2.5 rounded-sm bg-danger" />错误</span>
      </div>
    </div>
    <div className="px-4 py-5">
      <div className="mb-4 flex flex-wrap gap-x-6 gap-y-1 text-xs text-muted">
        <span>窗口调用 <strong className="font-semibold tabular-nums text-ink">{number.format(total)}</strong></span>
        <span>错误 <strong className="font-semibold tabular-nums text-danger">{number.format(errors)}</strong></span>
        <span>每分钟峰值 <strong className="font-semibold tabular-nums text-ink">{number.format(Math.max(...buckets.map((bucket) => bucket.count)))}</strong></span>
      </div>
      <div className="relative h-44 border-b border-border-subtle">
        <div className="pointer-events-none absolute inset-x-0 top-0 border-t border-dashed border-border-subtle" />
        <div className="pointer-events-none absolute inset-x-0 top-1/2 border-t border-dashed border-border-subtle" />
        <div className="relative grid h-full items-end gap-px" style={{ gridTemplateColumns: `repeat(${windowMinutes}, minmax(0, 1fr))` }}>
          {buckets.map((bucket) => {
            const label = `${time.format(bucket.minuteStart)}：调用 ${number.format(bucket.count)}，成功 ${number.format(bucket.success)}，错误 ${number.format(bucket.error)}${bucket.count ? `，平均耗时 ${Math.round(bucket.durationSum / bucket.count * 1_000)} ms` : ""}`;
            return <button key={bucket.minuteStart} type="button" title={label} aria-label={label}
              aria-pressed={selected?.minuteStart === bucket.minuteStart}
              onClick={() => setSelectedMinute(bucket.minuteStart)}
              className="group flex h-full min-w-0 flex-col justify-end">
              <span aria-hidden="true" className="block w-full bg-danger group-hover:opacity-75" style={{ height: `${bucket.error / peak * 100}%` }} />
              <span aria-hidden="true" className="block w-full bg-accent group-hover:opacity-75" style={{ height: `${bucket.success / peak * 100}%` }} />
              {bucket.count === 0 && <span aria-hidden="true" className="block h-0.5 w-full bg-surface-muted" />}
            </button>;
          })}
        </div>
      </div>
      <div className="mt-2 flex justify-between text-[11px] tabular-nums text-muted">
        <span>{time.format(firstMinute)}</span><span>{time.format(firstMinute + Math.floor(windowMinutes / 2) * MINUTE_MS)}</span><span>{time.format(currentMinute)}</span>
      </div>
      {total === 0 && <p className="mt-4 text-center text-xs text-muted">所选时间范围内暂无调用记录。</p>}
    </div>
    {selected && <div className="border-t border-border-subtle px-4 py-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h4 className="text-sm font-semibold text-ink">{time.format(selected.minuteStart)} – {time.format(selected.minuteStart + MINUTE_MS)} 明细</h4>
        <span className="text-xs tabular-nums text-muted">{number.format(selected.count)} 次调用 · {number.format(selected.error)} 次错误
          {selected.count > 0 && ` · 平均 ${Math.round(selected.durationSum / selected.count * 1_000)} ms`}</span>
      </div>
      {details.length > 0 ? <div className="mt-3 max-h-60 overflow-auto"><table className="w-full min-w-[480px] text-left text-xs">
        <thead className="text-muted"><tr><th className="py-1 font-medium">服务</th><th className="py-1 font-medium">工具</th>
          <th className="py-1 text-right font-medium">调用</th><th className="py-1 text-right font-medium">错误</th>
          <th className="py-1 text-right font-medium">平均耗时</th></tr></thead>
        <tbody>{details.map((item) => <tr key={JSON.stringify([item.serverId, item.tool])} className="border-t border-border-subtle text-copy">
          <td className="py-2 pr-3">{serviceNames.get(item.serverId) ?? item.serverId}</td><td className="py-2 pr-3 font-mono">{item.tool}</td>
          <td className="py-2 text-right tabular-nums">{number.format(item.count)}</td><td className="py-2 text-right tabular-nums">{number.format(item.error)}</td>
          <td className="py-2 text-right tabular-nums">{item.count ? `${Math.round(item.durationSum / item.count * 1_000)} ms` : "—"}</td>
        </tr>)}</tbody>
      </table></div> : <p className="mt-3 text-xs text-muted">这一分钟没有调用。</p>}
    </div>}
  </section>;
}
