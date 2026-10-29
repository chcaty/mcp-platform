import { useEffect, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { ApiError, apiErrorMessage, type ApiClient } from "../../api";
import { useManagementScope } from "../../app/management-queries";
import type { MarketEntry, MarketRelease, MarketReleaseCandidate, MarketReleaseList } from "../../model";
import { marketplaceKeys } from "./marketplace-queries";
import { releaseBasePath, releaseKeys } from "./release-queries";

type Operation = "check" | "publish" | "withdraw";

/** One entry owns each draft and request; late writes never update a different source. */
export function useReleaseWorkflow(api: ApiClient, entry: MarketEntry, onPublished: () => void, readDenied = false) {
  const scope = useManagementScope();
  const client = useQueryClient();
  const instances = entry.instances.filter((instance) => instance.state === "healthy" && instance.commit && instance.imageDigest);
  const latestInstances = useRef(instances);
  latestInstances.current = instances;
  const [editorOpen, setEditorOpen] = useState(false);
  const [deploymentId, setDeploymentId] = useState("");
  const [candidate, setCandidate] = useState<MarketReleaseCandidate>();
  const [version, setVersion] = useState("");
  const [notes, setNotes] = useState("");
  const [acknowledgeWarnings, setAcknowledgeWarnings] = useState(false);
  const [withdrawing, setWithdrawing] = useState<MarketRelease>();
  const [withdrawDraft, setWithdrawDraft] = useState({ releaseId: "", reason: "" });
  const [busy, setBusy] = useState<Operation>();
  const [error, setError] = useState<string>();
  const [notice, setNotice] = useState<string>();
  const [denied, setDenied] = useState(false);
  const accessBlocked = useRef(readDenied || denied);
  accessBlocked.current = readDenied || denied;
  const request = useRef<{ epoch: number; controller?: AbortController; pending: boolean }>({ epoch: 0, pending: false });
  useEffect(() => () => { request.current.epoch++; request.current.controller?.abort(); request.current.pending = false; }, []);
  useEffect(() => {
    if (!readDenied) return;
    setEditorOpen(false); setWithdrawing(undefined); setCandidate(undefined); setAcknowledgeWarnings(false);
    setVersion(""); setNotes(""); setNotice(undefined);
  }, [readDenied]);

  const cancelCheck = () => {
    request.current.epoch++;
    request.current.controller?.abort();
    request.current.controller = undefined;
    request.current.pending = false;
    setBusy(undefined);
  };
  const begin = (operation: Operation) => {
    if (request.current.pending || accessBlocked.current) return;
    const controller = new AbortController();
    const epoch = ++request.current.epoch;
    request.current.controller = controller; request.current.pending = true;
    setBusy(operation); setError(undefined); setNotice(undefined);
    return { signal: controller.signal, current: () => epoch === request.current.epoch && !controller.signal.aborted };
  };
  const finish = (operation: { current: () => boolean }) => {
    if (!operation.current()) return;
    request.current.pending = false; request.current.controller = undefined; setBusy(undefined);
  };
  const fail = (reason: unknown) => {
    setError(apiErrorMessage(reason));
    if (reason instanceof ApiError && [401, 403].includes(reason.status)) {
      accessBlocked.current = true;
      setDenied(true); setEditorOpen(false); setWithdrawing(undefined); setCandidate(undefined);
      setVersion(""); setNotes(""); setAcknowledgeWarnings(false);
    }
  };
  const reconcile = async (release: MarketRelease, created: boolean) => {
    if (accessBlocked.current) return false;
    const key = releaseKeys.entry(scope, entry.id);
    await client.cancelQueries({ queryKey: key });
    if (accessBlocked.current) return false;
    client.setQueriesData<MarketReleaseList>({ queryKey: key }, (current) => {
      if (!current) return current;
      const exists = current.items.some((item) => item.id === release.id);
      const items = exists ? current.items.map((item) => item.id === release.id ? release : item)
        : created && current.offset === 0 ? [release, ...current.items].slice(0, current.limit) : current.items;
      return { ...current, items, total: current.total + (created && !exists ? 1 : 0) };
    });
    // A failed GET does not turn a persisted command into a failed publish.
    void client.invalidateQueries({ queryKey: key });
    void client.invalidateQueries({ queryKey: marketplaceKeys.detail(scope, entry.id), exact: true });
    void client.invalidateQueries({ queryKey: ["management", scope, "marketplace", "list"] });
    return true;
  };
  const selectDeployment = (id: string) => {
    if (busy === "publish") return;
    if (busy === "check") cancelCheck();
    setDeploymentId(id); setCandidate(undefined); setAcknowledgeWarnings(false); setError(undefined);
  };
  useEffect(() => {
    if (!candidate) return;
    const selected = latestInstances.current.find((instance) => instance.id === deploymentId);
    if (selected && selected.commit === candidate.commit && selected.imageDigest === candidate.digest) return;
    setCandidate(undefined); setAcknowledgeWarnings(false);
    setError("实例状态或产物已经变化，请重新检查发布条件。");
  }, [entry.instances, deploymentId, candidate]);

  const check = async () => {
    if (!deploymentId) { setError("请选择一个健康且记录了固定源码和镜像摘要的部署实例。"); return; }
    const operation = begin("check");
    if (!operation) return;
    setCandidate(undefined); setAcknowledgeWarnings(false);
    try {
      const result = await api<MarketReleaseCandidate>(`${releaseBasePath(entry.id)}/release-check`, {
        method: "POST", body: JSON.stringify({ deploymentId }), signal: operation.signal,
      });
      if (!operation.current() || accessBlocked.current) return;
      const selected = latestInstances.current.find((instance) => instance.id === deploymentId);
      if (result.deploymentId !== deploymentId || !selected || selected.commit !== result.commit || selected.imageDigest !== result.digest) {
        setError("实例状态或产物已经变化，请重新检查发布条件。"); return;
      }
      setCandidate(result);
    } catch (reason) { if (operation.current()) fail(reason); }
    finally { finish(operation); }
  };
  const publish = async () => {
    if (!candidate || !["passed", "warning"].includes(candidate.quality.status)) return;
    if (!version.trim()) { setError("请填写发行版本号。"); return; }
    if (candidate.quality.status === "warning" && !acknowledgeWarnings) { setError("请先确认发布检查中的警告。"); return; }
    const operation = begin("publish");
    if (!operation) return;
    try {
      const result = await api<MarketRelease>(`${releaseBasePath(entry.id)}/releases`, {
        method: "POST", body: JSON.stringify({ deploymentId: candidate.deploymentId, version: version.trim(), ...(notes.trim() ? { notes: notes.trim() } : {}), fingerprint: candidate.fingerprint, ...(candidate.quality.status === "warning" ? { acknowledgeWarnings: true } : {}) }), signal: operation.signal,
      });
      if (!operation.current() || accessBlocked.current) return;
      if (!await reconcile(result, true) || !operation.current() || accessBlocked.current) return;
      setEditorOpen(false); setCandidate(undefined); setAcknowledgeWarnings(false);
      setNotice(`发行版本 ${result.version} 已发布。`);
      onPublished();
    } catch (reason) {
      if (!operation.current()) return;
      if (reason instanceof ApiError && reason.status === 409) {
        setCandidate(undefined); setAcknowledgeWarnings(false);
        setError(`发布依据或版本记录已经变化，请重新检查后确认：${apiErrorMessage(reason)}`);
      } else fail(reason);
    } finally { finish(operation); }
  };
  const withdraw = async () => {
    if (!withdrawing || withdrawing.status !== "published") return;
    if (!withdrawDraft.reason.trim()) { setError("请填写撤回原因。"); return; }
    const operation = begin("withdraw");
    if (!operation) return;
    try {
      const result = await api<MarketRelease>(`${releaseBasePath(entry.id)}/releases/${encodeURIComponent(withdrawing.id)}/withdraw`, {
        method: "POST", body: JSON.stringify({ expectedRevision: withdrawing.revision, reason: withdrawDraft.reason.trim() }), signal: operation.signal,
      });
      if (!operation.current() || accessBlocked.current) return;
      if (!await reconcile(result, false) || !operation.current() || accessBlocked.current) return;
      setWithdrawing(undefined); setNotice(`发行版本 ${result.version} 已撤回上架，现有实例继续运行。`);
    } catch (reason) {
      if (!operation.current()) return;
      if (reason instanceof ApiError && reason.status === 409) {
        setWithdrawing(undefined);
        setError(`版本记录已变化，请刷新后重新选择要撤回的版本：${apiErrorMessage(reason)}`);
        void client.invalidateQueries({ queryKey: releaseKeys.entry(scope, entry.id) });
      } else fail(reason);
    } finally { finish(operation); }
  };

  return {
    instances, editorOpen, deploymentId, selectDeployment, candidate, version, setVersion, notes, setNotes,
    acknowledgeWarnings, setAcknowledgeWarnings, withdrawing, withdrawReason: withdrawDraft.reason,
    setWithdrawReason: (reason: string) => setWithdrawDraft((current) => ({ ...current, reason })),
    busy, error, notice, denied,
    openEditor: () => { setEditorOpen(true); setError(undefined); setNotice(undefined); },
    closeEditor: () => { if (busy === "publish") return; if (busy === "check") cancelCheck(); setEditorOpen(false); setCandidate(undefined); setAcknowledgeWarnings(false); setError(undefined); },
    openWithdraw: (release: MarketRelease) => { setWithdrawing(release); setWithdrawDraft((current) => current.releaseId === release.id ? current : { releaseId: release.id, reason: "" }); setError(undefined); setNotice(undefined); },
    closeWithdraw: () => { if (busy !== "withdraw") { setWithdrawing(undefined); setError(undefined); } },
    clearDenied: () => setDenied(false), check, publish, withdraw,
  };
}

export type ReleaseWorkflow = ReturnType<typeof useReleaseWorkflow>;
