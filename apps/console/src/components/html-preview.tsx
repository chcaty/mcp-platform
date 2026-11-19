import { useEffect, useRef } from "react";

/** Fit static content to the page, including templates with scrolling sidebars. */
function fitPreview(frame: HTMLIFrameElement): () => void {
  let doc: Document | null;
  try { doc = frame.contentDocument; } catch { return () => {}; }
  if (!doc?.body) return () => {};
  const preview = doc;
  const style = preview.createElement("style");
  style.textContent = "html,body { height: auto !important; overflow: visible !important; } * { scrollbar-width: none !important; } *::-webkit-scrollbar { display: none !important; }";
  preview.head.append(style);
  let disposed = false;
  let pending = 0;
  let width = frame.clientWidth;
  const measure = () => {
    if (disposed || !frame.isConnected) return;
    // Measure from a stable viewport so vh-based layouts cannot grow on each fit.
    frame.style.height = "520px";
    for (const element of preview.body.querySelectorAll<HTMLElement>("*")) {
      const overflow = preview.defaultView?.getComputedStyle(element).overflowY;
      if ((overflow === "auto" || overflow === "scroll") && element.scrollHeight > element.clientHeight) {
        element.style.setProperty("height", "auto", "important");
        element.style.setProperty("max-height", "none", "important");
        element.style.setProperty("overflow-y", "visible", "important");
      }
    }
    frame.style.height = `${Math.ceil(Math.max(520, preview.documentElement.scrollHeight, preview.body.scrollHeight))}px`;
  };
  const schedule = () => {
    cancelAnimationFrame(pending);
    pending = requestAnimationFrame(measure);
  };
  const resize = new ResizeObserver(() => {
    if (frame.clientWidth !== width) { width = frame.clientWidth; schedule(); }
  });
  resize.observe(frame);
  preview.addEventListener("load", schedule, true);
  preview.addEventListener("toggle", schedule, true);
  void preview.fonts?.ready.then(() => { if (!disposed) schedule(); });
  measure();
  return () => {
    disposed = true;
    cancelAnimationFrame(pending);
    resize.disconnect();
    preview.removeEventListener("load", schedule, true);
    preview.removeEventListener("toggle", schedule, true);
  };
}

/** Scripts and forms stay disabled. Same-origin access lets the host measure size. */
export function HtmlPreview({ html, title }: { html: string; title: string }) {
  const cleanup = useRef<() => void>(() => {});
  useEffect(() => () => cleanup.current(), []);
  return <div className="bg-white"><iframe className="block min-h-[520px] w-full border-0 bg-white" sandbox="allow-same-origin" srcDoc={html}
    onLoad={(event) => { cleanup.current(); cleanup.current = fitPreview(event.currentTarget); }} title={`${title} 安全预览`} /></div>;
}
