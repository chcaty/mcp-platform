import { useQuery } from "@tanstack/react-query";
import Markdown from "react-markdown";
import remarkGfm from "remark-gfm";
import type { ApiClient } from "../../api";
import type { SkillDetail } from "../../model";
import { Button } from "../../components/button";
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

type Props = { api: ApiClient; scope: string; detail: SkillDetail; file: string; body: string; onOpenFile: (path: string) => void };

export function SkillMarkdown({ api, scope, detail, file, body, onOpenFile }: Props) {
  const known = (target: string) => {
    const path = localSkillPath(file, target);
    return path && detail.files.some((item) => item.path === path) ? path : undefined;
  };
  return <div className="skill-markdown min-w-0 break-words text-sm leading-7 text-copy">
    <Markdown skipHtml remarkPlugins={[remarkGfm]} components={{
      a: ({ href, children }) => {
        const path = href ? known(href) : undefined;
        if (path) return <Button variant="ghost" size="sm" onClick={() => onOpenFile(path)}>{children}</Button>;
        if (href && /^https?:\/\//i.test(href)) return <a className="text-accent underline" href={href} target="_blank" rel="noreferrer noopener">{children}</a>;
        return <span>{children}</span>;
      },
      img: ({ src, alt }) => {
        const path = typeof src === "string" ? known(src) : undefined;
        return path ? <SkillImage api={api} scope={scope} detail={detail} path={path} alt={alt ?? ""} /> : <span className="text-muted">{alt}</span>;
      },
    }}>{body}</Markdown>
  </div>;
}

export function SkillImage({ api, scope, detail, path, alt }: Omit<Props, "file" | "body" | "onOpenFile"> & { path: string; alt: string }) {
  const file = useQuery(skillFileQuery(api, scope, detail.skill.id, detail.skill.commit, path));
  const image = file.data;
  if (image?.encoding === "base64" && /^(image\/(png|jpeg|gif|webp|avif))(;|$)/.test(image.mediaType)) {
    return <img className="my-3 max-h-[560px] max-w-full rounded-ui object-contain" src={`data:${image.mediaType};base64,${image.content}`} alt={alt} />;
  }
  return <span className="text-muted">{file.isPending ? "正在读取图片…" : alt || "图片无法预览"}</span>;
}
