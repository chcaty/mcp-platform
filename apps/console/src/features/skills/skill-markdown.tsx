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
import { skillFileMediaType } from "./skill-file-format";
import { localSkillPath } from "./skill-path";
export { localSkillPath } from "./skill-path";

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
    heading.scrollIntoView?.({ block: "start" });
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
      setActive("");
    }
  }, [body, fragment, prefix, navigate]);
  const known = (target: string) => {
    const path = localSkillPath(file, target);
    return path && detail.files.some((item) => item.path === path) ? path : undefined;
  };
  const visible = headings.filter((heading) => heading.title.toLocaleLowerCase().includes(search.trim().toLocaleLowerCase()));
  return <div className={`grid min-w-0 items-start gap-5 ${headings.length ? "lg:grid-cols-[200px_minmax(0,1fr)]" : ""}`}>
    {headings.length > 0 && <details open className="min-w-0 rounded-ui border border-border bg-surface-subtle p-3 lg:sticky lg:top-0">
      <summary className="cursor-pointer text-sm font-medium text-ink">章节目录 · {headings.length}</summary>
      <div className="mt-3"><SearchField label="查找章节" placeholder="查找章节…" size="sm" value={search} onChange={(event) => setSearch(event.target.value)} onClear={() => setSearch("")} /></div>
      <nav aria-label="章节目录" className="skill-outline mt-2 max-h-48 space-y-1 overflow-y-auto lg:max-h-[55vh]">
        {visible.map((heading) => <Button key={heading.id} variant="ghost" size="sm" className="!h-auto w-full !justify-start whitespace-normal !text-left" style={{ paddingLeft: `${8 + (heading.level - 1) * 10}px` }}
          aria-current={active === heading.id ? "location" : undefined} onClick={() => navigate(heading.id)}>{heading.title || "未命名章节"}</Button>)}
        {!visible.length && <p className="p-2 text-xs text-muted">没有匹配的章节</p>}
      </nav>
    </details>}
    <div ref={root} role="region" aria-label={`${file} 正文`} tabIndex={0} className="skill-markdown min-w-0 break-words text-sm leading-7 text-copy">
    <Markdown skipHtml remarkPlugins={[remarkGfm]} rehypePlugins={rehypePlugins} components={{
      a: ({ href, children }) => {
        if (href?.startsWith("#")) return <Button variant="ghost" size="sm" onClick={() => { try { navigate(prefix + decodeURIComponent(href.slice(1))); } catch { /* Invalid fragment stays inert. */ } }}>{children}</Button>;
        const path = href ? known(href) : undefined;
        if (path) return <Button variant="ghost" size="sm" onClick={() => {
          const target = href?.split("#").slice(1).join("#") || undefined;
          if (path === file && target) { try { navigate(prefix + decodeURIComponent(target)); } catch { /* Invalid fragment stays inert. */ } }
          else onOpenFile(path, target);
        }}>{children}</Button>;
        if (href && /^(https?:\/\/|mailto:)/i.test(href)) return <a className="text-accent underline" href={href} target="_blank" rel="noreferrer noopener">{children}</a>;
        return <span title={href ? `此引用无法打开：${href}` : undefined}>{children}</span>;
      },
      img: ({ src, alt }) => {
        const path = typeof src === "string" ? known(src) : undefined;
        if (path) return <SkillImage api={api} scope={scope} detail={detail} path={path} alt={alt ?? ""} />;
        if (typeof src === "string" && /^https?:\/\//i.test(src)) return <img src={src} alt={alt ?? ""} loading="lazy" referrerPolicy="no-referrer" className="my-3 max-w-full rounded-ui" />;
        return <span className="text-muted" title={typeof src === "string" ? `图片引用无法打开：${src}` : undefined}>{alt}</span>;
      },
    }}>{body}</Markdown>
    </div>
  </div>;
});

export function SkillImage({ api, scope, detail, path, alt }: Omit<Props, "file" | "body" | "onOpenFile"> & { path: string; alt: string }) {
  const file = useQuery(skillFileQuery(api, scope, detail.skill.id, detail.skill.commit, path));
  const image = file.data;
  const mediaType = skillFileMediaType(path, image?.mediaType);
  if (image && mediaType.startsWith("image/")) {
    const src = image.encoding === "base64" ? `data:${mediaType};base64,${image.content}` : `data:${mediaType};charset=utf-8,${encodeURIComponent(image.content)}`;
    return <img className="my-3 max-w-full rounded-ui object-contain" src={src} alt={alt} />;
  }
  return <span className="text-muted">{file.isPending ? "正在读取图片…" : file.error ? "图片读取失败" : alt || "图片无法预览"}{file.error && <Button size="xs" variant="ghost" onClick={() => void file.refetch()}>重试</Button>}</span>;
}
