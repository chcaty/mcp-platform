import { useEffect, useMemo, useRef, useState } from "react";
import type { GetPromptResult } from "@modelcontextprotocol/client";
import type { ApiClient, Prompt } from "../../model";
import { apiErrorMessage } from "../../api";
import { InlineNotice } from "../../components/inline-notice";
import { createSelectionRequests } from "../../lib/selection-requests";
import { PromptsPanel } from "../service-playground/prompts-panel";

/** Owns Prompt drafts, request lifetime and errors, like the tool/resource workbenches. */
export function PromptWorkbench({ serverId, prompts, api, busy }: { serverId: string; prompts: Prompt[]; api: ApiClient; busy: boolean }) {
  const [name, setName] = useState(prompts[0]?.name);
  const [values, setValues] = useState<Record<string, string>>({});
  const [result, setResult] = useState<GetPromptResult>();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string>();
  const requests = useMemo(createSelectionRequests, []);
  const controller = useRef<AbortController | undefined>(undefined);
  const selected = prompts.find((prompt) => prompt.name === name) ?? prompts[0];
  const selection = JSON.stringify([serverId, selected?.name, selected?.arguments]);
  requests.select(selection);
  useEffect(() => {
    setValues({}); setResult(undefined); setPending(false); setError(undefined);
    return () => { controller.current?.abort(); requests.invalidate(); };
  }, [selection, requests]);

  const generate = async () => {
    if (!selected || busy || pending) return;
    const current = requests.begin();
    controller.current?.abort();
    const operation = new AbortController();
    controller.current = operation;
    setPending(true); setError(undefined);
    try {
      const value = await api<GetPromptResult>(`/api/playground/${encodeURIComponent(serverId)}/prompts/${encodeURIComponent(selected.name)}/get`, {
        method: "POST", body: JSON.stringify({ arguments: values }), signal: operation.signal,
      });
      if (current()) setResult(value);
    } catch (reason) { if (current() && !operation.signal.aborted) setError(apiErrorMessage(reason)); }
    finally { if (current()) setPending(false); }
  };

  return <div className="flex flex-col gap-3">
    {error && <InlineNotice tone="danger" onDismiss={() => setError(undefined)}>{error}</InlineNotice>}
    <PromptsPanel prompts={prompts} selectedPrompt={selected} values={values} result={result} busy={busy || pending} generating={pending}
      onSelectPrompt={setName} onValueChange={(name, value) => setValues((current) => ({ ...current, [name]: value }))}
      onGenerate={() => void generate()} />
  </div>;
}
