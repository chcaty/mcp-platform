import { useCallback, useEffect, useRef, useState } from "react";
import type { ApiClient } from "../../api";
import type { InfraStatus } from "../../model";
import { retainUnchangedValue } from "../../lib/polling-state";

/** Polls platform health only while the settings page can display it. */
export function useInfrastructureStatus(api: ApiClient, enabled: boolean) {
  const [infra, setInfra] = useState<InfraStatus>();
  const [infraBusy, setInfraBusy] = useState(false);
  const [infraError, setInfraError] = useState<string>();
  const inFlight = useRef<AbortController>(undefined);

  const loadInfra = useCallback(async (manual = false) => {
    if (!enabled || inFlight.current) return;
    const controller = new AbortController();
    inFlight.current = controller;
    if (manual) setInfraBusy(true);
    try {
      const result = await api<InfraStatus>("/api/settings/infra-status", { signal: controller.signal });
      if (controller.signal.aborted) return;
      setInfra((previous) => retainUnchangedValue(previous, result));
      setInfraError(undefined);
    } catch (reason) {
      if (!controller.signal.aborted) setInfraError(reason instanceof Error ? reason.message : String(reason));
    } finally {
      if (inFlight.current === controller) {
        inFlight.current = undefined;
        if (manual) setInfraBusy(false);
      }
    }
  }, [api, enabled]);

  useEffect(() => {
    setInfra(undefined); setInfraError(undefined); setInfraBusy(false);
    if (!enabled) return;
    void loadInfra();
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") void loadInfra();
    }, 5_000);
    return () => {
      window.clearInterval(timer);
      inFlight.current?.abort();
      inFlight.current = undefined;
    };
  }, [enabled, loadInfra]);

  return { infra, infraBusy, infraError, loadInfra };
}
