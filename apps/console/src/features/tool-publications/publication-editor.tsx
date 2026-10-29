import { useState } from "react";
import { Boxes, Check, Clipboard, Rocket, Save, Trash2 } from "lucide-react";
import type { PlatformMode, ServerSnapshot, ToolPublicationDraftBinding } from "../../model";
import { ToggleField } from "../../components/common";
import { ConfirmDialog } from "../../components/confirm-dialog";
import { FormDialog } from "../../components/form-dialog";
import { TextAreaField, TextField } from "../../components/form-fields";
import { InlineNotice } from "../../components/inline-notice";
import { hasUnpublishedDraftChanges, isAppOnlyBinding, publicationAddress } from "./publication-model";
import { PublicationToolPicker } from "./publication-tool-picker";
import type { useToolPublications } from "./use-tool-publications";

export function PublicationEditor({ editor, servers, selectableServers, platformMode, onServersChanged }: {
  editor: ReturnType<typeof useToolPublications>;
  servers: ServerSnapshot[];
  selectableServers: ServerSnapshot[];
  platformMode?: PlatformMode;
  onServersChanged: () => Promise<void>;
}) {
  const { form, setForm, creating, selected, busy, error, message, copiedId, dismissMessage, setEditorOpen, perform, remove, copyAddress } = editor;
  const [toolQuery, setToolQuery] = useState("");
  const [selectedOnly, setSelectedOnly] = useState(false);
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [refreshError, setRefreshError] = useState<string>();
  const toggleTool = (serverId: string, toolName: string, title?: string, description?: string) => setForm((current) => {
    const present = current.draft.some((binding) => binding.sourceServerId === serverId && binding.sourceToolName === toolName);
    return { ...current, draft: present ? current.draft.filter((binding) => binding.sourceServerId !== serverId || binding.sourceToolName !== toolName)
      : [...current.draft, { exposedName: toolName, sourceServerId: serverId, sourceToolName: toolName, ...(title ? { title } : {}), ...(description ? { description } : {}) }] };
  });
  const updateBinding = (index: number, patch: Partial<ToolPublicationDraftBinding>) => setForm((current) => ({
    ...current, draft: current.draft.map((binding, i) => i === index ? { ...binding, ...patch } : binding),
  }));
  const refreshTools = async () => {
    setRefreshing(true); setRefreshError(undefined);
    try { await onServersChanged(); }
    catch (reason) { setRefreshError(reason instanceof Error ? reason.message : String(reason)); }
    finally { setRefreshing(false); }
  };
  return <>
    <FormDialog open onClose={() => { if (!busy) setEditorOpen(false); }} icon={Boxes}
      title={creating ? "新建工具组合" : "编辑工具组合"} description="组合已注册 MCP 的工具，对外提供一个独立入口。"
      closeLabel="关闭工具组合编辑器" panelClassName="max-w-5xl" bodyClassName="space-y-4"
      headerActions={!creating && selected ? <button className="secondary-button danger compact" onClick={() => setDeleteOpen(true)} disabled={busy}><Trash2 aria-hidden="true" size={14} />删除</button> : undefined}
      footer={<>
        <button className="secondary-button mr-auto" onClick={() => setEditorOpen(false)} disabled={busy}>取消</button>
        <button className="secondary-button" onClick={() => void perform("save")} disabled={busy}><Save aria-hidden="true" size={15} />{busy ? "处理中…" : "保存草稿"}</button>
        <button className="secondary-button" onClick={() => void perform("validate")} disabled={busy || form.draft.length === 0}><Check aria-hidden="true" size={15} />保存并校验</button>
        <button className="primary-button" onClick={() => void perform("publish")} disabled={busy || form.draft.length === 0}><Rocket aria-hidden="true" size={15} />应用配置</button>
      </>}>
      {error && <InlineNotice tone="danger">{error}</InlineNotice>}
      {message && <InlineNotice tone="success" onDismiss={dismissMessage} autoDismissMs={4_000}>{message}</InlineNotice>}
      <p className="text-xs text-muted">校验和应用配置会先保存草稿；新的工具映射仅在应用配置后生效。</p>
      <fieldset disabled={busy} className="min-w-0 space-y-4 border-0 p-0">
        <div className="grid gap-4 sm:grid-cols-2">
          <TextField label="工具组合 ID" name="publication-id" autoComplete="off" spellCheck={false} value={form.id} disabled={!creating} placeholder="例如 office-tools…" onChange={(event) => setForm((current) => ({ ...current, id: event.target.value }))} hint="创建后不可修改，将用于独立 MCP 路径。" />
          <TextField label="显示名称" name="publication-display-name" autoComplete="off" value={form.displayName} placeholder="例如 Office 工具集…" onChange={(event) => setForm((current) => ({ ...current, displayName: event.target.value }))} />
          <TextAreaField className="sm:col-span-2" label="说明" name="publication-description" autoComplete="off" value={form.description} placeholder="说明使用对象和包含的能力…" onChange={(event) => setForm((current) => ({ ...current, description: event.target.value }))} />
        </div>
        <ToggleField checked={form.enabled} onChange={(enabled) => setForm((current) => ({ ...current, enabled }))} disabled={busy} label="启用独立 MCP 地址" description="保存后立即生效；停用后地址不可访问。" />
        {refreshError && <InlineNotice tone="danger">刷新能力失败：{refreshError}</InlineNotice>}
        <PublicationToolPicker servers={selectableServers} draft={form.draft} query={toolQuery} selectedOnly={selectedOnly} busy={busy || refreshing}
          onQueryChange={setToolQuery} onSelectedOnlyChange={() => setSelectedOnly((current) => !current)} onRefresh={() => void refreshTools()} onToggle={toggleTool} />
        {form.draft.length > 0 && <section><h3 className="mb-3 text-sm font-semibold">组合工具映射</h3><div className="space-y-3">{form.draft.map((binding, index) => <div className="grid gap-3 rounded-ui border border-border-subtle bg-surface-subtle p-4 sm:grid-cols-2" key={`${binding.sourceServerId}:${binding.sourceToolName}`}>
          <TextField label="公开工具名" name={`exposed-name-${index}`} autoComplete="off" spellCheck={false} value={binding.exposedName} onChange={(event) => updateBinding(index, { exposedName: event.target.value })} />
          <TextField label="公开标题" name={`exposed-title-${index}`} autoComplete="off" value={binding.title ?? ""} onChange={(event) => updateBinding(index, { title: event.target.value || undefined })} />
          <div className="flex min-w-0 items-center justify-between gap-3 sm:col-span-2">
            <div className="min-w-0 break-words text-xs text-muted"><code>{binding.sourceServerId}/{binding.sourceToolName}</code>
              {isAppOnlyBinding(binding, servers) && <p className="mt-1 text-warning">来源工具仅 App 可见，请移除或更换后再应用配置。</p>}</div>
            <button className="secondary-button danger compact flex-none" onClick={() => setForm((current) => ({ ...current, draft: current.draft.filter((_, i) => i !== index) }))}><Trash2 aria-hidden="true" size={13} />移除</button>
          </div>
        </div>)}</div></section>}
      </fieldset>
      {!creating && selected?.activeRevision && <section className="rounded-ui border border-border bg-surface-subtle p-4">
        <div className="flex flex-wrap items-center justify-between gap-3"><div className="min-w-0"><span className="section-kicker">{selected.enabled ? "当前入口配置" : "已保存入口配置"}</span>
          <div className="mt-1 break-all font-mono text-xs text-ink" translate="no">{publicationAddress(selected, platformMode)}</div>
          <p className="mt-1 text-xs text-muted">配置修订 {selected.activeRevision.revision} · 已应用 {selected.activeRevision.tools.length} 个工具 · 草稿 {selected.draft.length} 个工具</p>
          {hasUnpublishedDraftChanges(selected) && <p className="mt-1 text-xs text-warning">草稿有未应用更改，当前入口仍使用配置修订 {selected.activeRevision.revision}。</p>}
        </div><button className="secondary-button compact" onClick={() => void copyAddress(selected)}><Clipboard aria-hidden="true" size={13} />{copiedId === selected.id ? "已复制" : "复制地址"}</button></div>
      </section>}
    </FormDialog>
    <ConfirmDialog open={deleteOpen} title="删除工具组合" description={`删除“${selected?.displayName ?? "当前工具组合"}”后，其独立 MCP 地址会立即失效。`}
      confirmLabel="删除工具组合" busy={busy} onClose={() => setDeleteOpen(false)} onConfirm={() => { void remove().finally(() => setDeleteOpen(false)); }} />
  </>;
}
