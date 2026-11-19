/** A read-only fetch adapter for the current Skill's files, inside the iframe. */
export function previewFiles(token: string, filename: string) {
  const origin = "https://skill-preview.invalid";
  const base = `${origin}/${filename.split("/").map(encodeURIComponent).join("/")}`;
  const nativeFetch = window.fetch.bind(window);
  let sequence = 0;
  const pending = new Map<number, { resolve: (blob: Blob) => void; reject: (error: Error) => void }>();
  window.addEventListener("message", (event) => {
    if (event.source !== window.parent || event.data?.token !== token || event.data.type !== "html-preview:file") return;
    const request = pending.get(event.data.id);
    if (!request) return;
    pending.delete(event.data.id);
    if (event.data.error) request.reject(new Error(String(event.data.error)));
    else request.resolve(event.data.body);
  });
  window.fetch = async (input, options) => {
    const request = input instanceof Request ? input : undefined;
    const url = new URL(request?.url ?? String(input), base);
    if (url.origin !== origin) return nativeFetch(input, options);
    const method = (options?.method ?? request?.method ?? "GET").toUpperCase();
    if (method !== "GET" && method !== "HEAD") throw new TypeError("Skill 预览附件只支持读取");
    const signal = options?.signal ?? request?.signal;
    signal?.throwIfAborted();
    const id = ++sequence;
    const body = await new Promise<Blob>((resolve, reject) => {
      const finish = () => { clearTimeout(timer); signal?.removeEventListener("abort", abort); pending.delete(id); };
      const abort = () => { finish(); reject(signal?.reason ?? new DOMException("Aborted", "AbortError")); };
      const timer = setTimeout(() => { finish(); reject(new Error("读取 Skill 附件超时")); }, 30_000);
      pending.set(id, { resolve: (blob) => { finish(); resolve(blob); }, reject: (error) => { finish(); reject(error); } });
      signal?.addEventListener("abort", abort, { once: true });
      window.parent.postMessage({ type: "html-preview:fetch", token, id, url: url.href }, "*");
    });
    return new Response(method === "HEAD" ? null : body, { headers: { "Content-Type": body.type } });
  };
  document.addEventListener("click", (event) => {
    const link = event.target instanceof Element ? event.target.closest("a[href]") : null;
    const href = link?.getAttribute("href");
    if (!href || href.startsWith("#") || /^(?:[a-z][a-z0-9+.-]*:|\/\/)/i.test(href) || link?.hasAttribute("download")) return;
    event.preventDefault();
    window.parent.postMessage({ type: "html-preview:open", token, url: new URL(href, base).href }, "*");
  });
}
