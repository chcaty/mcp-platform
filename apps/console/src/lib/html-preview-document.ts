/** Runs inside the preview; communicates only document size, never Console APIs. */
function previewRuntime(token: string) {
  let pending = 0;
  let lastHeight = 0;
  let lastWidth = window.innerWidth;
  const measure = () => {
    if (!document.body) return;
    for (const element of document.body.querySelectorAll<HTMLElement>("*")) {
      const overflow = getComputedStyle(element).overflowY;
      if ((overflow === "auto" || overflow === "scroll") && element.scrollHeight > element.clientHeight) {
        element.style.setProperty("height", "auto", "important");
        element.style.setProperty("max-height", "none", "important");
        element.style.setProperty("overflow-y", "visible", "important");
      }
    }
    const body = document.body;
    const style = getComputedStyle(body);
    const margins = (parseFloat(style.marginTop) || 0) + (parseFloat(style.marginBottom) || 0);
    const height = Math.ceil(Math.max(520, body.scrollHeight + margins, body.getBoundingClientRect().height + margins));
    if (height === lastHeight) return;
    lastHeight = height;
    window.parent.postMessage({ type: "html-preview:size", token, height }, "*");
  };
  const schedule = () => { cancelAnimationFrame(pending); pending = requestAnimationFrame(measure); };
  const ready = () => {
    const style = document.createElement("style");
    style.textContent = "html,body { height: auto !important; min-height: 0 !important; overflow: visible !important; } * { scrollbar-width: none !important; } *::-webkit-scrollbar { display: none !important; }";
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
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", ready, { once: true });
  else ready();
}

export function htmlPreviewDocument(html: string, token: string, interactive: boolean): string {
  // Static resource previews allow only the sizing bootstrap. Skill previews run
  // their own scripts too; neither mode receives same-origin access.
  const policy = interactive ? "" : `<meta http-equiv="Content-Security-Policy" content="script-src 'nonce-${token}'; object-src 'none'; base-uri 'none'; form-action 'none'">`;
  return `<!doctype html>${policy}<script nonce="${token}">(${previewRuntime.toString()})(${JSON.stringify(token)})</script>${html}`;
}
