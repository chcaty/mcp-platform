import { useEffect, useMemo, useRef, useState } from "react";
import type { GetPromptResult } from "@modelcontextprotocol/client";
import { MessageSquareText, Play } from "lucide-react";
import type { ApiClient, Prompt } from "../../model";
import { SelectBox } from "../../components/common";
import { EmptyState } from "../../components/empty-state";
import { apiErrorMessage } from "../../api";
import { createSelectionRequests } from "../../lib/selection-requests";
import { Button } from "../../components/button";

export function PromptsPanel({ serverId, prompts, api, onError }: { serverId: string; prompts: Prompt[]; api: ApiClient; onError: (message?: string) => void }) {
  const [name, setName] = useState(prompts[0]?.name);
  const [values, setValues] = useState<Record<string, string>>({});
  const [result, setResult] = useState<GetPromptResult>();
  const [busy, setBusy] = useState(false);
  const requests = useMemo(createSelectionRequests, []);
  const controller = useRef<AbortController | undefined>(undefined);
  const selected = useMemo(() => prompts.find((prompt) => prompt.name === name) ?? prompts[0], [name, prompts]);
  const selection = JSON.stringify([serverId, selected?.name, selected?.arguments]);
  requests.select(selection);
  useEffect(() => {
    setValues({}); setResult(undefined); setBusy(false); onError(undefined);
    return () => { controller.current?.abort(); requests.invalidate(); };
  }, [selection, requests]);
  if (!prompts.length) return <EmptyState icon={MessageSquareText} title="没有提示词" text="该服务没有公开 Prompt。" />;

  const generate = async () => {
    if (!selected || busy) return;
    const current = requests.begin();
    controller.current?.abort();
    const operation = new AbortController();
    controller.current = operation;
    setBusy(true); onError(undefined);
    try {
      const value = await api<GetPromptResult>(`/api/playground/${encodeURIComponent(serverId)}/prompts/${encodeURIComponent(selected.name)}/get`, { method: "POST", body: JSON.stringify({ arguments: values }), signal: operation.signal });
      if (current()) setResult(value);
    } catch (reason) { if (current() && !operation.signal.aborted) onError(apiErrorMessage(reason)); }
    finally { if (current()) setBusy(false); }
  };

  return <div className="grid min-h-0 grid-cols-[minmax(280px,0.8fr)_minmax(0,1.2fr)] items-start gap-4 max-lg:grid-cols-1">
    <section className="rounded-card border border-border bg-surface p-6 shadow-card max-sm:p-4">
      <div className="flex items-start justify-between gap-4"><div><span className="section-kicker">提示词</span><h2 className="text-base font-semibold">生成消息</h2></div><SelectBox value={selected} options={prompts} onChange={(prompt) => setName(prompt.name)} placeholder="选择提示词" /></div>
      {selected?.description && <p className="mt-3 text-[13px] leading-5 text-copy">{selected.description}</p>}
      <div className="mt-5 space-y-4">{selected?.arguments?.map((argument) => <label className="flex flex-col gap-2 text-[13px] font-medium text-copy" key={argument.name}><span>{argument.name}{argument.required && <span className="ml-1 text-danger">*</span>}</span><input className="h-10 rounded-control border border-border bg-surface px-3 text-ink outline-none focus:border-border-strong focus:ring-2 focus:ring-accent/30" value={values[argument.name] ?? ""} onChange={(event) => setValues((current) => ({ ...current, [argument.name]: event.target.value }))} placeholder={argument.description} /></label>)}</div>
      <Button variant="primary" className="mt-5" onClick={() => void generate()} disabled={busy || selected?.arguments?.some((argument) => argument.required && !values[argument.name]?.trim())}><Play size={15} />{busy ? "生成中…" : "生成消息"}</Button>
    </section>
    <section className="min-h-[360px] rounded-card border border-border bg-surface p-6 shadow-card max-sm:p-4"><span className="section-kicker">结果</span><h2 className="text-base font-semibold">消息预览</h2>
      {!result ? <div className="grid min-h-64 place-items-center text-center text-[13px] text-muted">填写参数并生成后，这里会展示 Prompt 消息。</div> : <div className="mt-4 space-y-3">{result.description && <p className="text-[13px] text-copy">{result.description}</p>}{result.messages.map((message, index) => <article className="rounded-ui border border-border bg-surface-subtle p-4" key={index}><span className="mb-2 block text-xs font-medium uppercase text-muted">{message.role}</span><pre className="m-0 whitespace-pre-wrap break-words font-mono text-xs leading-5 text-ink">{message.content.type === "text" ? message.content.text : JSON.stringify(message.content, null, 2)}</pre></article>)}</div>}
    </section>
  </div>;
}
