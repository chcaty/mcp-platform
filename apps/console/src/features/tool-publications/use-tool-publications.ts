import { useCallback, useEffect, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ApiError } from "../../api";
import { useManagementScope } from "../../app/management-queries";
import { copyText } from "../../components/common";
import type { ApiClient, PlatformMode, ToolPublication } from "../../model";
import { blankForm, publicationAddress, toForm, type PublicationForm } from "./publication-model";

type Action = "save" | "validate" | "publish";
const messageOf = (reason: unknown) => reason instanceof Error ? reason.message : String(reason);

/** List refreshes never replace a user's draft. Writes reconcile partial success explicitly. */
export function useToolPublications(api: ApiClient, platformMode?: PlatformMode) {
  const scope = useManagementScope();
  const queryClient = useQueryClient();
  const queryKey = ["management", scope, "tool-publications"] as const;
  const list = useQuery({ queryKey, queryFn: ({ signal }) => api<ToolPublication[]>("/api/tool-publications", { signal }) });
  const accessError = list.error instanceof ApiError && [401, 403, 404].includes(list.error.status) ? list.error : undefined;
  const blocked = Boolean(accessError);
  const accessBlocked = useRef(blocked);
  accessBlocked.current = blocked;
  const publications = blocked ? [] : list.data ?? [];
  const [selectedId, setSelectedId] = useState<string>();
  const [form, setForm] = useState<PublicationForm>(blankForm);
  const [creating, setCreating] = useState(false);
  const [busy, setBusy] = useState(false);
  const pending = useRef(false);
  const [message, setMessage] = useState<string>();
  const [error, setError] = useState<string>();
  const [copiedId, setCopiedId] = useState<string>();
  const copyTimer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const [editorOpen, setEditorOpen] = useState(false);
  useEffect(() => () => clearTimeout(copyTimer.current), []);
  useEffect(() => {
    if (!accessError) return;
    setSelectedId(undefined); setForm(blankForm()); setCreating(false); setEditorOpen(false);
    setMessage(undefined); setError(undefined); setCopiedId(undefined); clearTimeout(copyTimer.current);
    window.dispatchEvent(new Event("mcp-platform-auth-changed"));
  }, [accessError]);

  const { refetch } = list;
  const refresh = useCallback(async (syncId?: string) => {
    const { data } = await refetch({ throwOnError: true });
    const fresh = data?.find((item) => item.id === syncId);
    if (fresh) { setSelectedId(fresh.id); setForm(toForm(fresh)); setCreating(false); }
  }, [refetch]);
  const updateList = async (saved: ToolPublication) => {
    if (accessBlocked.current) return false;
    // A GET started before this write must not overwrite its accepted result.
    await queryClient.cancelQueries({ queryKey });
    if (accessBlocked.current) return false;
    queryClient.setQueryData<ToolPublication[]>(queryKey,
      (current = []) => [...current.filter((item) => item.id !== saved.id), saved].sort((a, b) => a.displayName.localeCompare(b.displayName)));
    return true;
  };
  const selected = publications.find((item) => item.id === selectedId);

  const selectPublication = (publication: ToolPublication) => {
    if (accessBlocked.current) return;
    setSelectedId(publication.id); setForm(toForm(publication)); setCreating(false);
    setMessage(undefined); setError(undefined); setEditorOpen(true);
  };
  const startCreate = () => {
    if (accessBlocked.current) return;
    setSelectedId(undefined); setForm(blankForm()); setCreating(true);
    setMessage(undefined); setError(undefined); setEditorOpen(true);
  };

  const perform = async (action: Action) => {
    if (accessBlocked.current || pending.current) return;
    if (!form.id.trim() || !form.displayName.trim()) { setError("请填写发布集 ID 和名称。"); return; }
    pending.current = true; setBusy(true); setError(undefined); setMessage(undefined);
    let phase: Action = "save";
    try {
      const saved = await api<ToolPublication>(creating ? "/api/tool-publications" : `/api/tool-publications/${encodeURIComponent(form.id)}`, {
        method: creating ? "POST" : "PUT", body: JSON.stringify({
          ...(creating ? { id: form.id.trim() } : {}), displayName: form.displayName.trim(),
          ...(form.description.trim() ? { description: form.description.trim() } : {}), enabled: form.enabled, draft: form.draft,
        }),
      });
      if (!await updateList(saved)) return;
      setSelectedId(saved.id); setForm(toForm(saved)); setCreating(false);
      if (action === "save") { setMessage("草稿已保存。工具映射在重新发布后生效。"); return; }
      phase = action;
      const result = await api<ToolPublication | { valid: true }>(`/api/tool-publications/${encodeURIComponent(saved.id)}/${action}`, { method: "POST" });
      if (action === "publish") {
        const published = result as ToolPublication;
        if (!await updateList(published)) return;
        setForm(toForm(published));
        setMessage(`已发布修订版 ${published.activeRevision?.revision ?? ""}，独立 MCP 地址已生效。`);
      } else { setMessage("校验通过：来源服务在线，工具描述与当前能力一致。"); }
    } catch (reason) {
      const detail = messageOf(reason);
      const partial = reason instanceof ApiError && reason.status === 503 ? reason.details : undefined;
      if (partial?.saved === true || phase === "publish") {
        try { await refresh(form.id.trim()); } catch { /* Keep the action error and the last known list. */ }
      }
      setError(phase === "save" ? detail : phase === "validate" ? `草稿已保存，但校验失败：${detail}`
        : partial?.persistedRevision ? `修订版 ${partial.persistedRevision} 已保存，但网关同步未完成：${detail}` : `发布操作未完成：${detail}`);
    } finally { pending.current = false; setBusy(false); }
  };

  const remove = async () => {
    if (accessBlocked.current || !selected || pending.current) return;
    pending.current = true; setBusy(true); setError(undefined); setMessage(undefined);
    try {
      await api(`/api/tool-publications/${encodeURIComponent(selected.id)}`, { method: "DELETE" });
      if (accessBlocked.current) return;
      await queryClient.cancelQueries({ queryKey });
      if (accessBlocked.current) return;
      queryClient.setQueryData<ToolPublication[]>(queryKey, (current = []) => current.filter((item) => item.id !== selected.id));
      setEditorOpen(false); setMessage("发布集已删除。");
    } catch (reason) {
      if (reason instanceof ApiError && reason.status === 503 && reason.details?.deleted === true) {
        if (accessBlocked.current) return;
        await queryClient.cancelQueries({ queryKey });
        if (accessBlocked.current) return;
        queryClient.setQueryData<ToolPublication[]>(queryKey, (current = []) => current.filter((item) => item.id !== selected.id));
        setEditorOpen(false); setError(`发布集已删除，但网关同步未完成：${messageOf(reason)}`);
      } else { setError(`删除失败：${messageOf(reason)}`); }
    } finally { pending.current = false; setBusy(false); }
  };

  const copyAddress = async (publication: ToolPublication) => {
    if (accessBlocked.current || !publication.activeRevision) return;
    if (!await copyText(publicationAddress(publication, platformMode))) { setError("复制失败，请手动复制地址。"); return; }
    clearTimeout(copyTimer.current); setCopiedId(publication.id);
    copyTimer.current = setTimeout(() => setCopiedId(undefined), 1600);
  };
  const dismissMessage = useCallback(() => setMessage(undefined), []);
  return { publications, selected, form: blocked ? blankForm() : form, setForm, creating: !blocked && creating, busy,
    message: blocked ? undefined : message, dismissMessage, error: blocked ? undefined : error,
    loadError: list.error ? messageOf(list.error) : undefined, loading: list.isFetching,
    copiedId: blocked ? undefined : copiedId, editorOpen: !blocked && editorOpen, setEditorOpen, refresh, selectPublication, startCreate, perform, remove, copyAddress };
}
