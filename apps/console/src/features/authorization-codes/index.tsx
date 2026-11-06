import { useState } from "react";
import { Copy, KeyRound, Plus, RefreshCw } from "lucide-react";
import { apiErrorMessage, type ApiClient } from "../../api";
import { ConfirmDialog } from "../../components/confirm-dialog";
import { EmptyState } from "../../components/empty-state";
import { EntityCard } from "../../components/entity-card";
import { TextField } from "../../components/form-fields";
import { InlineNotice } from "../../components/inline-notice";
import { PageIntro } from "../../components/page-intro";
import { SectionHeading } from "../../components/section-heading";
import { Button } from "../../components/button";
import { useCopyFeedback } from "../../lib/use-copy-feedback";
import { AuthorizationCodeDialog } from "./authorization-code-dialog";
import { useAuthorizationCodes } from "./use-authorization-codes";
import { permissionLabels, type ModelAuthorization } from "./model";

export { authorizationMcpOptions, type AuthorizationPermission, type ModelAuthorization } from "./model";

export function AuthorizationCodesView({ api, repositoriesEnabled = false }: { api: ApiClient; repositoriesEnabled?: boolean }) {
  const [editorOpen, setEditorOpen] = useState(false);
  const { records, status: statusQuery, options, write, addCreated, refresh } = useAuthorizationCodes(api, repositoriesEnabled, editorOpen);
  const items = records.data ?? [];
  const status = statusQuery.data;
  const busy = write.isPending;
  const [pendingDelete, setPendingDelete] = useState<ModelAuthorization>();
  const { state: copyState, copy } = useCopyFeedback(status?.endpoint ?? "");
  const openCreate = () => { write.reset(); setEditorOpen(true); };

  return <div className="space-y-5 pb-1">
    <PageIntro title="模型授权码" description="为模型创建授权码，限定可部署、发布的 MCP 范围和操作权限。" actions={<Button variant="primary" onClick={openCreate} disabled={busy}><Plus aria-hidden="true" size={15} />创建授权码</Button>} />
    {write.error && <InlineNotice tone="danger">{apiErrorMessage(write.error)}</InlineNotice>}
    <section className="rounded-card border border-border bg-surface p-5">
      <SectionHeading className="mb-3" title="模型接入" aside={status && <div className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-copy"><span>管理 MCP：<strong className="font-medium text-ink">{status.enabled ? "已启用" : "未启用"}</strong></span><span>写操作：<strong className="font-medium text-ink">{status.writeEnabled ? "已启用" : "已关闭"}</strong></span></div>} />
      {statusQuery.error ? <InlineNotice tone="danger">读取管理 MCP 状态失败：{apiErrorMessage(statusQuery.error)}</InlineNotice> : !status ? <p className="text-xs text-muted">正在读取调用地址…</p> : <>
        <div className="flex flex-wrap items-end gap-2"><TextField className="min-w-0 flex-1 basis-48" label="模型调用地址" readOnly value={status.endpoint} inputClassName="font-mono text-xs" /><Button className="flex-none" onClick={() => void copy(status.endpoint)}><Copy aria-hidden="true" size={15} />{copyState === "copied" ? "已复制" : "复制地址"}</Button></div>
        {copyState === "failed" && <InlineNotice className="mt-3" tone="danger">复制失败，请手动复制调用地址。</InlineNotice>}
        <details className="mt-3 border-t border-border-subtle pt-2">
          <summary className="min-h-8 cursor-pointer rounded-ui py-1.5 text-xs text-copy marker:text-muted focus-visible:outline-2 focus-visible:outline-accent">客户端配置示例</summary>
        <p className="mb-2 mt-2 text-xs leading-5 text-muted">将以下地址与请求头配置到模型的 MCP 客户端，并将占位符替换为创建时保存的授权码。</p>
        <pre className="overflow-x-auto rounded-ui border border-border-subtle bg-surface-subtle p-3 font-mono text-xs leading-5 text-copy">{JSON.stringify({ url: status.endpoint, headers: { Authorization: "Bearer <授权码>" } }, null, 2)}</pre>
        </details>
        {!status.enabled || !status.writeEnabled ? <p className="mt-3 text-xs text-muted">可先创建授权码；管理 MCP 和写操作均启用后，模型即可执行授权范围内的部署与发布。</p> : null}
      </>}
    </section>
    <section>
      <SectionHeading className="mb-3" title="授权码列表" aside={<Button size="sm" disabled={records.isFetching || busy} onClick={refresh}><RefreshCw aria-hidden="true" size={14} />刷新</Button>} />
      {records.error && items.length > 0 && <InlineNotice className="mb-3" tone="danger">读取授权码失败：{apiErrorMessage(records.error)}</InlineNotice>}
      {records.isPending ? <div role="status" className="rounded-card border border-border bg-surface p-6 text-sm text-muted">正在读取授权码…</div>
        : records.error && !items.length ? <EmptyState icon={KeyRound} title="授权码加载失败" text={apiErrorMessage(records.error)} action={<Button onClick={refresh}>重试加载</Button>} />
        : !items.length ? <EmptyState className="min-h-36 py-5" icon={KeyRound} title="还没有授权码" text="点击上方“创建授权码”，为模型分配管理 MCP 的范围和权限。" />
        : <div className="grid gap-3 xl:grid-cols-2">{items.map((item) => {
          const expired = Boolean(item.expiresAt && new Date(item.expiresAt).getTime() <= Date.now());
          return <EntityCard key={item.id} title={item.name} eyebrow={!item.enabled ? "已停用" : expired ? "已过期" : "已启用"}
            description={<span className="break-all text-xs">MCP：{item.mcpIds.join("、")}</span>}
            actions={<><Button size="sm" disabled={busy} onClick={() => write.mutate({ action: "toggle", item })}>{item.enabled ? "停用" : "启用"}</Button><Button size="sm" tone="danger" disabled={busy} onClick={() => setPendingDelete(item)}>删除</Button></>}
            meta={<><span>{item.permissions.map((permission) => permissionLabels[permission]).join(" · ")}</span><span>{item.expiresAt ? `有效期至 ${new Date(item.expiresAt).toLocaleString()}` : "长期有效"}</span><span>创建于 {new Date(item.createdAt).toLocaleString()}</span></>} />;
        })}</div>}
    </section>
    {editorOpen && <AuthorizationCodeDialog api={api} options={options.data?.items ?? []} optionsLoading={options.isFetching} optionsError={options.data?.error ?? (options.error ? apiErrorMessage(options.error) : undefined)}
      onRetryOptions={() => void options.refetch()} onCreated={addCreated} onClose={() => setEditorOpen(false)} />}
    <ConfirmDialog open={Boolean(pendingDelete)} title={`删除授权码 ${pendingDelete?.name ?? ""}`} description="删除后，使用该授权码的模型将无法继续部署或发布 MCP。" confirmLabel="删除授权码" busy={busy}
      onClose={() => { if (!busy) setPendingDelete(undefined); }} onConfirm={() => { if (pendingDelete && !busy) write.mutate({ action: "remove", item: pendingDelete }, { onSuccess: () => setPendingDelete(undefined) }); }} />
  </div>;
}
