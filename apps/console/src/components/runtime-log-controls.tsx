import { Check, Copy, RefreshCw } from "lucide-react";
import { Button } from "./button";
import { SelectControl } from "./select-control";

const lineOptions = [100, 500, 1000].map((count) => ({ value: String(count), label: `最近 ${count} 行` }));

/** Runtime owners retain polling and clipboard state; this toolbar only presents their controls. */
export function RuntimeLogControls({ lineLimit, onLineLimitChange, autoRefresh, onAutoRefreshChange, busy, onRefresh, copied, hasLogs, onCopy }: {
  lineLimit: number;
  onLineLimitChange: (value: number) => void;
  autoRefresh: boolean;
  onAutoRefreshChange: (value: boolean) => void;
  busy: boolean;
  onRefresh: () => void;
  copied: boolean;
  hasLogs: boolean;
  onCopy: () => void;
}) {
  return <>
    <SelectControl className="w-40" ariaLabel="日志行数" value={String(lineLimit)} options={lineOptions} onChange={(value) => onLineLimitChange(Number(value))} />
    <label className="inline-flex min-h-8 cursor-pointer items-center gap-1.5 whitespace-nowrap text-xs text-copy"><input type="checkbox" checked={autoRefresh} onChange={(event) => onAutoRefreshChange(event.target.checked)} />自动刷新</label>
    <Button size="sm" onClick={onRefresh} disabled={busy}><RefreshCw aria-hidden="true" className={busy ? "motion-safe:animate-spin" : undefined} size={14} />刷新</Button>
    <Button size="sm" onClick={onCopy} disabled={!hasLogs}>{copied ? <Check aria-hidden="true" size={14} /> : <Copy aria-hidden="true" size={14} />}{copied ? "已复制" : "复制"}</Button>
  </>;
}
