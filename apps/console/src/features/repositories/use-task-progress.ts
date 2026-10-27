import { useEffect, useRef, useState } from "react";
import { ApiError, apiErrorMessage } from "../../api";
import type { ApiClient, BuildJob, Deployment, Pipeline } from "../../model";
import { buildActions, deploymentActions, pipelineActions } from "./actions";
import { type DeploymentWatch, isAcceptedDeploymentVersion } from "./deployment-watch";
import { appendLogWindow, logQuery, readLogPages, type ByteLogCursor, type LogSlice } from "./log-tailing";
import { PHASE_LABELS, PIPELINE_LABELS, STATE_LABELS } from "./repository-status";

export type WatchTask = { kind: "build" | "pipeline"; id: string; title: string } | DeploymentWatch;
type DeploymentOutcome = { operationId: string } & ({ result: Deployment } | { error: unknown });
interface LogSource { kind: "build" | "deploy"; id: string }
interface TaskStatus {
  phase: string;
  statusText: string;
  phaseState: "ok" | "bad" | "run" | "canceled";
  retryAllowed: boolean;
  cancelAllowed: boolean;
}
const initialStatus: TaskStatus = { phase: "queued", statusText: "排队中…", phaseState: "run", retryAllowed: false, cancelAllowed: false };
const terminalJobs: ReadonlySet<string> = new Set(["done", "failed", "canceled"]);
const terminalDeployments: ReadonlySet<string> = new Set(["healthy", "error", "stopped"]);

function jobStatus(job: BuildJob | Pipeline, kind: "build" | "pipeline"): TaskStatus {
  const actions = kind === "build" ? buildActions(job as BuildJob) : pipelineActions(job as Pipeline);
  return {
    phase: job.phase,
    statusText: (kind === "build" ? PHASE_LABELS : PIPELINE_LABELS)[job.phase] ?? job.phase,
    phaseState: job.phase === "done" ? "ok" : job.phase === "canceled" ? "canceled" : job.phase === "failed" ? "bad" : "run",
    retryAllowed: actions.retry.allowed,
    cancelAllowed: actions.cancel?.allowed === true,
  };
}

function pipelineLogSource(pipeline: Pipeline): LogSource | undefined {
  // A queued pipeline already has its durable child id, but no child exists yet.
  if (pipeline.phase === "queued") return undefined;
  if (pipeline.stage === "build") return pipeline.buildId ? { kind: "build", id: pipeline.buildId } : undefined;
  if (pipeline.stage === "deploy" || pipeline.stage === "publish") return { kind: "deploy", id: pipeline.deployId ?? pipeline.mcpId };
  if (pipeline.phase === "failing") return pipeline.buildId ? { kind: "build", id: pipeline.buildId } : undefined;
  if (pipeline.phase === "building" || pipeline.phase === "canceling" || pipeline.phase === "canceled") {
    if (pipeline.tag) return undefined;
    return pipeline.buildId ? { kind: "build", id: pipeline.buildId } : undefined;
  }
  if (pipeline.phase === "deploying" || pipeline.phase === "done" || pipeline.deploymentId || pipeline.tag) {
    return { kind: "deploy", id: pipeline.deployId ?? pipeline.mcpId };
  }
  return pipeline.buildId ? { kind: "build", id: pipeline.buildId } : undefined;
}

/** Own task polling, bounded log tailing and explicit cancellation separately
 * from the dialog layout. Closing a view only aborts its reads. */
export function useTaskProgress(api: ApiClient, task: WatchTask) {
  const [status, setStatus] = useState(initialStatus);
  const [lines, setLines] = useState<string[]>([]);
  const [errorText, setErrorText] = useState<string>();
  const [actionError, setActionError] = useState<string>();
  const [cancelingRequest, setCancelingRequest] = useState(false);
  const [refresh, setRefresh] = useState(0);
  const epoch = useRef(0);
  const mutation = useRef(0);
  const cancelBusy = useRef(false);
  const offset = useRef(0);
  const cursor = useRef<ByteLogCursor | undefined>(undefined);
  const sourceKey = useRef("");
  const [deploymentOutcome, setDeploymentOutcome] = useState<DeploymentOutcome>();
  const operation = task.kind === "deploy" ? task.operation : undefined;
  const outcome = deploymentOutcome?.operationId === operation?.id ? deploymentOutcome : undefined;

  useEffect(() => {
    if (!operation) return;
    let active = true;
    void operation.completion.then(
      (result) => { if (active) setDeploymentOutcome({ operationId: operation.id, result }); },
      (error: unknown) => { if (active) setDeploymentOutcome({ operationId: operation.id, error }); },
    );
    return () => { active = false; };
  }, [operation]);

  useEffect(() => {
    epoch.current += 1;
    sourceKey.current = ""; offset.current = 0; cursor.current = undefined;
    cancelBusy.current = false;
    setLines([]); setStatus(initialStatus); setErrorText(undefined); setActionError(undefined); setCancelingRequest(false);
    return () => { epoch.current += 1; };
  }, [task.kind, task.id, operation?.id, api]);

  useEffect(() => {
    let canceled = false;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;
    let acceptedObserved = false;
    const schedule = () => { if (!canceled) timer = setTimeout(() => void tick(), 1_200); };
    const appendSource = async (source: LogSource): Promise<boolean> => {
      const key = `${source.kind}:${source.id}`;
      if (sourceKey.current !== key) {
        sourceKey.current = key; offset.current = 0; cursor.current = undefined; setLines([]);
      }
      const prefix = source.kind === "build" ? "builds" : "deployments";
      const progress = await readLogPages(offset.current, (position, byteCursor) =>
        api<LogSlice>(`/api/${prefix}/${encodeURIComponent(source.id)}/log?${logQuery(position, byteCursor)}`, { signal: controller.signal }),
      (slice, next) => {
        offset.current = next.offset; cursor.current = next.cursor;
        setLines((previous) => appendLogWindow(next.replaced ? [] : previous, slice.lines, slice.continued, slice.trimPreviousCR));
      }, () => canceled, { cursor: cursor.current });
      return progress.complete;
    };
    const tick = async (): Promise<void> => {
      if (canceled) return;
      const version = mutation.current;
      let terminal = false;
      let logsComplete = true;
      try {
        if (task.kind === "build" || task.kind === "pipeline") {
          const prefix = task.kind === "build" ? "builds" : "pipelines";
          const job = await api<BuildJob | Pipeline>(`/api/${prefix}/${encodeURIComponent(task.id)}`, { signal: controller.signal });
          if (canceled) return;
          if (version !== mutation.current) { schedule(); return; }
          setStatus(jobStatus(job, task.kind)); setErrorText(job.error);
          terminal = terminalJobs.has(job.phase);
          const source = task.kind === "build" ? { kind: "build" as const, id: job.id } : pipelineLogSource(job as Pipeline);
          if (source) {
            try { logsComplete = await appendSource(source); }
            catch (reason) {
              // Cancellation/failure may precede the child build's creation.
              if (!(task.kind === "pipeline" && source.kind === "build" && reason instanceof ApiError && reason.status === 404)) throw reason;
            }
          }
        } else {
          if (outcome && "error" in outcome) {
            setStatus({ ...initialStatus, phase: "error", statusText: "请求失败", phaseState: "bad" });
            setErrorText(apiErrorMessage(outcome.error)); return;
          }
          const accepted = outcome && "result" in outcome ? outcome.result : undefined;
          let deployment: Deployment | undefined;
          if (accepted && (!acceptedObserved || terminalDeployments.has(accepted.state))) {
            deployment = accepted; acceptedObserved = true;
          } else {
            try { deployment = await api<Deployment>(`/api/deployments/${encodeURIComponent(task.id)}`, { signal: controller.signal }); }
            catch (reason) { if (!(reason instanceof ApiError && reason.status === 404 && !accepted)) throw reason; }
          }
          if (canceled) return;
          if (accepted && deployment && !isAcceptedDeploymentVersion(deployment, accepted)) deployment = undefined;
          const current = deployment && (accepted || !terminalDeployments.has(deployment.state));
          if (current && deployment) {
            terminal = Boolean(accepted && terminalDeployments.has(deployment.state));
            setStatus({
              phase: deployment.state, statusText: STATE_LABELS[deployment.state] ?? deployment.state,
              phaseState: terminal ? deployment.state === "healthy" ? "ok" : "bad" : "run",
              retryAllowed: deploymentActions(deployment).retry.allowed, cancelAllowed: false,
            });
            setErrorText(deployment.error);
            logsComplete = await appendSource({ kind: "deploy", id: deployment.id });
          } else {
            setStatus({ ...initialStatus, statusText: accepted ? "等待本次部署状态…" : "部署请求处理中…" });
            setErrorText(undefined);
          }
        }
      } catch (reason) {
        if (canceled) return;
        setErrorText(apiErrorMessage(reason)); logsComplete = false;
        if (reason instanceof ApiError && [401, 403].includes(reason.status)) { setStatus((old) => ({ ...old, cancelAllowed: false, retryAllowed: false })); return; }
      }
      if (!canceled && (version !== mutation.current || !terminal || !logsComplete)) schedule();
    };
    void tick();
    return () => { canceled = true; controller.abort(); if (timer) clearTimeout(timer); };
  }, [task.kind, task.id, operation?.id, outcome, api, refresh]);

  const cancelTask = async () => {
    if (task.kind === "deploy" || !status.cancelAllowed || cancelBusy.current) return;
    const currentEpoch = epoch.current;
    cancelBusy.current = true; mutation.current += 1;
    setCancelingRequest(true); setActionError(undefined);
    try {
      const prefix = task.kind === "build" ? "builds" : "pipelines";
      // The explicit command survives closing the dialog; only its UI result
      // is discarded on task/account changes or unmount.
      const result = await api<BuildJob | Pipeline>(`/api/${prefix}/${encodeURIComponent(task.id)}/cancel`, { method: "POST" });
      if (epoch.current === currentEpoch) { setStatus(jobStatus(result, task.kind)); setErrorText(result.error); }
    } catch (reason) {
      if (epoch.current === currentEpoch) setActionError(apiErrorMessage(reason));
    } finally {
      if (epoch.current === currentEpoch) {
        cancelBusy.current = false; setCancelingRequest(false); setRefresh((previous) => previous + 1);
      }
    }
  };
  return { ...status, lines, errorText: actionError ?? errorText, cancelingRequest, cancelTask };
}
