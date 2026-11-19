/** Runs inside the preview; communicates only document size, never Console APIs. */
import { previewFiles } from "./html-preview-files";

function previewRuntime(token: string, interactive: boolean) {
  let pending = 0;
  let lastHeight = 0;
  let lastWidth = window.innerWidth;
  const measure = () => {
    if (!document.body) return;
    let panelHeight = 0;
    for (const element of document.body.querySelectorAll<HTMLElement>("*")) {
      const overflow = getComputedStyle(element).overflowY;
      if ((overflow === "auto" || overflow === "scroll") && element.scrollHeight > element.clientHeight) {
        const bounds = element.getBoundingClientRect();
        if (interactive) {
          // Expand the frame for viewport-sized app panels, preserving the
          // document's own dropdowns, tables and other scrolling controls.
          if (bounds.top >= 0 && bounds.top <= 32 && bounds.height >= window.innerHeight - 32) panelHeight = Math.max(panelHeight, bounds.top + element.scrollHeight);
        } else {
          element.style.setProperty("height", "auto", "important");
          element.style.setProperty("max-height", "none", "important");
          element.style.setProperty("overflow-y", "visible", "important");
        }
      }
    }
    const body = document.body;
    const style = getComputedStyle(body);
    const margins = (parseFloat(style.marginTop) || 0) + (parseFloat(style.marginBottom) || 0);
    const height = Math.ceil(Math.max(520, panelHeight, body.scrollHeight + margins, body.getBoundingClientRect().height + margins));
    if (height === lastHeight) return;
    lastHeight = height;
    window.parent.postMessage({ type: "html-preview:size", token, height }, "*");
  };
  const schedule = () => { cancelAnimationFrame(pending); pending = requestAnimationFrame(measure); };
  const ready = () => {
    const style = document.createElement("style");
    style.textContent = `${interactive ? "" : "html,body { height: auto !important; min-height: 0 !important; overflow: visible !important; }"} * { scrollbar-width: none !important; } *::-webkit-scrollbar { display: none !important; }`;
    document.head.append(style);
    new MutationObserver(schedule).observe(document.body, { childList: true, characterData: true, subtree: true });
    for (const name of ["load", "toggle", "click", "input", "change"]) document.addEventListener(name, schedule, true);
    void document.fonts?.ready.then(schedule);
    schedule();
  };
  window.addEventListener("message", (event) => {
    if (event.source === window.parent && event.data?.type === "html-preview:measure" && event.data.token === token) schedule();
  });
  window.addEventListener("resize", () => {
    // Height updates originate here; do not feed vh-based layouts into a loop.
    if (window.innerWidth !== lastWidth) { lastWidth = window.innerWidth; schedule(); }
  });
  const error = (message: string) => window.parent.postMessage({ type: "html-preview:error", token, message }, "*");
  window.addEventListener("error", (event: Event) => {
    if (event instanceof ErrorEvent) error(event.message);
    else if (event.target instanceof HTMLScriptElement || event.target instanceof HTMLLinkElement) error(`资源加载失败：${event.target.getAttribute("src") ?? event.target.getAttribute("href")}`);
  }, true);
  window.addEventListener("unhandledrejection", (event) => error(event.reason instanceof Error ? event.reason.message : String(event.reason)));
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", ready, { once: true });
  else ready();
}

export function htmlPreviewDocument(html: string, token: string, interactive: boolean, fileBase?: string): string {
  // Static resource previews allow only the sizing bootstrap. Skill previews run
  // their own scripts too; neither mode receives same-origin access.
  const policy = interactive ? "" : `<meta http-equiv="Content-Security-Policy" content="script-src 'nonce-${token}'; object-src 'none'; base-uri 'none'; form-action 'none'">`;
  const files = interactive && fileBase ? `(${previewFiles.toString()})(${JSON.stringify(token)},${JSON.stringify(fileBase)});` : "";
  return `<!doctype html>${policy}<script nonce="${token}">${files}(${previewRuntime.toString()})(${JSON.stringify(token)},${interactive})</script>${html}`;
}
