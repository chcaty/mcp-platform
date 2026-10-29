import { useEffect, useRef, useState } from "react";
import { ArrowDownToLine, Pause, WrapText } from "lucide-react";
import { cx } from "./common";

/** Follow live output until the reader scrolls away from the bottom. Keeping
 * the effect with the pane also handles dialogs mounted through a portal. */
export function LogPane({ text, className, testId }: { text: string; className: string; testId: string }) {
  const paneRef = useRef<HTMLPreElement>(null);
  const [following, setFollowing] = useState(true);
  const [wrap, setWrap] = useState(true);

  useEffect(() => {
    const pane = paneRef.current;
    if (pane && pane.dataset.follow !== "off") pane.scrollTop = pane.scrollHeight;
  }, [text, wrap]);

  const toggleFollow = () => {
    const pane = paneRef.current;
    if (!pane) return;
    pane.dataset.follow = following ? "off" : "on";
    if (!following) pane.scrollTop = pane.scrollHeight;
    setFollowing(!following);
  };

  return <div className="flex min-h-0 flex-1 flex-col">
    <div className="flex flex-none flex-wrap items-center justify-between gap-2 border-b border-border-subtle bg-surface-subtle px-4 py-1.5">
      <span className="text-xs text-muted">{following ? "跟随最新输出" : "已暂停跟随 · 可阅读历史"}</span>
      <div className="flex items-center gap-1">
        <button type="button" className="secondary-button compact" onClick={toggleFollow}>
          {following ? <Pause aria-hidden="true" size={14} /> : <ArrowDownToLine aria-hidden="true" size={14} />}
          {following ? "暂停跟随" : "跳到最新"}
        </button>
        <button type="button" aria-pressed={wrap} className={cx("secondary-button compact", wrap && "bg-surface-muted")} onClick={() => setWrap(!wrap)}>
          <WrapText aria-hidden="true" size={14} />自动换行
        </button>
      </div>
    </div>
    <pre
      ref={paneRef}
      data-testid={testId}
      tabIndex={0}
      aria-label="日志输出"
      onScroll={(event) => {
        const pane = event.currentTarget;
        const nearBottom = pane.scrollHeight - pane.scrollTop - pane.clientHeight < 24;
        pane.dataset.follow = nearBottom ? "on" : "off";
        setFollowing(nearBottom);
      }}
      className={cx(className, "focus-visible:outline-2 focus-visible:outline-accent focus-visible:-outline-offset-2", wrap ? "whitespace-pre-wrap break-all" : "whitespace-pre")}
    >{text}</pre>
  </div>;
}
