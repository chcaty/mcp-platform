import { useCallback, useEffect, useRef, useState } from "react";
import type { ApiClient } from "../../model";
import { retainUnchangedValue } from "../../lib/polling-state";
import { appendLogWindow } from "../repositories/log-tailing";

type RuntimeLogResponse = {
  available: boolean;
  reason?: "local-process" | "not-managed";
  lines: string[];
  missing?: boolean;
};

/** Keeps a log dialog's polling separate from the selected service's UI state. */
export function useRuntimeLogs(api: ApiClient, serverId: string, deploymentState: string | undefined, open: boolean) {
  const [logLines, setLogLines] = useState<string[]>([]);
  const [logBusy, setLogBusy] = useState(false);
  const [logMissing, setLogMissing] = useState(false);
  const [logError, setLogError] = useState<string>();
  const [lineLimit, setLineLimit] = useState(500);
  const [autoRefresh, setAutoRefresh] = useState(true);
  const activeRequest = useRef<symbol | undefined>(undefined);

  const loadLogs = useCallback(async (manual = true) => {
    if (!deploymentState || activeRequest.current) return;
    const request = Symbol("runtime logs");
    activeRequest.current = request;
    if (manual) {
      setLogBusy(true);
      setLogError(undefined);
    }
    try {
      const result = await api<RuntimeLogResponse>(`/api/servers/${encodeURIComponent(serverId)}/runtime-log?lines=${lineLimit}`);
      if (activeRequest.current !== request) return;
      setLogLines((previous) => retainUnchangedValue(previous, appendLogWindow([], result.lines ?? [])));
      setLogMissing(Boolean(result.missing));
      setLogError(result.available ? undefined : result.reason === "local-process"
        ? "该服务由本地进程托管，不提供容器日志。" : "该服务不由平台容器运行时托管。");
    } catch (reason) {
      if (activeRequest.current === request) {
        // Keep the last successful tail visible during a transient failure.
        setLogError(reason instanceof Error ? reason.message : String(reason));
      }
    } finally {
      if (activeRequest.current === request) {
        activeRequest.current = undefined;
        if (manual) setLogBusy(false);
      }
    }
  }, [api, deploymentState, lineLimit, serverId]);

  useEffect(() => {
    activeRequest.current = undefined;
    setLogLines([]);
    setLogBusy(false);
    setLogMissing(false);
    setLogError(undefined);
  }, [serverId]);

  useEffect(() => {
    if (!open || !deploymentState) return;
    void loadLogs();
    if (!autoRefresh || deploymentState === "stopped") return;
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") void loadLogs(false);
    }, 3_000);
    return () => {
      window.clearInterval(timer);
      activeRequest.current = undefined;
    };
  }, [autoRefresh, deploymentState, loadLogs, open]);

  return { logLines, logBusy, logMissing, logError, lineLimit, setLineLimit, autoRefresh, setAutoRefresh, loadLogs };
}
