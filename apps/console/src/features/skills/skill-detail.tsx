import { useState, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowLeft, GitBranch } from "lucide-react";
import { ApiError, apiErrorMessage, type ApiClient } from "../../api";
import { useManagementScope } from "../../app/management-queries";
import { Button } from "../../components/button";
import { ContentLoading } from "../../components/content-loading";
import { InlineNotice } from "../../components/inline-notice";
import { PageBody } from "../../components/page-shell";
import { CatalogDetailLayout } from "../../components/catalog-layout";
import { SectionHeading } from "../../components/section-heading";
import { SelectControl } from "../../components/select-control";
import type { SkillDetail } from "../../model";
import { skillFileQuery, skillQuery } from "./queries";
import { SkillFileViewer } from "./skill-file-viewer";
import { SkillAttachmentViewer } from "./skill-attachment-viewer";
import { skillFileKind, skillFileText } from "./skill-file-format";

export function SkillDetailView({ api, id, onBack, onOpenRepository }: {
  api: ApiClient; id: string; onBack: () => void; onOpenRepository: (id: string) => void;
}) {
  const scope = useManagementScope();
  const result = useQuery(skillQuery(api, scope, id));
  const client = useQueryClient();
  const refresh = () => void client.fetchQuery({ ...skillQuery(api, scope, id, true), staleTime: 0 }).catch(() => {});
  const detail = result.error instanceof ApiError && [401, 403, 404].includes(result.error.status) ? undefined : result.data;
  const notice = result.error && <InlineNotice tone="danger" className="mb-4">{apiErrorMessage(result.error)}<Button size="sm" disabled={result.isFetching} onClick={refresh}>重试</Button></InlineNotice>;
  if (detail) return <SkillContent key={detail.skill.id} api={api} scope={scope} detail={detail} notice={notice} onBack={onBack}
    onRefresh={refresh} refreshing={result.isFetching} onOpenRepository={onOpenRepository} />;
  return <PageBody>
    <div className="mb-4 flex-none"><Button size="sm" onClick={onBack}><ArrowLeft aria-hidden="true" size={14} />返回 Skills</Button></div>
    {notice}
    {result.isPending && <ContentLoading label="正在读取 Skill…" />}
  </PageBody>;
}

function SkillContent({ api, scope, detail, onRefresh, refreshing, onOpenRepository, onBack, notice }: {
  api: ApiClient; scope: string; detail: SkillDetail; onRefresh: () => void; refreshing: boolean; onOpenRepository: (id: string) => void; onBack: () => void; notice?: ReactNode;
}) {
  const [selection, setSelection] = useState<{ path: string; fragment?: string }>({ path: "SKILL.md" });
  const selectedFile = detail.files.some((item) => item.path === selection.path) ? selection.path : "SKILL.md";
  const openFile = (path: string, fragment?: string) => setSelection({ path, fragment });
  const { skill } = detail;
  const oversized = (detail.files.find((item) => item.path === selectedFile)?.size ?? 0) > 1048576;
  const file = useQuery({ ...skillFileQuery(api, scope, skill.id, skill.commit, selectedFile), enabled: selectedFile !== "SKILL.md" && !oversized });
  const content = selectedFile === "SKILL.md" ? detail.body : file.data?.content;
  const text = selectedFile === "SKILL.md" ? detail.body : skillFileText(file.data);
  const attachment = selectedFile !== "SKILL.md" && (skillFileKind(selectedFile, file.data?.mediaType) !== "text" || text === undefined);
  return <CatalogDetailLayout title={skill.name} description={<span className="font-mono text-xs text-muted">{skill.path}</span>}
    backLabel="返回 Skills" onBack={onBack} onRefresh={onRefresh} refreshing={refreshing}
    actions={skill.source === "repository" && <Button onClick={() => onOpenRepository(skill.repoId)}><GitBranch aria-hidden="true" size={15} />查看源码仓库</Button>}>
    {notice}
    <section className="panel"><SectionHeading title="用途与说明" level={3} /><p className="mt-3 whitespace-pre-wrap break-words text-[13px] leading-6 text-copy">{skill.description}</p></section>
      <section className="panel skill-file-panel">
        <div className="mb-4 flex flex-wrap items-center gap-3">
          <SectionHeading title="内容与文件" level={3} />
          <SelectControl className="min-w-0 flex-1 sm:max-w-lg" ariaLabel="预览 Skill 文件" value={selectedFile} onChange={openFile}
            options={detail.files.map((item) => ({ value: item.path, label: `${item.path}${item.size > 1048576 ? "（超过预览大小）" : ""}` }))} />
        </div>
        {oversized ? <InlineNotice tone="warning">此文件超过 1 MiB 的在线预览上限，请从来源目录打开原文件。</InlineNotice>
          : selectedFile !== "SKILL.md" && file.isPending && <ContentLoading label="正在读取文件…" />}
        {!oversized && selectedFile !== "SKILL.md" && file.error && <InlineNotice tone="danger">{apiErrorMessage(file.error)}<Button size="sm" className="ml-2" onClick={file.error instanceof ApiError && file.error.status === 409 ? onRefresh : () => void file.refetch()}>{file.error instanceof ApiError && file.error.status === 409 ? "刷新资料" : "重试"}</Button></InlineNotice>}
        {!oversized && content !== undefined && (attachment && file.data ? <SkillAttachmentViewer file={file.data} />
          : <SkillFileViewer key={selectedFile} api={api} scope={scope} detail={detail} file={selectedFile} body={text ?? ""} fragment={selection.path === selectedFile ? selection.fragment : undefined} onOpenFile={openFile} />)}
      </section>
    <section className="panel"><SectionHeading title="来源资料" level={3} />
      <dl className="mt-3 grid gap-x-5 gap-y-3 text-[13px] sm:grid-cols-2">
        {Object.entries({ 来源: skill.source === "local" ? "本地源码" : skill.repoId, 目录: skill.path, 版本: skill.commit, 许可证: skill.license, 兼容要求: skill.compatibility, 声明工具: skill.allowedTools })
          .filter(([, value]) => value).map(([label, value]) => <div key={label} className="min-w-0"><dt className="text-muted">{label}</dt><dd className="mt-1 break-all text-ink">{value}</dd></div>)}
        {Object.entries(skill.metadata ?? {}).map(([label, value]) => <div key={label} className="min-w-0"><dt className="text-muted">metadata.{label}</dt><dd className="mt-1 break-all text-ink">{value}</dd></div>)}
      </dl>
    </section>
  </CatalogDetailLayout>;
}
