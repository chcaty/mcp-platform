import { memo, useCallback, useEffect, useId, useMemo, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import Markdown from "react-markdown";
import remarkGfm from "remark-gfm";
import rehypeSlug from "rehype-slug";
import type { ApiClient } from "../../api";
import type { SkillDetail } from "../../model";
import { Button } from "../../components/button";
import { SearchField } from "../../components/search-field";
import { skillFileQuery } from "./queries";

export function localSkillPath(base: string, target: string): string | undefined {
  if (/^[a-z][a-z0-9+.-]*:/i.test(target) || target.startsWith("/") || target.startsWith("\\")) return;
  let decoded: string;
  try { decoded = decodeURIComponent(target.split(/[?#]/, 1)[0]!); } catch { return; }
  if (!decoded || decoded.includes("\\") || decoded.includes("\0")) return;
  const parts = base.split("/").slice(0, -1);
  for (const part of decoded.split("/")) {
    if (part === "..") { if (!parts.length) return; parts.pop(); }
    else if (part && part !== ".") parts.push(part);
  }
  return parts.join("/");
}

type Props = { api: ApiClient; scope: string; detail: SkillDetail; file: string; body: string; fragment?: string; onOpenFile: (path: string, fragment?: string) => void };
type Heading = { id: string; title: string; level: number };

export const SkillMarkdown = memo(function SkillMarkdown({ api, scope, detail, file, body, fragment, onOpenFile }: Props) {
  const prefix = `skill-${useId().replace(/[^a-z0-9]/gi, "")}-`;
  const root = useRef<HTMLDivElement>(null);
  const [headings, setHeadings] = useState<Heading[]>([]);
  const [search, setSearch] = useState("");
  const [active, setActive] = useState("");
  const rehypePlugins = useMemo(() => [[rehypeSlug, { prefix }] satisfies [typeof rehypeSlug, { prefix: string }]], [prefix]);
  const navigate = useCallback((id: string) => {
    const heading = root.current?.ownerDocument.getElementById(id);
    if (!heading || !root.current?.contains(heading)) return;
    const container = root.current;
    container.scrollTop += heading.getBoundingClientRect().top - container.getBoundingClientRect().top - 16;
    heading.tabIndex = -1;
    heading.focus({ preventScroll: true });
    setActive(id);
  }, []);
  useEffect(() => {
    const nodes = root.current?.querySelectorAll<HTMLElement>("h1,h2,h3,h4,h5,h6");
    setHeadings(Array.from(nodes ?? [], (node) => ({ id: node.id, title: node.textContent ?? "", level: Number(node.tagName.slice(1)) })));
    if (fragment) {
      try { navigate(prefix + decodeURIComponent(fragment)); } catch { /* Invalid fragment stays inert. */ }
    } else {
      root.current?.scrollTo?.({ top: 0 });
      setActive("");
    }
  }, [body, fragment, prefix, navigate]);
  const known = (target: string) => {
    const path = localSkillPath(file, target);
    return path && detail.files.some((item) => item.path === path) ? path : undefined;
  };
  const visible = headings.filter((heading) => heading.title.toLocaleLowerCase().includes(search.trim().toLocaleLowerCase()));
  return <div className={`grid min-w-0 items-start gap-5 ${headings.length ? "lg:grid-cols-[200px_minmax(0,1fr)]" : ""}`}>
    {headings.length > 0 && <details open className="min-w-0 rounded-ui border border-border bg-surface-subtle p-3">
      <summary className="cursor-pointer text-sm font-medium text-ink">章节目录 · {headings.length}</summary>
      <div className="mt-3"><SearchField label="查找章节" placeholder="查找章节…" size="sm" value={search} onChange={(event) => setSearch(event.target.value)} onClear={() => setSearch("")} /></div>
      <nav aria-label="章节目录" className="mt-2 max-h-48 space-y-1 overflow-y-auto lg:max-h-[55vh]">
        {visible.map((heading) => <Button key={heading.id} variant="ghost" size="sm" className="!h-auto w-full !justify-start whitespace-normal !text-left" style={{ paddingLeft: `${8 + (heading.level - 1) * 10}px` }}
          aria-current={active === heading.id ? "location" : undefined} onClick={() => navigate(heading.id)}>{heading.title || "未命名章节"}</Button>)}
        {!visible.length && <p className="p-2 text-xs text-muted">没有匹配的章节</p>}
      </nav>
    </details>}
    <div ref={root} role="region" aria-label={`${file} 正文`} tabIndex={0} className="skill-markdown max-h-[70vh] min-w-0 overflow-auto break-words pr-2 text-sm leading-7 text-copy">
    <Markdown skipHtml remarkPlugins={[remarkGfm]} rehypePlugins={rehypePlugins} components={{
      a: ({ href, children }) => {
        if (href?.startsWith("#")) return <Button variant="ghost" size="sm" onClick={() => { try { navigate(prefix + decodeURIComponent(href.slice(1))); } catch { /* Invalid fragment stays inert. */ } }}>{children}</Button>;
        const path = href ? known(href) : undefined;
        if (path) return <Button variant="ghost" size="sm" onClick={() => onOpenFile(path, href?.split("#").slice(1).join("#") || undefined)}>{children}</Button>;
        if (href && /^https?:\/\//i.test(href)) return <a className="text-accent underline" href={href} target="_blank" rel="noreferrer noopener">{children}</a>;
        return <span>{children}</span>;
      },
      img: ({ src, alt }) => {
        const path = typeof src === "string" ? known(src) : undefined;
        return path ? <SkillImage api={api} scope={scope} detail={detail} path={path} alt={alt ?? ""} /> : <span className="text-muted">{alt}</span>;
      },
    }}>{body}</Markdown>
    </div>
  </div>;
});

export function SkillImage({ api, scope, detail, path, alt }: Omit<Props, "file" | "body" | "onOpenFile"> & { path: string; alt: string }) {
  const file = useQuery(skillFileQuery(api, scope, detail.skill.id, detail.skill.commit, path));
  const image = file.data;
  if (image?.encoding === "base64" && /^(image\/(png|jpeg|gif|webp|avif))(;|$)/.test(image.mediaType)) {
    return <img className="my-3 max-h-[560px] max-w-full rounded-ui object-contain" src={`data:${image.mediaType};base64,${image.content}`} alt={alt} />;
  }
  return <span className="text-muted">{file.isPending ? "正在读取图片…" : alt || "图片无法预览"}</span>;
}
