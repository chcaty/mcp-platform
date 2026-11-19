import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ArrowLeft, GitBranch, RefreshCw } from "lucide-react";
import { ApiError, apiErrorMessage, type ApiClient } from "../../api";
import { useManagementScope } from "../../app/management-queries";
import { Button } from "../../components/button";
import { ContentLoading } from "../../components/content-loading";
import { InlineNotice } from "../../components/inline-notice";
import { PageBody } from "../../components/page-shell";
import { PageIntro } from "../../components/page-intro";
import { SelectControl } from "../../components/select-control";
import type { SkillDetail } from "../../model";
import { skillFileQuery, skillQuery } from "./queries";
import { SkillImage, SkillMarkdown } from "./skill-markdown";

export function SkillDetailView({ api, id, onBack, onOpenRepository }: {
  api: ApiClient; id: string; onBack: () => void; onOpenRepository: (id: string) => void;
}) {
  const scope = useManagementScope();
  const result = useQuery(skillQuery(api, scope, id));
  const detail = result.error instanceof ApiError && [401, 403, 404].includes(result.error.status) ? undefined : result.data;
  return <PageBody>
    <div className="mb-4"><Button onClick={onBack}><ArrowLeft size={15} />返回 Skills</Button></div>
    {result.error && <InlineNotice tone="danger">{apiErrorMessage(result.error)}<Button size="sm" onClick={() => void result.refetch()}>重新读取</Button></InlineNotice>}
    {result.isPending && <ContentLoading label="正在读取 Skill…" />}
    {detail && <SkillContent key={detail.skill.commit} api={api} scope={scope} detail={detail}
      onRefresh={() => void result.refetch()} refreshing={result.isFetching} onOpenRepository={onOpenRepository} />}
  </PageBody>;
}

function SkillContent({ api, scope, detail, onRefresh, refreshing, onOpenRepository }: {
  api: ApiClient; scope: string; detail: SkillDetail; onRefresh: () => void; refreshing: boolean; onOpenRepository: (id: string) => void;
}) {
  const [selectedFile, setSelectedFile] = useState("SKILL.md");
  const { skill } = detail;
  const file = useQuery({ ...skillFileQuery(api, scope, skill.id, skill.commit, selectedFile), enabled: selectedFile !== "SKILL.md" });
  const content = selectedFile === "SKILL.md" ? detail.body : file.data?.content;
  const text = selectedFile === "SKILL.md" || file.data?.encoding === "utf8";
  return <>
    <PageIntro className="mb-4" title={skill.name} description={skill.description}
      actions={<>{skill.source === "repository" && <Button onClick={() => onOpenRepository(skill.repoId)}><GitBranch size={15} />来源仓库</Button>}<Button onClick={onRefresh} disabled={refreshing}><RefreshCw size={15} />刷新详情</Button></>} />
    <div className="min-h-0 flex-1 overflow-auto pb-4">
      <dl className="mb-4 grid gap-2 rounded-card border border-border bg-surface p-4 text-xs sm:grid-cols-2">
        {Object.entries({ 来源: skill.source === "local" ? "本地源码" : skill.repoId, 目录: skill.path, 版本: skill.commit, 许可证: skill.license, 兼容要求: skill.compatibility, 声明工具: skill.allowedTools })
          .filter(([, value]) => value).map(([label, value]) => <div key={label} className="min-w-0"><dt className="text-muted">{label}</dt><dd className="mt-1 break-all text-ink">{value}</dd></div>)}
        {Object.entries(skill.metadata ?? {}).map(([label, value]) => <div key={label} className="min-w-0"><dt className="text-muted">metadata.{label}</dt><dd className="mt-1 break-all text-ink">{value}</dd></div>)}
      </dl>
      <section className="rounded-card border border-border bg-surface p-5 max-sm:p-4">
        <div className="mb-5 flex flex-wrap items-center gap-3">
          <label className="text-sm font-medium" id="skill-file-label">内容与文件</label>
          <SelectControl className="min-w-0 flex-1 sm:max-w-lg" ariaLabel="预览 Skill 文件" value={selectedFile} onChange={setSelectedFile}
            options={detail.files.map((item) => ({ value: item.path, label: `${item.path}${item.size > 1048576 ? "（超过预览大小）" : ""}` }))} />
        </div>
        {selectedFile !== "SKILL.md" && file.isPending && <ContentLoading label="正在读取文件…" />}
        {selectedFile !== "SKILL.md" && file.error && <InlineNotice tone="danger">{apiErrorMessage(file.error)}</InlineNotice>}
        {content !== undefined && (text
          ? /\.md$/i.test(selectedFile) ? <SkillMarkdown api={api} scope={scope} detail={detail} file={selectedFile} body={content} onOpenFile={setSelectedFile} />
            : <pre className="overflow-auto whitespace-pre-wrap break-words font-mono text-xs leading-6">{content}</pre>
          : file.data?.mediaType.startsWith("image/") ? <SkillImage api={api} scope={scope} detail={detail} path={selectedFile} alt={selectedFile} />
            : <p className="text-sm text-muted">此二进制文件暂不支持预览。</p>)}
      </section>
    </div>
  </>;
}
