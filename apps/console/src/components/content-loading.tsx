import { cx } from "../lib/classnames";

export function ContentLoading({ label = "正在加载页面…", className }: { label?: string; className?: string }) {
  return <div role="status" aria-label={label} className={cx("space-y-4 py-4", className)}>
    <span className="sr-only">{label}</span>
    <div aria-hidden="true" className="space-y-4 motion-safe:animate-pulse">
      {[0, 1, 2].map((row) => <div key={row} className="space-y-3 rounded-card border border-border-subtle bg-surface p-5">
        <div className="h-4 w-1/3 rounded-ui bg-surface-strong" />
        <div className="h-3 w-2/3 rounded-ui bg-surface-muted" />
        <div className="h-3 w-1/2 rounded-ui bg-surface-muted" />
      </div>)}
    </div>
  </div>;
}
