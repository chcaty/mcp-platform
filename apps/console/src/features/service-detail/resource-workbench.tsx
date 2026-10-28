import { useEffect, useMemo, useRef, useState } from "react";
import type { ReadResourceResult } from "@modelcontextprotocol/client";
import type { ApiClient, ServerSnapshot } from "../../model";
import { apiErrorMessage } from "../../api";
import { InlineNotice } from "../../components/inline-notice";
import { createSelectionRequests } from "../../lib/selection-requests";
import { ResourcePlaygroundPanel } from "../service-playground/resource-panel";

export function ResourceWorkbench({ server, api, identityKey, busy }: {
  server: ServerSnapshot; api: ApiClient; identityKey: string; busy: boolean;
}) {
  const [uri, setUri] = useState<string>();
  const [result, setResult] = useState<ReadResourceResult>();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string>();
  const controller = useRef<AbortController | undefined>(undefined);
  const requests = useMemo(createSelectionRequests, []);
  const selected = server.resources.find((resource) => resource.uri === uri) ?? server.resources[0];
  const selection = JSON.stringify([server.id, selected?.uri, identityKey]);
  requests.select(selection);
  useEffect(() => {
    setResult(undefined); setPending(false); setError(undefined);
    return () => { controller.current?.abort(); requests.invalidate(); };
  }, [selection, requests]);
  const read = async () => {
    if (!selected || busy || pending) return;
    const current = requests.begin();
    controller.current?.abort();
    const operation = new AbortController();
    controller.current = operation;
    setPending(true); setError(undefined);
    try {
      const value = await api<ReadResourceResult>(`/api/playground/${encodeURIComponent(server.id)}/resources/read`, {
        method: "POST", body: JSON.stringify({ uri: selected.uri }), signal: operation.signal,
      });
      if (current()) setResult(value);
    } catch (reason) { if (current() && !operation.signal.aborted) setError(apiErrorMessage(reason)); }
    finally { if (current()) setPending(false); }
  };
  return <div className="flex flex-col gap-3">
    {error && <InlineNotice tone="danger" onDismiss={() => setError(undefined)}>{error}</InlineNotice>}
    <ResourcePlaygroundPanel resources={server.resources} selectedResource={selected}
      onSelectResource={(resource) => setUri(resource.uri)} onReadResource={() => void read()}
      result={result} busy={busy || pending} resourceBusy={pending} />
  </div>;
}
