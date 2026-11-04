import { useCallback, useEffect, useRef, useState } from "react";
import { copyText } from "./clipboard";
import { createSelectionRequests } from "./selection-requests";

type CopyState = "idle" | "copied" | "failed";

/** Scope identifies the displayed item, not a live log's changing contents. */
export function useCopyFeedback(scopeKey: string) {
  const requests = useRef(createSelectionRequests());
  requests.current.select(scopeKey);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const [feedback, setFeedback] = useState<{ state: CopyState; isCurrent: () => boolean }>();
  const clearTimer = useCallback(() => {
    if (timer.current !== undefined) clearTimeout(timer.current);
    timer.current = undefined;
  }, []);

  useEffect(() => () => {
    requests.current.invalidate();
    clearTimer();
  }, [scopeKey, clearTimer]);

  // An obsolete completion returns undefined so callers do not show a stale error.
  const copy = useCallback(async (text: string): Promise<boolean | undefined> => {
    const isCurrent = requests.current.begin();
    clearTimer();
    setFeedback(undefined);
    const success = await copyText(text);
    if (!isCurrent()) return undefined;
    setFeedback({ state: success ? "copied" : "failed", isCurrent });
    timer.current = setTimeout(() => {
      if (isCurrent()) setFeedback(undefined);
      timer.current = undefined;
    }, 1_600);
    return success;
  }, [clearTimer]);

  const state: CopyState = feedback?.isCurrent() ? feedback.state : "idle";
  return { state, copy };
}
