import type { ReadResourceResult } from "@modelcontextprotocol/client";
import { ExternalLink, FileCode2 } from "lucide-react";
import { SelectBox } from "../../components/common";
import { EmptyState } from "../../components/empty-state";
import { ResourceContentViewer } from "./resource-content-viewer";
import type { Resource } from "../../model";
import { Button } from "../../components/button";

type ResourcePlaygroundPanelProps = {
  resources: Resource[];
  selectedResource?: Resource;
  onSelectResource: (resource: Resource) => void;
  onReadResource: () => void;
  result?: ReadResourceResult;
  busy: boolean;
  resourceBusy: boolean;
};

export function ResourcePlaygroundPanel({
  resources, selectedResource, onSelectResource, onReadResource,
  result, busy, resourceBusy,
}: ResourcePlaygroundPanelProps) {
  if (!resources.length) {
    return <EmptyState icon={FileCode2} title="没有资源" text="该服务没有公开 Resource。" />;
  }

  return <div className="grid min-h-0 grid-cols-[minmax(280px,0.75fr)_minmax(0,1.25fr)] items-start gap-4 max-lg:grid-cols-1">
    <section className="rounded-card border border-border bg-surface p-6 shadow-card max-sm:p-4">
      <div className="flex items-start justify-between gap-4 max-sm:flex-col">
        <div><span className="section-kicker">资源</span><h2 className="text-base font-semibold">读取资源</h2></div>
        <SelectBox value={selectedResource} options={resources} onChange={onSelectResource} placeholder="选择资源" />
      </div>
      <div className="mt-4 overflow-x-auto rounded-ui bg-surface-subtle px-3 py-2 font-mono text-xs leading-[18px] text-copy">{selectedResource?.uri}</div>
      <p className="mt-3 text-[13px] leading-5 text-copy">{selectedResource?.description ?? "该资源没有提供说明。"}</p>
      <div className="mt-2 text-xs text-muted">{selectedResource?.mimeType ?? "内容类型将在读取后识别"}</div>
      <Button variant="primary" className="mt-5" onClick={onReadResource} disabled={busy}><ExternalLink size={16} />{resourceBusy ? "读取中…" : "读取资源"}</Button>
    </section>
    <section className="min-h-[430px] rounded-card border border-border bg-surface p-6 shadow-card max-sm:p-4">
      <span className="section-kicker">内容</span>
      <h2 className="mb-4 text-base font-semibold">资源预览</h2>
      <ResourceContentViewer result={result} />
    </section>
  </div>;
}
