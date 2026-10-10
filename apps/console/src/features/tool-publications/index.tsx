import { useCallback, useDeferredValue, useEffect, useMemo, useState } from "react";
import { Boxes, Check, ChevronDown, Clipboard, Code2, PencilLine, Plus, RefreshCw, Rocket, Save, Search, Sparkles, Trash2 } from "lucide-react";
import type { ApiClient, PlatformMode, ServerSnapshot, ToolPublication, ToolPublicationDraftBinding } from "../../model";
import { appResourceUri, isAppOnlyTool } from "../../mcp-capabilities";
import { cx, EmptyState, ToggleField } from "../../components/common";
import { FormDialog } from "../../components/form-dialog";
import { ConfirmDialog } from "../../components/confirm-dialog";
import { InlineNotice } from "../../components/inline-notice";
import { PageIntro } from "../../components/page-intro";

type PublicationForm = {
  id: string;
  displayName: string;
  description: string;
  enabled: boolean;
  draft: ToolPublicationDraftBinding[];
};

const blankForm = (): PublicationForm => ({ id: "", displayName: "", description: "", enabled: true, draft: [] });
const inputClass = "h-10 w-full rounded-control border border-border bg-surface px-3 text-[13px] text-ink outline-none focus-visible:border-border-strong focus-visible:ring-2 focus-visible:ring-accent/30";
const textareaClass = "min-h-20 w-full resize-y rounded-control border border-border bg-surface px-3 py-2 text-[13px] leading-5 text-ink outline-none focus-visible:border-border-strong focus-visible:ring-2 focus-visible:ring-accent/30";

function visiblePublicationDraft(draft: ToolPublicationDraftBinding[], servers: ServerSnapshot[]): ToolPublicationDraftBinding[] {
  return draft.filter((binding) => {
    const source = servers.find((server) => server.id === binding.sourceServerId);
    const tool = source?.tools.find((candidate) => candidate.name === binding.sourceToolName);
    return !tool || !isAppOnlyTool(tool);
  });
}

function toForm(publication: ToolPublication, servers: ServerSnapshot[]): PublicationForm {
  return {
    id: publication.id,
    displayName: publication.displayName,
    description: publication.description ?? "",
    enabled: publication.enabled,
    draft: structuredClone(visiblePublicationDraft(publication.draft, servers)),
  };
}

function publicationAddress(publication: ToolPublication, platformMode?: PlatformMode): string {
  const base = platformMode?.gatewayPublicBaseUrl ?? platformMode?.gatewayClusterUrl;
  const path = `/mcp/publish/${encodeURIComponent(publication.id)}`;
  return base ? `${base.replace(/\/+$/, "")}${path}` : path;
}

export function ToolPublicationsView({ api, servers, platformMode, onServersChanged }: {
  api: ApiClient;
  servers: ServerSnapshot[];
  platformMode?: PlatformMode;
  onServersChanged: () => Promise<void>;
}) {
  const [publications, setPublications] = useState<ToolPublication[]>([]);
  const [selectedId, setSelectedId] = useState<string>();
  const [form, setForm] = useState<PublicationForm>(blankForm);
  const [creating, setCreating] = useState(false);
  const [busy, setBusy] = useState(false);
  const [loading, setLoading] = useState(true);
  const [message, setMessage] = useState<string>();
  const [error, setError] = useState<string>();
  const [copiedId, setCopiedId] = useState<string>();
  const [editorOpen, setEditorOpen] = useState(false);
  const [toolQuery, setToolQuery] = useState("");
  const [selectedToolsOnly, setSelectedToolsOnly] = useState(false);
  const [deleteConfirmOpen, setDeleteConfirmOpen] = useState(false);
  const deferredToolQuery = useDeferredValue(toolQuery);

  const load = useCallback(async (preferredId?: string) => {
    setLoading(true);
    try {
      const list = await api<ToolPublication[]>("/api/tool-publications");
      setPublications(list);
      const id = preferredId ?? selectedId;
      const selected = list.find((item) => item.id === id) ?? list[0];
      setSelectedId(selected?.id);
      if (selected) {
        setForm(toForm(selected, servers));
        setCreating(false);
      } else {
        setForm(blankForm());
        setCreating(true);
      }
      setError(undefined);
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    } finally {
      setLoading(false);
    }
  }, [api, selectedId, servers]);

  useEffect(() => { void load(); }, [api]);

  const dismissMessage = useCallback(() => setMessage(undefined), []);

  const selected = publications.find((item) => item.id === selectedId);
  const selectableServers = useMemo(() => servers
    .filter((server) => server.status === "connected")
    .map((server) => ({ ...server, tools: server.tools.filter((tool) => !isAppOnlyTool(tool)) }))
    .filter((server) => server.tools.length > 0), [servers]);

  const selectPublication = (publication: ToolPublication) => {
    setSelectedId(publication.id);
    setForm(toForm(publication, servers));
    setCreating(false);
    setMessage(undefined);
    setError(undefined);
    setToolQuery("");
    setSelectedToolsOnly(false);
    setEditorOpen(true);
  };

  const startCreate = () => {
    setSelectedId(undefined);
    setForm(blankForm());
    setCreating(true);
    setMessage(undefined);
    setError(undefined);
    setToolQuery("");
    setSelectedToolsOnly(false);
    setEditorOpen(true);
  };

  const bindingIndex = (serverId: string, toolName: string) => form.draft.findIndex((binding) =>
    binding.sourceServerId === serverId && binding.sourceToolName === toolName);

  const visibleServers = useMemo(() => {
    const query = deferredToolQuery.trim().toLowerCase();
    return selectableServers.map((server) => ({
      ...server,
      tools: server.tools.filter((tool) => {
        const selected = form.draft.some((binding) => binding.sourceServerId === server.id && binding.sourceToolName === tool.name);
        if (selectedToolsOnly && !selected) return false;
        return !query || `${server.config.displayName} ${server.id} ${tool.title ?? ""} ${tool.name} ${tool.description ?? ""}`.toLowerCase().includes(query);
      }),
    })).filter((server) => server.tools.length > 0);
  }, [deferredToolQuery, form.draft, selectableServers, selectedToolsOnly]);

  const toggleTool = (serverId: string, toolName: string, title?: string, description?: string) => {
    setForm((current) => {
      const index = current.draft.findIndex((binding) => binding.sourceServerId === serverId && binding.sourceToolName === toolName);
      if (index >= 0) return { ...current, draft: current.draft.filter((_, itemIndex) => itemIndex !== index) };
      return { ...current, draft: [...current.draft, {
        exposedName: toolName,
        sourceServerId: serverId,
        sourceToolName: toolName,
        ...(title ? { title } : {}),
        ...(description ? { description } : {}),
      }] };
    });
  };

  const updateBinding = (index: number, patch: Partial<ToolPublicationDraftBinding>) => setForm((current) => ({
    ...current,
    draft: current.draft.map((binding, itemIndex) => itemIndex === index ? { ...binding, ...patch } : binding),
  }));

  const save = async (): Promise<ToolPublication | undefined> => {
    if (!form.id.trim() || !form.displayName.trim()) {
      setError("请填写发布集 ID 和名称。");
      return undefined;
    }
    setBusy(true); setError(undefined); setMessage(undefined);
    try {
      const body = JSON.stringify({
        ...(creating ? { id: form.id.trim() } : {}),
        displayName: form.displayName.trim(),
        ...(form.description.trim() ? { description: form.description.trim() } : {}),
        enabled: form.enabled,
        draft: visiblePublicationDraft(form.draft, servers),
      });
      const saved = await api<ToolPublication>(creating
        ? "/api/tool-publications"
        : `/api/tool-publications/${encodeURIComponent(form.id)}`, { method: creating ? "POST" : "PUT", body });
      setSelectedId(saved.id);
      setForm(toForm(saved, servers));
      setCreating(false);
      setPublications((current) => [...current.filter((item) => item.id !== saved.id), saved]
        .sort((left, right) => left.displayName.localeCompare(right.displayName)));
      setMessage("草稿已保存。已发布版本不会在重新发布前改变。");
      return saved;
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
      return undefined;
    } finally {
      setBusy(false);
    }
  };

  const validateOrPublish = async (action: "validate" | "publish") => {
    const saved = await save();
    if (!saved) return;
    setBusy(true); setError(undefined);
    try {
      const result = await api<ToolPublication | { valid: true }>(`/api/tool-publications/${encodeURIComponent(saved.id)}/${action}`, { method: "POST" });
      if (action === "publish") {
        const published = result as ToolPublication;
        setPublications((current) => current.map((item) => item.id === published.id ? published : item));
        setForm(toForm(published, servers));
        setMessage(`已发布修订版 ${published.activeRevision?.revision ?? ""}，独立 MCP 地址已生效。`);
      } else {
        setMessage("校验通过：来源服务在线，工具描述与当前能力一致。");
      }
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    } finally {
      setBusy(false);
    }
  };

  const remove = async () => {
    if (!selected) return;
    setBusy(true); setError(undefined);
    try {
      await api(`/api/tool-publications/${encodeURIComponent(selected.id)}`, { method: "DELETE" });
      setDeleteConfirmOpen(false);
      setEditorOpen(false);
      await load();
      setMessage("发布集已删除。");
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    } finally {
      setBusy(false);
    }
  };

  const copyAddress = async (publication: ToolPublication) => {
    if (!publication.activeRevision) return;
    try {
      await navigator.clipboard.writeText(publicationAddress(publication, platformMode));
      setCopiedId(publication.id);
      window.setTimeout(() => setCopiedId(undefined), 1600);
    } catch { setError("复制失败，请手动复制地址。"); }
  };

  if (loading && publications.length === 0) return <div className="grid min-h-72 flex-1 place-items-center text-xs text-muted"><span className="inline-flex items-center gap-2"><RefreshCw className="animate-spin" size={15} />正在加载发布集…</span></div>;

  return <>
    <div className="flex min-h-0 w-full flex-1 flex-col">
      {publications.length > 0 && <PageIntro className="mb-4 px-1" title="独立 MCP 入口" actions={<button className="primary-button" onClick={startCreate}><Plus aria-hidden="true" size={15} />新建发布集</button>} />}
      {error && !editorOpen && <InlineNotice className="mb-4" tone="danger">{error}</InlineNotice>}
      {message && !editorOpen && <InlineNotice className="mb-4" tone="success" onDismiss={dismissMessage} autoDismissMs={4_000}>{message}</InlineNotice>}
      {publications.length === 0 ? <div className="grid min-h-72 flex-1 place-items-center px-6 py-10 text-center"><div className="flex flex-col items-center"><span className="mb-3 grid size-10 place-items-center rounded-ui bg-surface-muted text-muted"><Boxes aria-hidden="true" size={18} /></span><strong className="text-[13px] font-medium text-ink">还没有发布集</strong><p className="mt-1 text-xs text-muted">选择已有 MCP 工具，组合为独立入口。</p><button className="primary-button compact mt-4" onClick={startCreate}><Plus aria-hidden="true" size={14} />新建发布集</button></div></div>
        : <section className="flex flex-col gap-3">{publications.map((publication) => <article className="panel [content-visibility:auto] [contain-intrinsic-size:auto_152px]" key={publication.id}>
          <div className="panel-heading">
            <div className="min-w-0"><div className="mb-1 flex items-center gap-2"><span className={cx("size-2 flex-none rounded-full", publication.enabled && publication.activeRevision ? "bg-success" : "bg-disabled")} /><span className="section-kicker">{publication.activeRevision ? `已发布 v${publication.activeRevision.revision}` : "草稿"}</span></div><h2 className="truncate">{publication.displayName}</h2>{publication.description && <p className="mt-1 line-clamp-2 text-[13px] leading-5 text-copy">{publication.description}</p>}</div>
            <div className="repo-actions max-sm:w-full">{publication.activeRevision && <button className="secondary-button max-sm:flex-1" onClick={() => void copyAddress(publication)}><Clipboard aria-hidden="true" size={14} />{copiedId === publication.id ? "已复制" : "复制地址"}</button>}<button className="secondary-button max-sm:flex-1" onClick={() => selectPublication(publication)}><PencilLine aria-hidden="true" size={14} />编辑</button></div>
          </div>
          <div className="repo-state !mb-0"><code className="mono" translate="no">{publication.id}</code><span>{publication.draft.length} 个工具</span><span>{publication.enabled ? "入口已启用" : "入口已停用"}</span>{publication.activeRevision && <code className="mono min-w-0 truncate" translate="no">{publicationAddress(publication, platformMode)}</code>}</div>
        </article>)}</section>}
    </div>

    <FormDialog
      open={editorOpen}
      onClose={() => { if (!busy) setEditorOpen(false); }}
      icon={Boxes}
      title={creating ? "新建发布集" : "编辑发布集"}
      description="组合已注册 MCP 的工具，对外提供一个独立入口。"
      closeLabel="关闭发布集编辑器"
      panelClassName="max-w-5xl"
      bodyClassName="space-y-4"
      headerActions={!creating && selected ? <button className="secondary-button danger compact" onClick={() => setDeleteConfirmOpen(true)} disabled={busy}><Trash2 aria-hidden="true" size={14} />删除</button> : undefined}
      footer={<>
        <button className="secondary-button mr-auto" onClick={() => setEditorOpen(false)} disabled={busy}>取消</button>
        <button className="secondary-button" onClick={() => void save()} disabled={busy}><Save aria-hidden="true" size={15} />{busy ? "处理中…" : "保存草稿"}</button>
        <button className="secondary-button" onClick={() => void validateOrPublish("validate")} disabled={busy || form.draft.length === 0}><Check aria-hidden="true" size={15} />校验</button>
        <button className="primary-button" onClick={() => void validateOrPublish("publish")} disabled={busy || form.draft.length === 0}><Rocket aria-hidden="true" size={15} />发布独立 MCP</button>
      </>}
    >
        {error && <InlineNotice tone="danger">{error}</InlineNotice>}
        {message && <InlineNotice tone="success" onDismiss={dismissMessage} autoDismissMs={4_000}>{message}</InlineNotice>}

        <div className="grid gap-4 sm:grid-cols-2 [&>label]:flex [&>label]:flex-col [&>label]:gap-1.5 [&>label]:text-xs [&>label]:font-medium [&>label]:text-copy">
          <label>发布集 ID<input className={inputClass} name="publication-id" autoComplete="off" spellCheck={false} value={form.id} disabled={!creating} placeholder="例如 office-tools…" onChange={(event) => setForm((current) => ({ ...current, id: event.target.value }))} /><small className="font-normal leading-5 text-muted">创建后不可修改，将用于独立 MCP 路径。</small></label>
          <label>显示名称<input className={inputClass} name="publication-display-name" autoComplete="off" value={form.displayName} placeholder="例如 Office 工具集…" onChange={(event) => setForm((current) => ({ ...current, displayName: event.target.value }))} /></label>
          <label className="sm:col-span-2">说明<textarea className={textareaClass} name="publication-description" autoComplete="off" value={form.description} placeholder="说明使用对象和包含的能力…" onChange={(event) => setForm((current) => ({ ...current, description: event.target.value }))} /></label>
        </div>
        <ToggleField className="rounded-ui border border-border-subtle bg-surface-subtle px-3 py-2" checked={form.enabled} onChange={(enabled) => setForm((current) => ({ ...current, enabled }))} label="启用独立 MCP 地址" description="停用后地址不可访问。" />

        <div>
          <div className="mb-3 flex items-end justify-between gap-4"><div><span className="section-kicker">工具来源</span><h3 className="text-sm font-semibold">选择 MCP 工具</h3></div><button className="secondary-button compact" onClick={() => void onServersChanged()} disabled={busy}><RefreshCw aria-hidden="true" size={13} />刷新能力</button></div>
          {selectableServers.length === 0 ? <EmptyState icon={Code2} title="没有可选择的工具" text="请先连接至少一个包含普通工具的 MCP 服务，然后刷新能力。" />
            : <><div className="mb-3 flex flex-wrap items-center gap-2"><label className="relative min-w-56 flex-1"><Search aria-hidden="true" className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-muted" size={14} /><input className={`${inputClass} pl-9`} name="publication-tool-search" autoComplete="off" value={toolQuery} onChange={(event) => setToolQuery(event.target.value)} placeholder="搜索服务、工具名称或说明…" aria-label="搜索可发布工具" /></label><button className={cx("secondary-button", selectedToolsOnly && "border-accent text-accent")} onClick={() => setSelectedToolsOnly((current) => !current)}><Check aria-hidden="true" size={14} />仅看已选 ({form.draft.length})</button></div>
            {visibleServers.length === 0 ? <div className="rounded-ui border border-dashed border-border px-4 py-8 text-center text-[13px] text-muted">没有匹配的工具。</div>
              : <div className="space-y-2" aria-busy={toolQuery !== deferredToolQuery}>{visibleServers.map((server) => {
                const sourceServer = selectableServers.find((item) => item.id === server.id)!;
                const selectedCount = sourceServer.tools.filter((tool) => bindingIndex(server.id, tool.name) >= 0).length;
                return <details key={server.id} className="group overflow-hidden rounded-ui border border-border-subtle [content-visibility:auto] [contain-intrinsic-size:auto_56px]" open={deferredToolQuery.trim() || selectedToolsOnly ? true : undefined}>
              <summary className="flex cursor-pointer list-none items-center gap-3 bg-surface-subtle px-4 py-3"><ChevronDown className="flex-none text-muted transition-transform group-open:rotate-180" size={15} /><strong className="min-w-0 flex-1 truncate text-[13px] font-medium">{server.config.displayName}</strong><code className="truncate text-[11px] text-muted">{server.id}</code><span className="flex-none rounded-full bg-surface-strong px-2 py-0.5 text-[11px] text-copy">{selectedCount}/{sourceServer.tools.length}</span></summary>
              <div className="max-h-72 divide-y divide-border-subtle overflow-y-auto">{server.tools.map((tool) => {
                const index = bindingIndex(server.id, tool.name);
                const appKind = appResourceUri(tool) ? "MCP App" : undefined;
                return <label key={tool.name} className="flex cursor-pointer items-start gap-3 px-4 py-3 hover:bg-surface-subtle">
                  <input type="checkbox" className="mt-1 size-4 accent-[var(--ui-accent)]" checked={index >= 0} onChange={() => toggleTool(server.id, tool.name, tool.title, tool.description)} />
                  <span className="min-w-0 flex-1"><span className="flex min-w-0 items-center gap-2"><span className="truncate text-[13px] font-medium text-ink">{tool.title ?? tool.name}</span>{appKind && <span className="inline-flex flex-none items-center gap-1 rounded-full bg-accent-soft px-2 py-0.5 text-[10px] font-medium text-accent"><Sparkles aria-hidden="true" size={10} />{appKind}</span>}</span><code className="block truncate text-[11px] text-muted">{tool.name}</code>{tool.description && <span className="mt-1 block truncate text-xs leading-5 text-copy" title={tool.description}>{tool.description}</span>}</span>
                </label>;
              })}</div>
            </details>})}</div>}</>}
        </div>

        {form.draft.length > 0 && <div><span className="section-kicker">公开命名</span><h3 className="mb-3 text-sm font-semibold">发布工具映射</h3><div className="space-y-3">{form.draft.map((binding, index) => <div className="grid gap-3 rounded-ui border border-border-subtle bg-surface-subtle p-4 sm:grid-cols-2" key={`${binding.sourceServerId}:${binding.sourceToolName}`}>
          <label className="flex flex-col gap-1 text-xs font-medium text-copy">公开工具名<input className={inputClass} name={`exposed-name-${index}`} autoComplete="off" spellCheck={false} value={binding.exposedName} onChange={(event) => updateBinding(index, { exposedName: event.target.value })} /></label>
          <label className="flex flex-col gap-1 text-xs font-medium text-copy">公开标题<input className={inputClass} name={`exposed-title-${index}`} autoComplete="off" value={binding.title ?? ""} onChange={(event) => updateBinding(index, { title: event.target.value || undefined })} /></label>
          <div className="sm:col-span-2 text-[11px] text-muted"><code>{binding.sourceServerId}/{binding.sourceToolName}</code></div>
        </div>)}</div></div>}

        {!creating && selected?.activeRevision && <div className="rounded-ui border border-border bg-surface-subtle p-4"><div className="flex flex-wrap items-center justify-between gap-3"><div className="min-w-0"><span className="section-kicker">当前生效</span><div className="mt-1 truncate font-mono text-xs text-ink" translate="no">{publicationAddress(selected, platformMode)}</div><p className="mt-1 text-xs text-muted">修订版 {selected.activeRevision.revision} · {selected.activeRevision.tools.length} 个工具 · {new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" }).format(new Date(selected.activeRevision.publishedAt))}</p></div><button className="secondary-button compact" onClick={() => void copyAddress(selected)}><Clipboard aria-hidden="true" size={13} />{copiedId === selected.id ? "已复制" : "复制地址"}</button></div></div>}
    </FormDialog>
    <ConfirmDialog
      open={deleteConfirmOpen}
      title="删除发布集"
      description={`删除“${selected?.displayName ?? "当前发布集"}”后，其独立 MCP 地址会立即失效。`}
      confirmLabel="删除发布集"
      busy={busy}
      onClose={() => setDeleteConfirmOpen(false)}
      onConfirm={() => void remove()}
    />
  </>;
}
