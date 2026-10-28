import { useEffect, useRef, useState } from "react";
import { useMutation } from "@tanstack/react-query";
import type { ApiClient, ServerDeleteResult, ServerProvenance } from "../../model";
import { apiErrorMessage } from "../../api";
import { InlineNotice } from "../../components/inline-notice";
import { RemoveServerPanel } from "./remove-server-panel";

/** Destructive confirmation belongs to one mounted service, with opt-in storage purge. */
export function useServiceRemoval(api: ApiClient, serviceId: string, onRemoved: (id: string) => Promise<void>, onError?: (message?: string) => void) {
  const [provenance, setProvenance] = useState<ServerProvenance>();
  const [armed, setArmed] = useState(false);
  const [checking, setChecking] = useState(false);
  const [purgeStorage, setPurgeStorage] = useState(false);
  const [error, setError] = useState<string>();
  const request = useRef<AbortController | undefined>(undefined);
  const load = async (arm: boolean) => {
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    if (arm) { setChecking(true); setError(undefined); setPurgeStorage(false); }
    try {
      const next = await api<ServerProvenance>(`/api/servers/${encodeURIComponent(serviceId)}/origin`, { signal: controller.signal });
      if (!controller.signal.aborted) { setProvenance(next); if (arm) setArmed(true); }
    } catch (reason) { if (arm && !controller.signal.aborted) setError(apiErrorMessage(reason)); }
    finally { if (!controller.signal.aborted) setChecking(false); }
  };
  useEffect(() => { void load(false); return () => request.current?.abort(); }, [api, serviceId]);
  const remove = useMutation({
    mutationKey: ["service-operation", serviceId],
    mutationFn: async () => {
      const result = await api<ServerDeleteResult>(`/api/servers/${encodeURIComponent(serviceId)}${purgeStorage ? "?purgeStorage=true" : ""}`, { method: "DELETE" });
      if (result.error) onError?.(`服务注册与部署记录已清除，但运行实例清理失败：${result.error}`);
      await onRemoved(serviceId);
      return result;
    },
  });
  return { provenance, armed, checking, purgeStorage, setPurgeStorage, removing: remove.isPending, error,
    request: () => void load(true),
    cancel: () => { setArmed(false); setPurgeStorage(false); setError(undefined); },
    confirm: async () => {
      if (!armed || remove.isPending) return;
      setError(undefined);
      try {
        const result = await remove.mutateAsync();
        if (result.error) setError(`服务注册与部署记录已清除，但运行实例清理失败：${result.error}`);
      } catch (reason) { setError(apiErrorMessage(reason)); }
      finally { setArmed(false); setPurgeStorage(false); }
    },
  };
}

export function ServiceRemoval({ api, serviceId, onRemoved, guidance, onError }: {
  api: ApiClient; serviceId: string; onRemoved: (id: string) => Promise<void>;
  guidance?: { title: string; detail: string };
  onError?: (message?: string) => void;
}) {
  const removal = useServiceRemoval(api, serviceId, onRemoved, onError);
  return <>
    {removal.error && <InlineNotice tone="danger">{removal.error}</InlineNotice>}
    <RemoveServerPanel provenance={removal.provenance} armed={removal.armed} removing={removal.removing}
      checking={removal.checking} purgeStorage={removal.purgeStorage} onPurgeStorageChange={removal.setPurgeStorage}
      onRequest={removal.request} onConfirm={() => void removal.confirm()} onCancel={removal.cancel} guidance={guidance} />
  </>;
}
