import { Tab, TabGroup, TabList, TabPanel, TabPanels } from "@headlessui/react";
import { Braces, Check, CircleCheck, CircleX, Copy, FileJson, MessageSquare } from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { Button } from "../../components/button";

type ResultContent = {
  type?: string;
  text?: string;
  [key: string]: unknown;
};

type ToolCallResult = {
  content?: ResultContent[];
  structuredContent?: unknown;
  isError?: boolean;
  [key: string]: unknown;
};

function parseResult(source: string): ToolCallResult | undefined {
  try {
    const value = JSON.parse(source) as unknown;
    return value && typeof value === "object" && !Array.isArray(value) ? value as ToolCallResult : undefined;
  } catch {
    return undefined;
  }
}

function JsonBlock({ value, label }: { value: unknown; label?: string }) {
  return <section className="overflow-hidden rounded-ui border border-border bg-surface">
    {label && <header className="flex items-center gap-2 border-b border-border-subtle bg-surface-subtle px-4 py-2.5 text-xs font-medium text-copy"><Braces aria-hidden="true" size={14} />{label}</header>}
    <pre className="m-0 max-h-[360px] overflow-auto whitespace-pre-wrap break-words px-4 py-3 font-mono text-xs leading-5 text-ink [tab-size:2]"><code translate="no">{JSON.stringify(value, null, 2)}</code></pre>
  </section>;
}

function StructuredContent({ value }: { value: unknown }) {
  if (!value || typeof value !== "object" || Array.isArray(value)) return <JsonBlock label="结构化数据" value={value} />;
  const entries = Object.entries(value as Record<string, unknown>);
  const simple = entries.length > 0 && entries.length <= 8 && entries.every(([, item]) => item === null || ["string", "number", "boolean"].includes(typeof item));
  if (!simple) return <JsonBlock label="结构化数据" value={value} />;
  return <section className="overflow-hidden rounded-ui border border-border bg-surface">
    <header className="flex items-center gap-2 border-b border-border-subtle bg-surface-subtle px-4 py-2.5 text-xs font-medium text-copy"><Braces aria-hidden="true" size={14} />结构化数据</header>
    <dl className="divide-y divide-border-subtle px-4">{entries.map(([key, item]) => <div className="grid min-w-0 grid-cols-[minmax(100px,0.3fr)_minmax(0,1fr)] gap-4 py-3" key={key}><dt className="truncate font-mono text-xs text-muted" translate="no">{key}</dt><dd className="m-0 break-words text-[13px] text-ink">{item === null ? <span className="font-mono text-muted">null</span> : String(item)}</dd></div>)}</dl>
  </section>;
}

export function ToolResultViewer({ result }: { result: string }) {
  const [copied, setCopied] = useState(false);
  const parsed = useMemo(() => parseResult(result), [result]);
  useEffect(() => setCopied(false), [result]);

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(result);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1_600);
    } catch {
      setCopied(false);
    }
  };

  if (!parsed) return <div className="grid min-h-56 place-items-center rounded-ui border border-dashed border-border bg-surface-subtle px-6 py-10 text-center">
    <div><span className="mx-auto mb-3 grid size-10 place-items-center rounded-full bg-surface-muted text-muted"><FileJson aria-hidden="true" size={18} /></span><strong className="block text-sm font-medium text-ink">等待工具响应</strong></div>
  </div>;

  const content = Array.isArray(parsed.content) ? parsed.content : [];
  const hasStructured = parsed.structuredContent !== undefined;
  const failed = parsed.isError === true;
  const formattedLength = new Intl.NumberFormat("zh-CN").format(result.length);

  return <TabGroup>
    <div className="overflow-hidden rounded-card border border-border bg-surface shadow-card">
      <header className="flex min-h-14 flex-wrap items-center gap-3 border-b border-border px-4 py-2.5 sm:px-5">
        <span className={`inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-xs font-medium ${failed ? "bg-danger-soft text-danger" : "bg-success-soft text-success"}`}>{failed ? <CircleX aria-hidden="true" size={14} /> : <CircleCheck aria-hidden="true" size={14} />}{failed ? "调用失败" : "调用成功"}</span>
        <div className="flex items-center gap-2 text-xs text-muted"><span>{content.length} 条内容</span><span aria-hidden="true">·</span><span>{hasStructured ? "含结构化数据" : "无结构化数据"}</span></div>
        <TabList className="ml-auto flex rounded-ui bg-surface-muted p-0.5">
          <Tab className="min-h-8 rounded-ui border-0 bg-transparent px-3 text-xs font-medium text-copy hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent/30 data-selected:bg-surface data-selected:text-ink data-selected:shadow-card">预览</Tab>
          <Tab className="min-h-8 rounded-ui border-0 bg-transparent px-3 text-xs font-medium text-copy hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent/30 data-selected:bg-surface data-selected:text-ink data-selected:shadow-card">原始 JSON</Tab>
        </TabList>
      </header>

      <TabPanels>
        <TabPanel className="space-y-3 bg-surface-subtle/40 p-4 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-accent/30 sm:p-5">
          {content.map((item, index) => item.type === "text" && typeof item.text === "string"
            ? <section className="overflow-hidden rounded-ui border border-border bg-surface" key={index}><header className="flex items-center gap-2 border-b border-border-subtle bg-surface-subtle px-4 py-2.5 text-xs font-medium text-copy"><MessageSquare aria-hidden="true" size={14} />文本响应</header><div className="whitespace-pre-wrap break-words px-4 py-3 text-sm leading-6 text-ink">{item.text}</div></section>
            : <JsonBlock key={index} label={item.type ? `${item.type} 内容` : `内容 ${index + 1}`} value={item} />)}
          {hasStructured && <StructuredContent value={parsed.structuredContent} />}
          {!content.length && !hasStructured && <JsonBlock value={parsed} />}
        </TabPanel>
        <TabPanel className="bg-surface-subtle/40 p-4 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-accent/30 sm:p-5">
          <div className="mb-2 flex min-h-8 items-center justify-between gap-3 text-xs text-muted"><span className="tabular-nums">{formattedLength} 字符</span><div className="flex items-center gap-2" aria-live="polite">{copied && <span className="text-success">已复制</span>}<Button className="h-8 px-3 text-xs" onClick={() => void copy()} aria-label="复制工具响应 JSON">{copied ? <Check aria-hidden="true" size={14} /> : <Copy aria-hidden="true" size={14} />}{copied ? "已复制" : "复制 JSON"}</Button></div></div>
          <pre className="m-0 max-h-[520px] min-h-52 overflow-auto whitespace-pre-wrap break-words rounded-ui border border-border bg-surface px-4 py-3 font-mono text-xs leading-5 text-ink [tab-size:2]"><code translate="no">{result}</code></pre>
        </TabPanel>
      </TabPanels>
    </div>
  </TabGroup>;
}
