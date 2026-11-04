import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ApiError } from "../../api";
import { useManagementScope } from "../../app/management-queries";
import { createSelectionRequests } from "../../lib/selection-requests";
import { useCopyFeedback } from "../../lib/use-copy-feedback";
import type { ApiClient, PlatformMode, ToolPublication } from "../../model";
import { blankForm, publicationAddress, toForm, type PublicationForm } from "./publication-model";
import { publicationsQuery, updatePublicationCache } from "./publication-queries";

type Action = "save" | "validate" | "publish";
const messageOf = (reason: unknown) => reason instanceof Error ? reason.message : String(reason);

/** List refreshes never replace a user's draft. Writes reconcile partial success explicitly. */
export function useToolPublications(api: ApiClient, platformMode?: PlatformMode) {
  const scope = useManagementScope();
  const queryClient = useQueryClient();
  const list = useQuery(publicationsQuery(api, scope));
  const accessError = list.error instanceof ApiError && [401, 403, 404].includes(list.error.status) ? list.error : undefined;
  const blocked = Boolean(accessError);
  const accessBlocked = useRef(blocked);
  accessBlocked.current = blocked;
  const publications = blocked ? [] : list.data ?? [];
  const [selectedId, setSelectedId] = useState<string>();
  const [form, setForm] = useState<PublicationForm>(blankForm);
  const [creating, setCreating] = useState(false);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<string>();
  const [error, setError] = useState<string>();
  const [copiedId, setCopiedId] = useState<string>();
  const [editorOpen, changeEditorOpen] = useState(false);
  const copyFeedback = useCopyFeedback(JSON.stringify([scope, blocked, editorOpen, selectedId, creating, platformMode?.gatewayPublicBaseUrl, platformMode?.gatewayClusterUrl]));
  const requests = useMemo(createSelectionRequests, []);
  requests.select(JSON.stringify([scope, blocked]));
  const active = useRef<AbortController | undefined>(undefined);
  const cancel = useCallback(() => {
    requests.invalidate();
    active.current?.abort();
    active.current = undefined;
  }, [requests]);
  useEffect(() => { setBusy(false); return cancel; }, [api, cancel]);
  useEffect(() => {
    if (!accessError) return;
    cancel(); setBusy(false);
    setSelectedId(undefined); setForm(blankForm()); setCreating(false); changeEditorOpen(false);
    setMessage(undefined); setError(undefined); setCopiedId(undefined);
  }, [accessError, cancel]);

  const begin = () => {
    if (accessBlocked.current || active.current) return;
    const controller = new AbortController();
    active.current = controller;
    const current = requests.begin();
    setBusy(true); setError(undefined); setMessage(undefined);
    return { controller, current: () => current() && !controller.signal.aborted && !accessBlocked.current };
  };
  const finish = (controller: AbortController) => {
    if (active.current !== controller) return;
    active.current = undefined;
    setBusy(false);
  };
  const { refetch } = list;
  const refresh = useCallback(async (syncId?: string, current = () => !accessBlocked.current) => {
    const { data } = await refetch({ throwOnError: true });
    const fresh = data?.find((item) => item.id === syncId);
    if (fresh && current()) { setSelectedId(fresh.id); setForm(toForm(fresh)); setCreating(false); }
  }, [refetch]);
  const updateList = (saved: ToolPublication, current: () => boolean) => updatePublicationCache(queryClient, scope,
    (items) => [...items.filter((item) => item.id !== saved.id), saved].sort((a, b) => a.displayName.localeCompare(b.displayName)), current);
  const selected = publications.find((item) => item.id === selectedId);

  const setEditorOpen = (open: boolean) => { if (!active.current && (!open || !accessBlocked.current)) changeEditorOpen(open); };
  const selectPublication = (publication: ToolPublication) => {
    if (accessBlocked.current || active.current) return;
    setSelectedId(publication.id); setForm(toForm(publication)); setCreating(false);
    setMessage(undefined); setError(undefined); changeEditorOpen(true);
  };
  const startCreate = () => {
    if (accessBlocked.current || active.current) return;
    setSelectedId(undefined); setForm(blankForm()); setCreating(true);
    setMessage(undefined); setError(undefined); changeEditorOpen(true);
  };

  const perform = async (action: Action) => {
    if (accessBlocked.current || active.current) return;
    if (!form.id.trim() || !form.displayName.trim()) { setError("请填写工具组合 ID 和名称。"); return; }
    const operation = begin();
    if (!operation) return;
    const { signal } = operation.controller;
    let phase: Action = "save";
    try {
      const saved = await api<ToolPublication>(creating ? "/api/tool-publications" : `/api/tool-publications/${encodeURIComponent(form.id)}`, {
        method: creating ? "POST" : "PUT", body: JSON.stringify({
          ...(creating ? { id: form.id.trim() } : {}), displayName: form.displayName.trim(),
          ...(form.description.trim() ? { description: form.description.trim() } : {}), enabled: form.enabled, draft: form.draft,
        }), signal,
      });
      if (!await updateList(saved, operation.current)) return;
      setSelectedId(saved.id); setForm(toForm(saved)); setCreating(false);
      if (action === "save") { setMessage("草稿已保存。工具映射在应用配置后生效。"); return; }
      phase = action;
      const result = await api<ToolPublication | { valid: true }>(`/api/tool-publications/${encodeURIComponent(saved.id)}/${action}`, { method: "POST", signal });
      if (!operation.current()) return;
      if (action === "publish") {
        const published = result as ToolPublication;
        if (!await updateList(published, operation.current)) return;
        setForm(toForm(published));
        setMessage(`配置修订 ${published.activeRevision?.revision ?? ""} 已应用。${published.enabled ? "工具组合调用入口已启用。" : "工具组合调用入口仍处于停用状态。"}`);
      } else { setMessage("校验通过：来源服务在线，工具描述与当前能力一致。"); }
    } catch (reason) {
      if (!operation.current()) return;
      const detail = messageOf(reason);
      const partial = reason instanceof ApiError && reason.status === 503 ? reason.details : undefined;
      if (partial?.saved === true || phase === "publish") {
        try { await refresh(form.id.trim(), operation.current); } catch { /* Keep the action error and the last known list. */ }
      }
      if (!operation.current()) return;
      setError(phase === "save" ? detail : phase === "validate" ? `草稿已保存，但校验失败：${detail}`
        : partial?.persistedRevision ? `配置修订 ${partial.persistedRevision} 已保存，但网关同步未完成：${detail}` : `应用配置未完成：${detail}`);
    } finally { finish(operation.controller); }
  };

  const remove = async () => {
    if (!selected) return;
    const operation = begin();
    if (!operation) return;
    let syncError: string | undefined;
    try {
      try { await api(`/api/tool-publications/${encodeURIComponent(selected.id)}`, { method: "DELETE", signal: operation.controller.signal }); }
      catch (reason) {
        if (!operation.current()) return;
        if (reason instanceof ApiError && reason.status === 503 && reason.details?.deleted === true) syncError = `工具组合已删除，但网关同步未完成：${messageOf(reason)}`;
        else { setError(`删除失败：${messageOf(reason)}`); return; }
      }
      if (!await updatePublicationCache(queryClient, scope, (items) => items.filter((item) => item.id !== selected.id), operation.current)) return;
      changeEditorOpen(false);
      if (syncError) setError(syncError); else setMessage("工具组合已删除。");
    } finally { finish(operation.controller); }
  };

  const copyAddress = async (publication: ToolPublication) => {
    if (accessBlocked.current || !publication.activeRevision) return;
    const success = await copyFeedback.copy(publicationAddress(publication, platformMode));
    if (success === false) setError("复制失败，请手动复制地址。");
    else if (success) setCopiedId(publication.id);
  };
  const dismissMessage = useCallback(() => setMessage(undefined), []);
  return { publications, selected, form: blocked ? blankForm() : form, setForm, creating: !blocked && creating, busy,
    message: blocked ? undefined : message, dismissMessage, error: blocked ? undefined : error,
    loadError: list.error ? messageOf(list.error) : undefined, loading: list.isFetching,
    copiedId: !blocked && copyFeedback.state === "copied" ? copiedId : undefined, editorOpen: !blocked && editorOpen, setEditorOpen, refresh, selectPublication, startCreate, perform, remove, copyAddress };
}
