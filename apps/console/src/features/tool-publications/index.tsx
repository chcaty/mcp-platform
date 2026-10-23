import { useCallback, useEffect, useMemo, useState } from "react";
import { ArrowRight, Boxes, Check, Clipboard, GitBranch, PencilLine, Plus, RefreshCw, Rocket, Save, Trash2 } from "lucide-react";
import type { ApiClient, PlatformMode, ServerSnapshot, ToolPublication, ToolPublicationDraftBinding } from "../../model";
import { isAppOnlyTool } from "../../lib/mcp-capabilities";
import { cx, ToggleField } from "../../components/common";
import { EmptyState } from "../../components/empty-state";
import { EntityCard } from "../../components/entity-card";
import { TextAreaField, TextField } from "../../components/form-fields";
import { FormDialog } from "../../components/form-dialog";
import { ConfirmDialog } from "../../components/confirm-dialog";
import { InlineNotice } from "../../components/inline-notice";
import { PageIntro } from "../../components/page-intro";
import { ApiError } from "../../api";
import { PageBody } from "../../components/page-shell";
import { blankForm, publicationAddress, toForm, visiblePublicationDraft, type PublicationForm } from "./publication-model";
import { PublicationToolPicker } from "./publication-tool-picker";


export function ToolPublicationsView({ api, servers, platformMode, onServersChanged, onOpenServices, onOpenRepositories }: {
  api: ApiClient;
  servers: ServerSnapshot[];
  platformMode?: PlatformMode;
  onServersChanged: () => Promise<void>;
  onOpenServices: () => void;
  onOpenRepositories: () => void;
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
      if (reason instanceof ApiError && reason.details?.saved === true) await load(form.id.trim());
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
      if (action === "publish") await load(saved.id);
      const detail = reason instanceof Error ? reason.message : String(reason);
      setError(action === "publish" ? `发布操作未完成：${detail}` : `草稿已保存，但校验失败：${detail}`);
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
      await load();
      setDeleteConfirmOpen(false);
      setEditorOpen(false);
      setError(`删除操作未完成：${reason instanceof Error ? reason.message : String(reason)}`);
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
    <PageBody>
      <PageIntro className="mb-4" title="独立 MCP 入口" description="将已注册服务的普通工具组合为可独立访问的发布集。" actions={publications.length > 0 ? <button className="primary-button" onClick={startCreate} disabled={selectableServers.length === 0}><Plus aria-hidden="true" size={15} />新建发布集</button> : undefined} />
      {error && !editorOpen && <InlineNotice className="mb-4" tone="danger">{error}</InlineNotice>}
      {message && !editorOpen && <InlineNotice className="mb-4" tone="success" onDismiss={dismissMessage} autoDismissMs={4_000}>{message}</InlineNotice>}
      {selectableServers.length === 0 && publications.length > 0 && <InlineNotice className="mb-4" tone="info">当前没有可发布的普通工具。已有发布集仍可查看；接入提供普通工具的服务后可以新建。</InlineNotice>}
      {publications.length === 0 ? <EmptyState icon={Boxes} title={selectableServers.length ? "还没有发布集" : "暂无可发布的工具"} text={selectableServers.length ? "选择已有 MCP 工具，组合为独立入口。" : platformMode?.capabilities.repositories ? "先从仓库同步、构建并部署提供普通工具的 MCP，或接入外部服务。" : "当前连接的服务没有普通工具。请先接入或启动提供普通工具的 MCP 服务。"} action={selectableServers.length ? <button className="primary-button" onClick={startCreate}><Plus aria-hidden="true" size={14} />新建发布集</button> : platformMode?.capabilities.repositories ? <><button className="primary-button" onClick={onOpenRepositories}><GitBranch aria-hidden="true" size={15} />查看仓库</button><button className="secondary-button" onClick={onOpenServices}>查看服务<ArrowRight aria-hidden="true" size={15} /></button></> : <button className="secondary-button" onClick={onOpenServices}>查看服务<ArrowRight aria-hidden="true" size={15} /></button>} />
        : <section className="flex flex-col gap-3">{publications.map((publication) => <EntityCard key={publication.id} className="[content-visibility:auto] [contain-intrinsic-size:auto_152px]"
          eyebrow={<><span className={cx("size-2 flex-none rounded-full", publication.enabled && publication.activeRevision ? "bg-success" : "bg-disabled")} />{publication.activeRevision ? `已发布 v${publication.activeRevision.revision}` : "草稿"}</>}
          title={publication.displayName}
          description={publication.description}
          actions={<>{publication.activeRevision && <button className="secondary-button max-sm:flex-1" onClick={() => void copyAddress(publication)}><Clipboard aria-hidden="true" size={14} />{copiedId === publication.id ? "已复制" : "复制地址"}</button>}<button className="secondary-button max-sm:flex-1" onClick={() => selectPublication(publication)}><PencilLine aria-hidden="true" size={14} />编辑</button></>}
          meta={<><code className="mono" translate="no">{publication.id}</code><span>{publication.draft.length} 个工具</span><span>{publication.enabled ? "入口已启用" : "入口已停用"}</span>{publication.activeRevision && <code className="mono min-w-0 truncate" translate="no">{publicationAddress(publication, platformMode)}</code>}</>}
        />)}</section>}
    </PageBody>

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

        <div className="grid gap-4 sm:grid-cols-2">
          <TextField label="发布集 ID" name="publication-id" autoComplete="off" spellCheck={false} value={form.id} disabled={!creating} placeholder="例如 office-tools…" onChange={(event) => setForm((current) => ({ ...current, id: event.target.value }))} hint="创建后不可修改，将用于独立 MCP 路径。" />
          <TextField label="显示名称" name="publication-display-name" autoComplete="off" value={form.displayName} placeholder="例如 Office 工具集…" onChange={(event) => setForm((current) => ({ ...current, displayName: event.target.value }))} />
          <TextAreaField className="sm:col-span-2" label="说明" name="publication-description" autoComplete="off" value={form.description} placeholder="说明使用对象和包含的能力…" onChange={(event) => setForm((current) => ({ ...current, description: event.target.value }))} />
        </div>
        <ToggleField className="rounded-ui border border-border-subtle bg-surface-subtle px-3 py-2" checked={form.enabled} onChange={(enabled) => setForm((current) => ({ ...current, enabled }))} label="启用独立 MCP 地址" description="停用后地址不可访问。" />

        <PublicationToolPicker servers={selectableServers} draft={form.draft} query={toolQuery} selectedOnly={selectedToolsOnly} busy={busy}
          onQueryChange={setToolQuery} onSelectedOnlyChange={() => setSelectedToolsOnly((current) => !current)}
          onRefresh={() => void onServersChanged()} onToggle={toggleTool} />

        {form.draft.length > 0 && <div><span className="section-kicker">公开命名</span><h3 className="mb-3 text-sm font-semibold">发布工具映射</h3><div className="space-y-3">{form.draft.map((binding, index) => <div className="grid gap-3 rounded-ui border border-border-subtle bg-surface-subtle p-4 sm:grid-cols-2" key={`${binding.sourceServerId}:${binding.sourceToolName}`}>
          <TextField label="公开工具名" name={`exposed-name-${index}`} autoComplete="off" spellCheck={false} value={binding.exposedName} onChange={(event) => updateBinding(index, { exposedName: event.target.value })} />
          <TextField label="公开标题" name={`exposed-title-${index}`} autoComplete="off" value={binding.title ?? ""} onChange={(event) => updateBinding(index, { title: event.target.value || undefined })} />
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
