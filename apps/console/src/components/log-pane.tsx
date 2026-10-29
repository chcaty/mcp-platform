import { useEffect, useRef } from "react";

/** Follow live output until the reader scrolls away from the bottom. Keeping
 * the effect with the pane also handles dialogs mounted through a portal. */
export function LogPane({ text, className, testId }: { text: string; className: string; testId: string }) {
  const paneRef = useRef<HTMLPreElement>(null);

  useEffect(() => {
    const pane = paneRef.current;
    if (pane && pane.dataset.follow !== "off") pane.scrollTop = pane.scrollHeight;
  }, [text]);

  return <pre
    ref={paneRef}
    data-testid={testId}
    onScroll={(event) => {
      const pane = event.currentTarget;
      pane.dataset.follow = pane.scrollHeight - pane.scrollTop - pane.clientHeight < 24 ? "on" : "off";
    }}
    className={className}
  >{text}</pre>;
}
