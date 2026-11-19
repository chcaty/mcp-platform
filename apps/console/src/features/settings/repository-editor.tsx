import { useId, useState } from "react";
import { GitBranch } from "lucide-react";
import { ApiError, apiErrorMessage } from "../../api";
import { Button } from "../../components/button";
import { FormDialog } from "../../components/form-dialog";
import { TextField } from "../../components/form-fields";
import { InlineNotice } from "../../components/inline-notice";
import { SelectControl } from "../../components/select-control";
import { ToggleField } from "../../components/toggle-field";
import type { ApiClient, RepositorySpec, RepositoryView } from "../../model";
import { RepositoryDeployKeyPanel } from "./repository-deploy-key";
import { REPOSITORY_ID_PATTERN, useRepositoryKeys } from "./repository-keys";

// Most selections use the short comma-separated form. A JSON array keeps
// individual directory names lossless when they contain those separators.
function formatSelection(ids: string[]): string {
  return ids.some((id) => /[,\s]/.test(id)) || ids[0]?.startsWith("[") ? JSON.stringify(ids) : ids.join(", ");
}

function parseSelection(input: string): string[] {
  const text = input.trim();
  if (text.startsWith("[")) {
    const message = '请用字符串数组填写检出目录，例如 ["Accounts Payable", "a,b"]。';
    let ids: unknown;
    try { ids = JSON.parse(text); } catch {
      // Brackets are also valid in plain Git directory names, e.g. [internal].
      if (/^\[\s*"/.test(text)) throw new Error(message);
    }
    if (ids !== undefined) {
      if (!Array.isArray(ids) || !ids.every((id) => typeof id === "string" && id.length > 0)) throw new Error(message);
      return [...new Set<string>(ids)];
    }
  }
  return [...new Set(text.split(/[\s,]+/).filter(Boolean))];
}

export function RepositoryEditor({ api, initial, entries, catalogReady, onClose, onSaved, onConflict }: {
  api: ApiClient;
  initial?: RepositorySpec;
  entries: RepositoryView[];
  catalogReady: boolean;
  onClose: () => void;
  onSaved: (repository: RepositoryView) => Promise<void>;
  onConflict: () => void;
}) {
  const formId = useId();
  const [draft, setDraft] = useState<RepositorySpec>(() => initial ?? {
    id: "", url: "", auth: "ssh-key", ref: "main", enabled: true, content: "mcp",
  });
  const [selection, setSelection] = useState(() => formatSelection(initial?.mcpSelection?.mcpIds ?? []));
  const [conflictingId, setConflictingId] = useState<string>();
  const [error, setError] = useState<string>();
  const [saving, setSaving] = useState(false);
  const repoId = draft.id.trim();
  const idInUse = !initial && (conflictingId === repoId || entries.some(({ spec }) => spec.id === repoId));
  const showKeys = draft.auth === "ssh-key" && !idInUse && (Boolean(initial) || catalogReady);
  const keys = useRepositoryKeys(api, repoId, showKeys, Boolean(initial));
  const busy = saving || keys.repoKeyWriting;
  const setField = (patch: Partial<RepositorySpec>) => setDraft((current) => ({ ...current, ...patch }));

  async function save() {
    if (busy || idInUse) return;
    if (!repoId || !draft.url.trim()) { setError("请填写仓库 id 与 Git URL。"); return; }
    if (!REPOSITORY_ID_PATTERN.test(repoId)) { setError("仓库 ID 以字母/数字开头，只能包含字母、数字、-、_。"); return; }
    setError(undefined);
    let mcpIds: string[];
    try { mcpIds = parseSelection(selection); } catch (reason) { setError(apiErrorMessage(reason)); return; }
    setSaving(true);
    try {
      const repository = await api<RepositoryView>(`/api/repositories/${encodeURIComponent(repoId)}`, {
        method: "PUT",
        headers: initial ? undefined : { "If-None-Match": "*" },
        body: JSON.stringify({
          ...draft, id: repoId, url: draft.url.trim(),
          username: draft.auth === "https-token" ? draft.username : undefined,
          secretRef: draft.auth === "https-token" ? draft.secretRef : undefined,
          mcpSelection: draft.content !== "skill" && mcpIds.length ? { mcpIds } : undefined,
        }),
      });
      await onSaved(repository);
    } catch (reason) {
      if (!initial && reason instanceof ApiError && reason.status === 412) {
        setConflictingId(repoId);
        onConflict();
      } else {
        setError(apiErrorMessage(reason));
      }
    } finally { setSaving(false); }
  }

  return <FormDialog open onClose={() => { if (!busy) onClose(); }} icon={GitBranch}
    title={initial ? `编辑仓库 ${initial.id}` : "新增源码仓库"} description="配置代码来源、访问凭据和自动同步。"
    closeLabel="关闭仓库配置" panelClassName="max-w-[760px]"
    footer={<>
      <Button onClick={onClose} disabled={busy}>取消</Button>
      <Button type="submit" form={formId} variant="primary" disabled={busy || idInUse}>{saving ? "保存中…" : initial ? "保存更新" : "注册仓库"}</Button>
    </>}>
    <form id={formId} onSubmit={(event) => { event.preventDefault(); void save(); }}>
      <fieldset disabled={busy} className="grid min-w-0 grid-cols-2 items-start gap-4 border-0 p-0 max-sm:grid-cols-1">
        {error && !idInUse && <InlineNotice className="col-span-full" tone="danger">{error}</InlineNotice>}
        {idInUse && <InlineNotice className="col-span-full" tone="danger">仓库 ID {repoId} 已被占用，请更换 ID 或返回列表编辑已有仓库。</InlineNotice>}
        <TextField label="仓库 ID" indicator="必填" value={draft.id} placeholder="my-mcps"
          onChange={(event) => { setError(undefined); setField({ id: event.target.value }); }} disabled={Boolean(initial)} />
        <TextField label="分支或标签" value={draft.ref} placeholder="main" onChange={(event) => setField({ ref: event.target.value })} />
        <TextField className="col-span-full" label="Git URL" indicator="必填" value={draft.url} placeholder="git@gitee.com:org/mcps.git 或 https://…"
          onChange={(event) => setField({ url: event.target.value })} />
        <div className="form-field col-span-full"><span className="form-field__label">仓库内容</span>
          <SelectControl value={draft.content ?? "mcp"} ariaLabel="仓库内容" options={[{ value: "mcp", label: "MCP" }, { value: "skill", label: "Skills" }, { value: "both", label: "MCP 与 Skills" }]}
            onChange={(content) => setField({ content })} />
        </div>
        <div className="col-span-full mt-1 flex items-center gap-3 text-xs text-muted after:h-px after:flex-1 after:bg-border-subtle"><span>访问凭据</span></div>
        <div className="form-field"><span className="form-field__label">认证方式</span><SelectControl value={draft.auth}
          options={[{ value: "ssh-key", label: "SSH Key" }, { value: "https-token", label: "HTTPS Token" }]}
          onChange={(auth) => setField({ auth })} ariaLabel="仓库认证方式" /></div>
        {draft.auth === "https-token" && <>
          <TextField label="用户名" indicator="可选" value={draft.username ?? ""} placeholder="Git 用户名" onChange={(event) => setField({ username: event.target.value || undefined })} />
          <TextField className="col-span-full" label="Secret 引用" indicator="可选" value={draft.secretRef ?? ""} placeholder="env:GIT_TOKEN 或挂载的 Secret"
            onChange={(event) => setField({ secretRef: event.target.value || undefined })} hint="仅保存 Secret 引用，不在页面中保存 Token 明文。" />
        </>}
        {showKeys && <RepositoryDeployKeyPanel repoId={repoId} idValid={REPOSITORY_ID_PATTERN.test(repoId)}
          deployKey={keys.repoKey} loading={keys.repoKeyLoading} busy={keys.repoKeyWriting} copied={keys.repoKeyCopied}
          notice={keys.repoKeyNotice} error={keys.repoKeyError} onGenerate={() => void keys.generateRepoKey(false)}
          onRegenerate={initial ? () => void keys.generateRepoKey(true) : undefined} onCopy={() => void keys.copyRepoKey()}
          platformKey={keys.platformKey} platformKeyBusy={keys.platformKeyBusy} platformKeyError={keys.platformKeyError}
          platformCopied={keys.platformCopied} onCopyPlatformKey={() => void keys.copyPlatformKey()} />}
        {draft.content !== "skill" && <TextField className="col-span-full" label="MCP 扫描目录" indicator="可选"
          hint={'顶层目录用逗号或空格分隔，留空扫描整个仓库。启用 Skills 时会完整检出，目录选择仅限制 MCP 扫描。目录名含空格或逗号时可写成 ["Accounts Payable", "a,b"]。'}
          value={selection} placeholder="例如：weather-mcp, order-mcp" onChange={(event) => setSelection(event.target.value)} />}
        <div className="col-span-full rounded-ui border border-border-subtle bg-surface-subtle p-3">
          <ToggleField checked={draft.enabled} onChange={(enabled) => setField({ enabled })} label="启用自动同步" />
        </div>
      </fieldset>
    </form>
  </FormDialog>;
}
