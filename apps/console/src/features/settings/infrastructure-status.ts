import { useCallback, useEffect, useRef, useState } from "react";
import type { ApiClient } from "../../api";
import type { InfraStatus } from "../../model";
import { retainUnchangedValue } from "../../lib/polling-state";

/** Polls platform health only while the settings page can display it. */
export function useInfrastructureStatus(api: ApiClient, enabled: boolean) {
  const [infra, setInfra] = useState<InfraStatus>();
  const [infraBusy, setInfraBusy] = useState(false);
  const [infraError, setInfraError] = useState<string>();
  const inFlight = useRef(false);

  const loadInfra = useCallback(async (manual = false) => {
    if (inFlight.current) return;
    inFlight.current = true;
    if (manual) setInfraBusy(true);
    try {
      const result = await api<InfraStatus>("/api/settings/infra-status");
      setInfra((previous) => retainUnchangedValue(previous, result));
      setInfraError(undefined);
    } catch (reason) {
      setInfraError(reason instanceof Error ? reason.message : String(reason));
    } finally {
      inFlight.current = false;
      if (manual) setInfraBusy(false);
    }
  }, [api]);

  useEffect(() => {
    if (!enabled) return;
    void loadInfra();
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") void loadInfra();
    }, 5_000);
    return () => window.clearInterval(timer);
  }, [enabled, loadInfra]);

  return { infra, infraBusy, infraError, loadInfra };
}
