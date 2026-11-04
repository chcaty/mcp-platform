import { useEffect, useRef, useState } from "react";
import type { BuildJob } from "../../../model";
import { appendLogWindow, readLogPages, type ByteLogCursor, type LogSlice } from "../log-tailing";

export type BuildLogReader = (jobId: string, offset: number, cursor?: ByteLogCursor, signal?: AbortSignal) => Promise<LogSlice>;
const TERMINAL_BUILD_PHASES: ReadonlySet<string> = new Set(["done", "failed", "canceled"]);
const LOG_POLL_MS = 1_200;

/** Owns selection, bounded byte-cursor tailing and the final drain after completion. */
export function useBuildLog(jobs: BuildJob[], readLog: BuildLogReader) {
  // One dialog for the whole list: the log lives in a fixed-size popup, so an
  // opened log never pushes the record cards around.
  const [logJob, setLogJob] = useState<BuildJob>();
  const [logLines, setLogLines] = useState<string[]>([]);
  const [logBusy, setLogBusy] = useState(false);
  const [logError, setLogError] = useState<string>();
  const offsetRef = useRef(0);
  const cursorRef = useRef<ByteLogCursor | undefined>(undefined);
  // Latest reader, so the polling effect below does not restart whenever the
  // parent re-creates its callback.
  const readLogRef = useRef(readLog);
  readLogRef.current = readLog;

  // Follow the record the popup is showing from the list the page keeps
  // refreshing, so the phase pill and footer keep up with the run.
  const liveJob = (logJob && jobs.find((job) => job.id === logJob.id)) ?? logJob;
  const running = Boolean(liveJob && !TERMINAL_BUILD_PHASES.has(liveJob.phase));

  const openLog = (job: BuildJob) => {
    offsetRef.current = 0;
    cursorRef.current = undefined;
    setLogJob(job);
    setLogLines([]);
    setLogBusy(true);
    setLogError(undefined);
  };

  /**
   * Tail the log while the record runs, then read once more after it settles.
   *
   * This used to be a single read at open time, so a build watched from the
   * start showed “暂无日志输出。” forever: the pane never picked up the output
   * the build was already writing.
   */
  useEffect(() => {
    if (!logJob) return;
    const jobId = logJob.id;
    let cancelled = false;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;

    const read = async (): Promise<boolean> => {
      try {
        const progress = await readLogPages(offsetRef.current, (offset, cursor) => readLogRef.current(jobId, offset, cursor, controller.signal), (slice, cursor) => {
          offsetRef.current = cursor.offset;
          cursorRef.current = cursor.cursor;
          setLogLines((previous) => appendLogWindow(cursor.replaced ? [] : previous, slice.lines, slice.continued, slice.trimPreviousCR));
          setLogError(undefined);
        }, () => cancelled, { cursor: cursorRef.current });
        return progress.complete;
      } catch (reason) {
        if (cancelled) return true;
        setLogError(reason instanceof Error ? reason.message : String(reason));
        return false;
      } finally {
        if (!cancelled) setLogBusy(false);
      }
    };

    const tick = async (): Promise<void> => {
      const complete = await read();
      if (cancelled || (!running && complete)) return;
      timer = setTimeout(() => void tick(), LOG_POLL_MS);
    };

    void tick();
    return () => {
      cancelled = true;
      controller.abort();
      if (timer) clearTimeout(timer);
    };
  }, [logJob, running]);

  return { liveJob, running, logLines, logBusy, logError, openLog, closeLog: () => setLogJob(undefined) };
}
