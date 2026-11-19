// @vitest-environment jsdom
import { expect, it, vi } from "vitest";
import { prepareSkillHtml } from "../../../src/features/skills/skill-html-assets";
import { skillAssetPath, skillAssetUrl } from "../../../src/features/skills/skill-path";
import type { SkillFileContent } from "../../../src/model";

function fixture(contents: Record<string, string>) {
  const read = vi.fn(async (path: string): Promise<SkillFileContent> => {
    if (!(path in contents)) throw Error(`unexpected file ${path}`);
    return { path, mediaType: "text/plain", encoding: "utf8", content: contents[path]! };
  });
  return { read, files: new Set(Object.keys(contents)) };
}
const decode = (url: string) => atob(url.slice(url.indexOf(",") + 1));

it("prepares local scripts, nested CSS and SVG images without reading unrelated files", async () => {
  const { read, files } = fixture({ "pages/main.js": "window.loaded = true;", "styles/main.css": '@import "./theme.css"; .hero { background: url("../images/logo.svg"); }', "styles/theme.css": ".hero { color: green; }", "images/logo.svg": '<svg xmlns="http://www.w3.org/2000/svg" />', "unused.txt": "not requested" });
  const html = await prepareSkillHtml('<link rel="stylesheet" href="../styles/main.css"><img src="../images/logo.svg"><script src="./main.js"></script>', "pages/index.html", files, read);
  const doc = new DOMParser().parseFromString(html, "text/html");
  expect(decode(doc.querySelector("script")!.getAttribute("src")!)).toContain("window.loaded = true");
  expect(decode(doc.querySelector("link")!.getAttribute("href")!)).toContain("data:image/svg+xml;base64,");
  expect(doc.querySelector("img")!.getAttribute("src")).toContain("data:image/svg+xml;base64,");
  expect(read.mock.calls.map(([path]) => path)).not.toContain("unused.txt");
});

it("resolves module cycles and literal dynamic imports through an import map", async () => {
  const { read, files } = fixture({ "pages/a.js": 'import "./b.js"; export const a = 1;', "pages/b.js": 'import "./a.js"; export const b = () => import("./c.js");', "pages/c.js": "export default 3;" });
  const html = await prepareSkillHtml('<script type="module">import "./a.js";</script>', "pages/index.html", files, read);
  const doc = new DOMParser().parseFromString(html, "text/html");
  const map = JSON.parse(doc.querySelector('script[type="importmap"]')!.textContent!) as { imports: Record<string, string> };
  expect(Object.keys(map.imports)).toHaveLength(3);
  expect(decode(map.imports[skillAssetUrl("pages/b.js")]!)).toContain(`import("${skillAssetUrl("pages/c.js")}")`);
  expect(read).toHaveBeenCalledTimes(3);
});

it("reports missing dependencies and rejects paths outside the Skill", async () => {
  const { read, files } = fixture({ "script.js": "" });
  await expect(prepareSkillHtml('<script src="../secret.js"></script>', "index.html", files, read)).rejects.toThrow("找不到引用文件");
  expect(read).not.toHaveBeenCalled();
  expect(skillAssetPath("pages/index.html", "../../outside")).toBeUndefined();
  expect(skillAssetPath("pages/index.html", "/images/logo.svg")).toBe("images/logo.svg");
});

