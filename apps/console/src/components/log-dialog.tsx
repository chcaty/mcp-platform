import { useEffect, useRef, type ReactNode } from "react";
import { Dialog, DialogBackdrop, DialogPanel, DialogTitle } from "@headlessui/react";
import { X } from "lucide-react";
import { cx } from "./common";

/**
 * One size for every log popup: 880×620, clamped only when the viewport is
 * smaller than that (a truly fixed box would overflow a laptop-height window).
 * The log pane fills the remaining height and scrolls inside the panel, so a
 * 20-line log and a 5000-line log open the same box instead of stretching the
 * record card they belong to.
 */
export const LOG_DIALOG_PANEL_CLASS = "h-[600px] w-[840px] max-h-[calc(100vh-40px)] max-w-[calc(100vw-40px)]";

export interface LogDialogProps {
  /** Small label above the title, e.g. “构建日志”. */
  kicker: string;
  /** Dialog title; the shell replaces it with `<DialogTitle>` so the modal stays labelled. */
  title: ReactNode;
  /** Monospace identifying line, e.g. `repoId · commit abc123`. */
  subtitle?: string;
  /** Status pill rendered next to the title. */
  status?: ReactNode;
  lines: string[];
  /** True while the log is being (re)read; shown as a hint in the footer. */
  busy?: boolean;
  /** Shown in the log pane when it has nothing to print. */
  placeholder: string;
  /** Left-hand footer text, e.g. when the log was last refreshed. */
  footer?: ReactNode;
  /** Optional log-specific controls rendered before the close button. */
  controls?: ReactNode;
  onClose: () => void;
}

/**
 * Popup body: header, the log pane itself and the footer. Kept separate from the
 * Headless UI shell because `<Dialog>` portals its children and therefore
 * renders nothing under `react-dom/server` — this half stays directly testable.
 */
export function LogDialogBody({ kicker, title, subtitle, status, lines, busy, placeholder, footer, controls, onClose }: LogDialogProps) {
  const paneRef = useRef<HTMLPreElement>(null);
  const text = lines.length ? lines.join("\n") : placeholder;

  useEffect(() => {
    const pane = paneRef.current;
    if (!pane) return;
    // The tail is what matters (a running build/deploy is only interesting at
    // its end), so the pane follows new output — unless the reader scrolled up,
    // which the scroll handler records, so reading history is never yanked away.
    if (pane.dataset.follow !== "off") pane.scrollTop = pane.scrollHeight;
  }, [text]);

  return <>
    <header className="flex items-start gap-3 border-b border-border-subtle px-5 py-3.5 max-sm:px-4">
      <div className="flex min-w-0 flex-1 flex-col gap-1 [&>p]:m-0 [&>p]:text-xs [&>p]:leading-[18px] [&>p]:text-copy">
        <span className="section-kicker">{kicker}</span>
        <div className="flex min-w-0 items-center gap-2 [&>h2]:truncate [&>h2]:text-[15px] [&>h2]:font-semibold">{title}{status}</div>
        {subtitle && <p className="mono truncate" title={subtitle}>{subtitle}</p>}
      </div>
      <button className="icon-button compact" onClick={onClose} aria-label={`关闭${kicker}`} title="关闭"><X size={16} /></button>
    </header>
    <pre
      ref={paneRef}
      data-testid="log-dialog-pane"
      onScroll={(event) => {
        const pane = event.currentTarget;
        pane.dataset.follow = pane.scrollHeight - pane.scrollTop - pane.clientHeight < 24 ? "on" : "off";
      }}
      className="m-0 min-h-0 flex-1 overflow-auto whitespace-pre-wrap break-all bg-surface-muted px-5 py-4 font-mono text-xs leading-5 text-ink [tab-size:2] max-sm:px-4"
    >{text}</pre>
    <div className="flex flex-wrap items-center gap-3 border-t border-border-subtle bg-surface-subtle px-5 py-2.5 max-sm:px-4">
      <span className="min-w-0 flex-1 truncate text-xs text-muted">{busy ? "读取中…" : footer}</span>
      {controls}
      <button className="secondary-button" onClick={onClose}>关闭</button>
    </div>
  </>;
}

/**
 * Modal reader for a build or container log. Both the build record and the
 * deployment record route their logs through this dialog so the two entry
 * points are indistinguishable once open.
 */
export function LogDialog({ open, onClose, title, ...body }: LogDialogProps & { open: boolean }) {
  return <Dialog open={open} onClose={onClose} className="relative z-[var(--ui-z-modal)]">
    <DialogBackdrop className="fixed inset-0 bg-[var(--ui-overlay)] backdrop-blur-[1px]" />
    <div className="fixed inset-0 grid place-items-center p-5 max-sm:p-3">
      <DialogPanel className={cx("flex flex-col overflow-hidden rounded-overlay border border-border-subtle bg-[var(--ui-surface-overlay)] shadow-overlay", LOG_DIALOG_PANEL_CLASS)}>
        <LogDialogBody {...body} title={<DialogTitle as="h2">{title}</DialogTitle>} onClose={onClose} />
      </DialogPanel>
    </div>
  </Dialog>;
}
