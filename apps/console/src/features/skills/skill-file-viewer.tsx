import { lazy, Suspense, useState } from "react";
import { Code2, Eye } from "lucide-react";
import type { ApiClient } from "../../api";
import type { SkillDetail } from "../../model";
import { Button } from "../../components/button";
import { ContentLoading } from "../../components/content-loading";
import { HtmlPreview } from "../../components/html-preview";
import { SkillMarkdown } from "./skill-markdown";

const CodeViewer = lazy(() => import("../../components/code-viewer"));

export function SkillFileViewer({ api, scope, detail, file, body, fragment, onOpenFile }: {
  api: ApiClient; scope: string; detail: SkillDetail; file: string; body: string;
  fragment?: string; onOpenFile: (path: string, fragment?: string) => void;
}) {
  const [source, setSource] = useState(false);
  const markdown = /\.(md|markdown)$/i.test(file);
  const html = /\.html?$/i.test(file);
  return <div className="min-w-0">
    {(markdown || html) && <div className="mb-3 flex flex-wrap items-center gap-2" role="group" aria-label="文件查看方式">
      <Button size="sm" aria-pressed={!source} onClick={() => setSource(false)}><Eye aria-hidden="true" size={14} />预览</Button>
      <Button size="sm" aria-pressed={source} onClick={() => setSource(true)}><Code2 aria-hidden="true" size={14} />源码</Button>
      {html && !source && <span className="text-xs text-muted">静态预览，不执行脚本</span>}
    </div>}
    {!source && markdown ? <SkillMarkdown api={api} scope={scope} detail={detail} file={file} body={body} fragment={fragment} onOpenFile={onOpenFile} />
      : !source && html ? <HtmlPreview html={body} title={file} />
        : <Suspense fallback={<ContentLoading label="正在加载源码阅读器…" />}><CodeViewer text={body} filename={file} scope={`${detail.skill.id}:${detail.skill.commit}:${file}`} /></Suspense>}
  </div>;
}
