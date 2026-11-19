import { useEffect, useMemo, useRef, useState } from "react";
import { htmlPreviewDocument } from "../lib/html-preview-document";

/** Scripts run in an opaque-origin frame, without access to the Console document. */
export function HtmlPreview({ html, title, interactive = false }: { html: string; title: string; interactive?: boolean }) {
  const frame = useRef<HTMLIFrameElement>(null);
  const token = useMemo(() => globalThis.crypto?.randomUUID?.().replaceAll("-", "") ?? Math.random().toString(36).slice(2), [html, interactive]);
  const source = useMemo(() => htmlPreviewDocument(html, token, interactive), [html, token, interactive]);
  const [size, setSize] = useState<{ token: string; height: number }>();
  useEffect(() => {
    const receive = (event: MessageEvent) => {
      if (event.source !== frame.current?.contentWindow || event.data?.type !== "html-preview:size" || event.data.token !== token) return;
      const height = event.data.height;
      if (typeof height !== "number" || !Number.isFinite(height) || height < 0) return;
      const next = Math.max(520, Math.ceil(height));
      setSize((current) => current?.token === token && current.height === next ? current : { token, height: next });
    };
    window.addEventListener("message", receive);
    return () => window.removeEventListener("message", receive);
  }, [token]);
  return <div className="bg-white"><iframe ref={frame} className="block w-full border-0 bg-white" style={{ height: size?.token === token ? size.height : 520 }}
    sandbox={interactive ? "allow-scripts allow-forms allow-downloads" : "allow-scripts"} srcDoc={source}
    allow={interactive ? "fullscreen" : undefined} allowFullScreen={interactive}
    onLoad={() => frame.current?.contentWindow?.postMessage({ type: "html-preview:measure", token }, "*")} title={`${title} 安全预览`} /></div>;
}
