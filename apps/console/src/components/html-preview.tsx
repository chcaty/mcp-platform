import { useEffect, useMemo, useRef, useState } from "react";
import { htmlPreviewDocument } from "../lib/html-preview-document";
import { InlineNotice } from "./inline-notice";

/** Scripts run in an opaque-origin frame, without access to the Console document. */
export function HtmlPreview({ html, title, interactive = false, fileBase, readFile, onOpenFile }: {
  html: string; title: string; interactive?: boolean; fileBase?: string;
  readFile?: (path: string) => Promise<Blob>; onOpenFile?: (path: string) => void;
}) {
  const frame = useRef<HTMLIFrameElement>(null);
  const token = useMemo(() => globalThis.crypto?.randomUUID?.().replaceAll("-", "") ?? Math.random().toString(36).slice(2), [html, interactive]);
  const source = useMemo(() => htmlPreviewDocument(html, token, interactive, fileBase), [html, token, interactive, fileBase]);
  const [size, setSize] = useState<{ token: string; height: number }>();
  const [errors, setErrors] = useState<{ token: string; messages: string[] }>();
  const handlers = useRef({ readFile, onOpenFile });
  handlers.current = { readFile, onOpenFile };
  useEffect(() => {
    let active = true;
    const report = (message: string) => setErrors((previous) => ({ token, messages: [...new Set([...(previous?.token === token ? previous.messages : []), message.slice(0, 500)])].slice(-3) }));
    const receive = (event: MessageEvent) => {
      if (event.source !== frame.current?.contentWindow || event.data?.token !== token) return;
      if (event.data.type === "html-preview:error" && typeof event.data.message === "string") { report(event.data.message); return; }
      if (event.data.type === "html-preview:open" && typeof event.data.url === "string") {
        try { handlers.current.onOpenFile?.(event.data.url); } catch (error) { report(String(error)); }
        return;
      }
      if (event.data.type === "html-preview:fetch" && typeof event.data.url === "string" && Number.isSafeInteger(event.data.id)) {
        const { id, url } = event.data;
        void (async () => {
          try {
            if (!handlers.current.readFile) throw new Error("此预览没有文件读取入口");
            const body = await handlers.current.readFile(url);
            if (active) frame.current?.contentWindow?.postMessage({ type: "html-preview:file", token, id, body }, "*");
          } catch (error) {
            if (active) frame.current?.contentWindow?.postMessage({ type: "html-preview:file", token, id, error: error instanceof Error ? error.message : String(error) }, "*");
          }
        })();
        return;
      }
      if (event.data.type !== "html-preview:size") return;
      const height = event.data.height;
      if (typeof height !== "number" || !Number.isFinite(height) || height < 0) return;
      const next = Math.max(520, Math.ceil(height));
      setSize((current) => current?.token === token && current.height === next ? current : { token, height: next });
    };
    window.addEventListener("message", receive);
    return () => { active = false; window.removeEventListener("message", receive); };
  }, [token]);
  return <div className="bg-white">{errors?.token === token && <InlineNotice tone="warning">{errors.messages.map((message) => <p key={message}>预览运行错误：{message}</p>)}</InlineNotice>}<iframe ref={frame} className="block w-full border-0 bg-white" style={{ height: size?.token === token ? size.height : 520 }}
    sandbox={interactive ? "allow-scripts allow-forms allow-downloads" : "allow-scripts"} srcDoc={source}
    allow={interactive ? "fullscreen" : undefined} allowFullScreen={interactive}
    onLoad={() => frame.current?.contentWindow?.postMessage({ type: "html-preview:measure", token }, "*")} title={`${title} 安全预览`} /></div>;
}
