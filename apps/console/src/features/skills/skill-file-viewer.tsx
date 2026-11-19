import { lazy, Suspense, useRef, useState } from "react";
import { Code2, Eye, Maximize2, Minimize2 } from "lucide-react";
import type { ApiClient } from "../../api";
import type { SkillDetail } from "../../model";
import { Button } from "../../components/button";
import { ContentLoading } from "../../components/content-loading";
import { SkillMarkdown } from "./skill-markdown";
import { useFullscreen } from "../../lib/use-fullscreen";

const CodeViewer = lazy(() => import("../../components/code-viewer"));
const SkillHtmlPreview = lazy(() => import("./skill-html-preview").then((module) => ({ default: module.SkillHtmlPreview })));

export function SkillFileViewer({ api, scope, detail, file, body, fragment, onOpenFile }: {
  api: ApiClient; scope: string; detail: SkillDetail; file: string; body: string;
  fragment?: string; onOpenFile: (path: string, fragment?: string) => void;
}) {
  const [source, setSource] = useState(false);
  const [fullscreen, setFullscreen] = useState(false);
  const toggleFullscreen = useFullscreen(fullscreen, setFullscreen);
  const viewer = useRef<HTMLDivElement>(null);
  const inlineHeight = useRef(0);
  const markdown = /\.(md|markdown)$/i.test(file);
  const html = /\.html?$/i.test(file);
  return <div className="min-w-0" style={fullscreen ? { height: inlineHeight.current } : undefined}>
    <div ref={viewer} className={fullscreen ? "fixed inset-0 z-[var(--ui-z-modal)] flex min-w-0 flex-col bg-surface p-4" : "min-w-0"}>
    {(markdown || html) && <div className="mb-3 flex flex-none flex-wrap items-center gap-2" role="group" aria-label="文件查看方式">
      <Button size="sm" aria-pressed={!source} onClick={() => setSource(false)}><Eye aria-hidden="true" size={14} />预览</Button>
      <Button size="sm" aria-pressed={source} onClick={() => { setFullscreen(false); setSource(true); }}><Code2 aria-hidden="true" size={14} />源码</Button>
      {html && !source && <Button size="sm" className="ml-auto" aria-pressed={fullscreen} title={fullscreen ? "退出全屏（Esc）" : "全屏预览 HTML"} onClick={() => {
        if (!fullscreen) inlineHeight.current = viewer.current?.getBoundingClientRect().height ?? 0;
        toggleFullscreen();
      }}>{fullscreen ? <Minimize2 aria-hidden="true" size={14} /> : <Maximize2 aria-hidden="true" size={14} />}{fullscreen ? "退出全屏" : "全屏"}</Button>}
    </div>}
    {!source && markdown ? <SkillMarkdown api={api} scope={scope} detail={detail} file={file} body={body} fragment={fragment} onOpenFile={onOpenFile} />
      : !source && html ? <div className={fullscreen ? "min-h-0 flex-1 overflow-auto [scrollbar-width:none] [&::-webkit-scrollbar]:hidden" : undefined}><Suspense fallback={<ContentLoading label="正在加载 HTML 预览…" />}><SkillHtmlPreview api={api} scope={scope} detail={detail} file={file} body={body} onOpenFile={onOpenFile} /></Suspense></div>
        : <Suspense fallback={<ContentLoading label="正在加载源码阅读器…" />}><CodeViewer text={body} filename={file} scope={`${detail.skill.id}:${detail.skill.commit}:${file}`} /></Suspense>}
    </div>
  </div>;
}
