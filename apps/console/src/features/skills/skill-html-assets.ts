import { parse } from "es-module-lexer/js";
import valueParser from "postcss-value-parser";
import type { SkillFileContent } from "../../model";
import { skillFileBlob, skillFileText } from "./skill-file-format";
import { skillAssetPath, skillAssetUrl } from "./skill-path";

type ReadFile = (path: string) => Promise<SkillFileContent>;

function dataUrl(blob: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result));
    reader.onerror = () => reject(reader.error);
    reader.readAsDataURL(blob);
  });
}

/** Prepare only referenced files. Data URLs remain usable in opaque-origin frames. */
export async function prepareSkillHtml(html: string, filename: string, files: ReadonlySet<string>, read: ReadFile): Promise<string> {
  const doc = new DOMParser().parseFromString(html, "text/html");
  const modules = new Map<string, string>();
  const pending: Promise<void>[] = [];
  const assets = new Map<string, Promise<string>>();
  const readText = async (path: string) => {
    const text = skillFileText(await read(path));
    if (text === undefined) throw new Error(`引用文件不是可读取的文本：${path}`);
    return text;
  };
  const local = (base: string, reference: string, module = false) => {
    if (!reference || reference.startsWith("#") || /^(?:[a-z][a-z0-9+.-]*:|\/\/)/i.test(reference)) return;
    const path = skillAssetPath(base, reference);
    if (module && !reference.startsWith(".") && !reference.startsWith("/") && (!path || !files.has(path))) return;
    if (!path || !files.has(path)) throw new Error(`Skill 中找不到引用文件：${reference}（来自 ${base}）`);
    return path;
  };
  const queueModule = (path: string) => {
    if (modules.has(path)) return;
    modules.set(path, "");
    const job = (async () => { modules.set(path, await script(await readText(path), path)); })();
    // Dependencies can fail while another HTML asset is still being prepared.
    // Attach a handler now; awaiting the job below still reports the failure.
    void job.catch(() => {});
    pending.push(job);
  };
  const script = async (source: string, base: string) => {
    const edits: { start: number; end: number; value: string }[] = [];
    for (const entry of parse(source)[0]) {
      if (entry.d === -2 && source.slice(entry.e, entry.e + 4) === ".url") {
        edits.push({ start: entry.s, end: entry.e + 4, value: JSON.stringify(skillAssetUrl(base)) });
      } else if (entry.n) {
        const path = local(base, entry.n, true);
        if (!path) continue;
        queueModule(path);
        const url = skillAssetUrl(path);
        edits.push({ start: entry.s, end: entry.e, value: entry.d >= 0 ? JSON.stringify(url) : url });
      }
    }
    for (const edit of edits.sort((a, b) => b.start - a.start)) source = source.slice(0, edit.start) + edit.value + source.slice(edit.end);
    return source;
  };
  const asset = (path: string, chain: string[] = []): Promise<string> => {
    if (chain.includes(path)) return Promise.resolve("data:text/css,");
    if (/\.css$/i.test(path)) return readText(path).then(async (text) => dataUrl(new Blob([await css(text, path, [...chain, path])], { type: "text/css" })));
    let cached = assets.get(path);
    if (!cached) {
      cached = (async () => {
        const file = await read(path);
        return dataUrl(skillFileBlob(file));
      })();
      assets.set(path, cached);
    }
    return cached;
  };
  const css = async (source: string, base: string, chain: string[] = []) => {
    const parsed = valueParser(source);
    const work: Promise<void>[] = [];
    parsed.walk((node, index, siblings) => {
      const previous = siblings.slice(0, index).filter((item) => item.type !== "space" && item.type !== "comment").at(-1);
      if (node.type === "function" && node.value.toLowerCase() === "url") {
        const child = node.nodes.find((item) => item.type === "word" || item.type === "string");
        if (child) { const path = local(base, child.value); if (path) work.push(asset(path, chain).then((url) => { child.value = url; })); }
      } else if (node.type === "string" && previous?.value === "@import") {
        const path = local(base, node.value); if (path) work.push(asset(path, chain).then((url) => { node.value = url; }));
      }
    });
    await Promise.all(work);
    return parsed.toString();
  };

  for (const element of doc.querySelectorAll("script[src],link[href],img[src],source[src],audio[src],video[src],[poster],input[type=image][src]")) {
    const attribute = element.hasAttribute("src") ? "src" : element.hasAttribute("poster") ? "poster" : "href";
    if (element.tagName === "LINK" && !element.getAttribute("rel")?.split(/\s+/).some((rel) => ["stylesheet", "icon", "modulepreload", "preload"].includes(rel))) continue;
    const path = local(filename, element.getAttribute(attribute) ?? "");
    if (!path) continue;
    if (element.tagName === "SCRIPT") {
      element.setAttribute("src", await dataUrl(new Blob([await script(await readText(path), path)], { type: "text/javascript" })));
    } else element.setAttribute(attribute, await asset(path));
    element.removeAttribute("integrity");
    element.removeAttribute("crossorigin");
  }
  for (const element of doc.querySelectorAll("style,[style]")) {
    if (element.tagName === "STYLE") element.textContent = await css(element.textContent ?? "", filename);
    if (element.hasAttribute("style")) element.setAttribute("style", await css(element.getAttribute("style")!, filename));
  }
  for (const element of doc.querySelectorAll("script:not([src])")) {
    const type = element.getAttribute("type")?.toLowerCase();
    if (!type || ["module", "text/javascript", "application/javascript"].includes(type)) element.textContent = await script(element.textContent ?? "", filename);
  }
  for (let index = 0; index < pending.length; index++) await pending[index];
  if (modules.size) {
    const imports: Record<string, string> = {};
    for (const [path, source] of modules) imports[skillAssetUrl(path)] = await dataUrl(new Blob([source], { type: "text/javascript" }));
    const map = doc.createElement("script"); map.type = "importmap"; map.textContent = JSON.stringify({ imports }).replaceAll("<", "\\u003c");
    doc.head.prepend(map);
  }
  return `<!doctype html>${doc.documentElement.outerHTML}`;
}
