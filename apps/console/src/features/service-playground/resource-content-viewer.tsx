import type { ReadResourceResult } from "@modelcontextprotocol/client";
import { Tab, TabGroup, TabList, TabPanel, TabPanels } from "@headlessui/react";
import { Code2, Download, Eye, File, FileAudio, FileJson, FileText, FileVideo, Image as ImageIcon } from "lucide-react";

type ResourceContent = ReadResourceResult["contents"][number];

function contentText(content: ResourceContent): string | undefined {
  return "text" in content ? content.text : undefined;
}

function contentBlob(content: ResourceContent): string | undefined {
  return "blob" in content ? content.blob : undefined;
}

function baseMimeType(mimeType: string): string {
  return mimeType.split(";", 1)[0]!.trim().toLowerCase();
}

function dataSource(content: ResourceContent, mimeType: string): string | undefined {
  const blob = contentBlob(content);
  if (blob) return `data:${mimeType};base64,${blob}`;
  const text = contentText(content);
  if (text !== undefined && baseMimeType(mimeType) === "image/svg+xml") return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(text)}`;
  return undefined;
}

function downloadName(uri: string, mimeType: string): string {
  try {
    const name = decodeURIComponent(new URL(uri).pathname.split("/").pop() || "resource");
    if (name.includes(".")) return name;
    const extension = baseMimeType(mimeType).split("/")[1]?.replace(/^x-/, "");
    return extension ? `${name}.${extension}` : name;
  } catch { return "resource"; }
}

function SourceView({ text }: { text: string }) {
  return <pre className="m-0 max-h-[560px] min-h-64 overflow-auto whitespace-pre-wrap break-words bg-surface-subtle p-4 font-mono text-xs leading-5 text-ink [tab-size:2]"><code translate="no">{text}</code></pre>;
}

function JsonPreview({ text }: { text: string }) {
  let formatted = text;
  let invalid = false;
  try { formatted = JSON.stringify(JSON.parse(text), null, 2); } catch { invalid = true; }
  return <div>{invalid && <div className="border-b border-warning-border bg-warning-soft px-4 py-2 text-xs text-warning">内容声明为 JSON，但解析失败，已按原文显示。</div>}<SourceView text={formatted} /></div>;
}

function HtmlPreview({ html, title }: { html: string; title: string }) {
  return <div className="bg-white"><iframe className="block h-[520px] w-full border-0 bg-white" sandbox="" srcDoc={html} title={`${title} 安全预览`} /></div>;
}

function TextPreview({ text, mimeType, title }: { text: string; mimeType: string; title: string }) {
  const type = baseMimeType(mimeType);
  const hasVisualPreview = type === "text/html" || type === "application/xhtml+xml" || type === "image/svg+xml" || type === "application/json" || type.endsWith("+json");
  const preview = type === "text/html" || type === "application/xhtml+xml"
    ? <HtmlPreview html={text} title={title} />
    : type === "image/svg+xml"
      ? <div className="grid min-h-64 place-items-center bg-surface-subtle p-4"><img className="max-h-[560px] max-w-full rounded-ui object-contain shadow-sm" src={`data:image/svg+xml;charset=utf-8,${encodeURIComponent(text)}`} alt={title} /></div>
    : type === "application/json" || type.endsWith("+json") ? <JsonPreview text={text} /> : <SourceView text={text} />;
  if (!hasVisualPreview) return preview;
  return <TabGroup>
    <TabList className="flex items-center gap-1 border-b border-border bg-surface px-3 py-2" aria-label="资源查看方式">
      <Tab className="inline-flex min-h-8 items-center gap-1.5 rounded-ui border-0 bg-transparent px-3 text-xs font-medium text-copy outline-none hover:bg-surface-muted hover:text-ink data-selected:bg-surface-muted data-selected:text-ink"><Eye size={14} />预览</Tab>
      <Tab className="inline-flex min-h-8 items-center gap-1.5 rounded-ui border-0 bg-transparent px-3 text-xs font-medium text-copy outline-none hover:bg-surface-muted hover:text-ink data-selected:bg-surface-muted data-selected:text-ink"><Code2 size={14} />源码</Tab>
    </TabList>
    <TabPanels><TabPanel className="outline-none">{preview}</TabPanel><TabPanel className="outline-none"><SourceView text={text} /></TabPanel></TabPanels>
  </TabGroup>;
}

function BinaryPreview({ content, mimeType }: { content: ResourceContent; mimeType: string }) {
  const type = baseMimeType(mimeType);
  const source = dataSource(content, mimeType);
  if (!source) return <div className="flex min-h-52 flex-col items-center justify-center gap-2 p-6 text-center text-sm text-copy"><File size={20} /><span>该二进制资源无法生成预览</span></div>;
  if (type.startsWith("image/")) return <div className="grid min-h-64 place-items-center bg-surface-subtle p-4"><img className="max-h-[560px] max-w-full rounded-ui object-contain shadow-sm" src={source} alt={content.uri} /></div>;
  if (type.startsWith("audio/")) return <div className="flex min-h-48 items-center justify-center bg-surface-subtle p-6"><audio className="w-full max-w-2xl" controls preload="metadata" src={source}>浏览器不支持该音频格式。</audio></div>;
  if (type.startsWith("video/")) return <div className="grid min-h-64 place-items-center bg-black p-4"><video className="max-h-[560px] max-w-full" controls preload="metadata" src={source}>浏览器不支持该视频格式。</video></div>;
  if (type === "application/pdf") return <object className="block h-[560px] w-full bg-surface-subtle" data={source} type="application/pdf"><div className="grid h-full place-items-center p-8 text-sm text-copy">浏览器无法内嵌该 PDF，请下载后查看。</div></object>;
  return <div className="flex min-h-52 flex-col items-center justify-center gap-3 bg-surface-subtle p-6 text-center text-sm text-copy"><File size={22} /><span>该文件类型暂不支持内嵌预览</span><a className="secondary-button" download={downloadName(content.uri, mimeType)} href={source}><Download size={15} />下载资源</a></div>;
}

function ResourceTypeIcon({ mimeType }: { mimeType: string }) {
  const type = baseMimeType(mimeType);
  if (type.startsWith("image/")) return <ImageIcon size={15} />;
  if (type.startsWith("audio/")) return <FileAudio size={15} />;
  if (type.startsWith("video/")) return <FileVideo size={15} />;
  if (type === "application/json" || type.endsWith("+json")) return <FileJson size={15} />;
  return <FileText size={15} />;
}

export function ResourceContentViewer({ result }: { result?: ReadResourceResult }) {
  if (!result) return <div className="grid min-h-80 place-items-center rounded-ui border border-dashed border-border bg-surface-subtle p-8 text-center text-copy"><div><FileJson className="mx-auto mb-3 text-muted" size={22} /><strong className="text-sm font-medium text-ink">等待读取资源</strong></div></div>;
  return <div className="space-y-3">{result.contents.map((content, index) => {
    const mimeType = content.mimeType ?? "application/octet-stream";
    const text = contentText(content);
    return <article className="overflow-hidden rounded-ui border border-border bg-surface" key={`${content.uri}-${index}`}>
      <header className="flex min-h-10 items-center gap-2 border-b border-border bg-surface px-3 py-2 text-xs"><span className="text-muted"><ResourceTypeIcon mimeType={mimeType} /></span><span className="min-w-0 flex-1 truncate font-mono text-copy" title={content.uri}>{content.uri}</span><span className="flex-none rounded-full bg-surface-muted px-2 py-1 font-mono text-[11px] text-muted">{mimeType}</span></header>
      {text !== undefined ? <TextPreview text={text} mimeType={mimeType} title={content.uri} /> : <BinaryPreview content={content} mimeType={mimeType} />}
    </article>;
  })}</div>;
}
