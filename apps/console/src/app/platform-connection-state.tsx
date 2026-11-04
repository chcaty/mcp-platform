import { RefreshCw, ServerCrash } from "lucide-react";
import { Button } from "../components/button";

export function PlatformConnectionState({ connecting, error, hasContent, onRetry }: {
  connecting: boolean;
  error?: string;
  hasContent: boolean;
  onRetry: () => void;
}) {
  if (error) {
    return <div className="mb-4 flex items-start gap-3 rounded-card border border-danger-border bg-danger-soft p-4 text-danger" role="alert">
      <span className="grid size-9 flex-none place-items-center rounded-ui bg-surface"><ServerCrash size={17} /></span>
      <div className="min-w-0 flex-1">
        <strong className="text-[13px] font-semibold">平台连接失败</strong>
        <p className="mt-1 break-words text-xs leading-5">{error}</p>
        {hasContent && <p className="mt-1 text-xs leading-5">当前继续显示上一次成功加载的数据。</p>}
      </div>
      <Button className="flex-none" onClick={onRetry} disabled={connecting}><RefreshCw size={15} className={connecting ? "spin" : ""} />{connecting ? "连接中…" : "重新连接"}</Button>
    </div>;
  }

  if (connecting && !hasContent) {
    return <div className="grid min-h-52 place-items-center rounded-card border border-border bg-surface text-center shadow-card">
      <div><RefreshCw className="mx-auto mb-3 animate-spin text-accent" size={20} /><strong className="text-[13px] font-medium text-ink">正在连接 MCP Platform</strong><p className="mt-1 text-xs text-muted">正在读取服务目录与运行状态…</p></div>
    </div>;
  }

  return null;
}
