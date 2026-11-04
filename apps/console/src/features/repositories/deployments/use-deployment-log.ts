import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { apiErrorMessage, type ApiClient } from "../../../api";
import type { Deployment } from "../../../model";
import { createSelectionRequests } from "../../../lib/selection-requests";
import { useCopyFeedback } from "../../../lib/use-copy-feedback";
import { appendLogWindow } from "../log-tailing";

/** Owns the selected instance's log reads, polling and copy feedback. */
export function useDeploymentLog(api: ApiClient, deployments: Deployment[]) {
  const [logDeploymentId, setLogDeploymentId] = useState<string>();
  const [logLines, setLogLines] = useState<string[]>([]);
  const [logBusy, setLogBusy] = useState(false);
  const [logMissing, setLogMissing] = useState(false);
  const [logError, setLogError] = useState<string>();
  const [lineLimit, setLineLimit] = useState(500);
  const [autoRefresh, setAutoRefresh] = useState(true);
  const requests = useRef(createSelectionRequests());
  const activeRequest = useRef<{ key: string; controller: AbortController; promise: Promise<void> } | undefined>(undefined);
  const selectionKey = `${logDeploymentId ?? ""}:${lineLimit}`;
  const { state: copyState, copy } = useCopyFeedback(selectionKey);
  requests.current.select(selectionKey);
  const logDeployment = useMemo(() => deployments.find((item) => item.id === logDeploymentId), [deployments, logDeploymentId]);

  const loadRuntimeLog = useCallback((): Promise<void> => {
    if (!logDeploymentId) return Promise.resolve();
    if (activeRequest.current?.key === selectionKey) return activeRequest.current.promise;
    activeRequest.current?.controller.abort();
    const controller = new AbortController();
    const isCurrent = requests.current.begin();
    setLogBusy(true);
    setLogError(undefined);
    const promise = (async () => {
      try {
        const result = await api<{ lines: string[]; missing?: boolean }>(`/api/deployments/${encodeURIComponent(logDeploymentId)}/container-log?lines=${lineLimit}`, { signal: controller.signal });
        if (!isCurrent()) return;
        setLogLines(appendLogWindow([], result.lines ?? []));
        setLogMissing(Boolean(result.missing));
      } catch (reason) {
        if (isCurrent()) setLogError(apiErrorMessage(reason));
      } finally {
        if (isCurrent()) setLogBusy(false);
        if (activeRequest.current?.controller === controller) activeRequest.current = undefined;
      }
    })();
    activeRequest.current = { key: selectionKey, controller, promise };
    return promise;
  }, [api, lineLimit, logDeploymentId, selectionKey]);

  useEffect(() => {
    if (!logDeploymentId) return;
    let cancelled = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const tick = async () => {
      await loadRuntimeLog();
      if (!cancelled && autoRefresh && logDeployment?.state !== "stopped") timer = setTimeout(() => void tick(), 3_000);
    };
    void tick();
    return () => {
      cancelled = true;
      if (timer) clearTimeout(timer);
      requests.current.invalidate();
      activeRequest.current?.controller.abort();
      activeRequest.current = undefined;
    };
  }, [autoRefresh, loadRuntimeLog, logDeployment?.state, logDeploymentId]);

  const openRuntimeLog = (item: Deployment) => {
    setLogDeploymentId(item.id);
    setLogLines([]);
    setLogMissing(false);
    setLogError(undefined);
  };

  const closeRuntimeLog = () => {
    requests.current.invalidate();
    activeRequest.current?.controller.abort();
    setLogDeploymentId(undefined);
  };

  const copyRuntimeLog = async () => {
    if (!logLines.length) return;
    const success = await copy(logLines.join("\n"));
    if (success === false) setLogError("复制失败，请手动选择日志内容。");
  };

  return { logDeploymentId, logDeployment, logLines, logBusy, logMissing, logError, lineLimit, setLineLimit,
    autoRefresh, setAutoRefresh, copied: copyState === "copied", loadRuntimeLog, openRuntimeLog, closeRuntimeLog, copyRuntimeLog };
}
