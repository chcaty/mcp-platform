import { useMemo, useState, type ReactNode } from "react";
import { Tab, TabGroup, TabList } from "@headlessui/react";
import { Check, CircleAlert, Code2, Info, Search, SlidersHorizontal } from "lucide-react";
import type { DeclarationStatus, ToolDeclarationAudit, ToolDeclarationReport } from "./audit";
import { EmptyState } from "../../components/empty-state";
import { MetricStrip } from "../../components/metric-strip";
import { FormDialog } from "../../components/form-dialog";
import { SectionHeading } from "../../components/section-heading";
import { Button } from "../../components/button";

type Filter = "all" | DeclarationStatus;

const FILTERS: Array<{ id: Filter; label: string }> = [
  { id: "all", label: "全部" },
  { id: "error", label: "待修复" },
  { id: "warning", label: "待完善" },
  { id: "complete", label: "完整" },
];

const STATUS_LABEL = { error: "不合规", warning: "可完善", complete: "声明完整" } as const;
const STATUS_STYLE: Record<DeclarationStatus, string> = {
  error: "text-danger",
  warning: "text-copy",
  complete: "text-success",
};

function ToolAuditCard({ audit, onViewDeclaration }: { audit: ToolDeclarationAudit; onViewDeclaration: () => void }) {
  const { tool } = audit;
  const statusColor = STATUS_STYLE[audit.status];
  const displayName = tool.title || tool.annotations?.title || tool.name || "未命名工具";
  return <article className="panel min-w-0">
    <header className="flex min-w-0 items-center gap-3">
      <span aria-hidden="true" className={`grid size-6 shrink-0 place-items-center ${statusColor}`}>
        {audit.status === "complete" ? <Check size={16} /> : audit.status === "error" ? <CircleAlert size={16} /> : <Info size={16} />}
      </span>
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <h3 title={displayName} className="truncate text-sm font-semibold text-ink">{displayName}</h3>
        {displayName !== tool.name && <code className="truncate font-mono text-xs text-muted">{tool.name || "<empty>"}</code>}
      </div>
      <span className={`shrink-0 text-xs font-medium ${statusColor}`}>{STATUS_LABEL[audit.status]}</span>
    </header>

    <div className="mt-2 flex flex-wrap gap-x-4 gap-y-1 pl-9 text-xs text-muted" aria-label="声明概览">
      <span><b className="font-medium text-ink">{audit.parameterCount}</b> 参数</span>
      <span><b className="font-medium text-ink">{audit.requiredCount}</b> 必填</span>
      <span>{audit.hasOutputSchema ? "有输出 Schema" : "无输出 Schema"}</span>
      <span>{audit.hasAnnotations ? "有行为注解" : "无行为注解"}</span>
    </div>

    <div className="mt-3 flex flex-wrap items-start gap-x-4 gap-y-2 border-t border-border-subtle pt-3">
      {audit.issues.length > 0 && <details open={audit.errorCount > 0} className="min-w-0 flex-1 basis-48">
        <summary className="min-h-8 cursor-pointer py-1.5 text-xs text-copy marker:text-muted">
          {audit.errorCount > 0 && <span className="mr-3 font-medium text-danger">{audit.errorCount} 项待修复</span>}
          {audit.warningCount > 0 && <span>{audit.warningCount} 项完善建议</span>}
        </summary>
        <ul className="mt-2 space-y-3 pb-1">
          {audit.issues.map((entry, index) => <li key={`${entry.code}-${index}`} className="border-l border-border-subtle pl-3">
            <strong className={`text-[13px] font-medium ${entry.severity === "error" ? "text-danger" : "text-ink"}`}>{entry.severity === "error" && <span className="mr-1.5">需修复 ·</span>}{entry.title}</strong>
            <p className="mt-1 break-words text-xs leading-5 text-copy">{entry.detail}</p>
          </li>)}
        </ul>
      </details>}
      <Button type="button" size="sm" className="ml-auto flex-none" onClick={onViewDeclaration}><Code2 aria-hidden="true" size={14} />查看声明</Button>
    </div>
  </article>;
}

export function ToolDeclarationsView({ report, serviceCheck }: { report: ToolDeclarationReport; serviceCheck?: ReactNode }) {
  const [filter, setFilter] = useState<Filter>("all");
  const [query, setQuery] = useState("");
  const [selectedAudit, setSelectedAudit] = useState<ToolDeclarationAudit>();
  const selectedFilterIndex = Math.max(0, FILTERS.findIndex((entry) => entry.id === filter));
  const filtered = useMemo(() => {
    const keyword = query.trim().toLowerCase();
    return report.tools.filter((entry) => {
      if (filter !== "all" && entry.status !== filter) return false;
      return !keyword || `${entry.tool.name} ${entry.tool.title ?? ""} ${entry.tool.description ?? ""}`.toLowerCase().includes(keyword);
    });
  }, [filter, query, report.tools]);
  const activeAudit = selectedAudit && report.tools.includes(selectedAudit) ? selectedAudit : undefined;

  if (!report.total) return <div className="flex w-full flex-col gap-4 pb-8">{serviceCheck}<section className="panel"><SectionHeading eyebrow="MCP 工具声明" title="能力完整性检查" className="mb-4" /><EmptyState icon={Code2} title="没有可检查的工具" text="服务提供工具后，可在这里查看声明完整性。" /></section></div>;

  const callout = report.errorCount
    ? { style: "text-danger", icon: <CircleAlert size={17} />, title: `${report.errorCount} 个协议问题需要修复`, text: "这些声明可能导致 Host 无法发现、校验或正确调用工具。" }
    : { style: "text-copy", icon: <Check className="text-success" aria-hidden="true" size={17} />, title: "所有工具均通过协议检查", text: `另有 ${report.warningCount} 项可选完善建议，不影响协议合规。` };

  return <div className="flex w-full flex-col gap-4 pb-8">
    {serviceCheck}

    <section className="panel flex items-center gap-6 max-lg:flex-col max-lg:items-stretch">
      <SectionHeading eyebrow="MCP 工具声明" title="能力完整性检查" />
      <MetricStrip label="工具声明检查结果" className="min-w-0 flex-1" live bordered={false} items={[
        { label: "工具总数", value: report.total },
        { label: "协议合规", value: report.compliantCount, valueClassName: report.errorToolCount ? "text-xl text-danger" : undefined },
        { label: "声明完整", value: report.completeCount },
        { label: "待处理项", value: report.errorCount + report.warningCount, valueClassName: report.errorCount ? "text-xl text-danger" : undefined },
      ]} />
    </section>

    <section className="flex items-center justify-between gap-3 max-sm:flex-col max-sm:items-stretch" aria-label="筛选检查结果">
      <TabGroup selectedIndex={selectedFilterIndex} onChange={(index) => setFilter(FILTERS[index]?.id ?? "all")}>
        <TabList className="flex items-center gap-1 overflow-x-auto rounded-control bg-surface-muted p-1 text-muted">
          <SlidersHorizontal className="mx-1 shrink-0 max-sm:hidden" size={15} />
          {FILTERS.map((item) => <Tab key={item.id} className="inline-flex min-h-8 shrink-0 items-center gap-1 rounded-ui border-0 bg-transparent px-3 text-[13px] font-medium text-copy data-hover:text-ink data-selected:bg-surface data-selected:text-ink">
            {item.label}{item.id === "error" && report.errorToolCount > 0 ? <span className="min-w-4 rounded-full bg-surface-strong px-1 text-center text-xs">{report.errorToolCount}</span> : item.id === "warning" && report.warningToolCount > 0 ? <span className="min-w-4 rounded-full bg-surface-strong px-1 text-center text-xs">{report.warningToolCount}</span> : null}
          </Tab>)}
        </TabList>
      </TabGroup>
      <label className="flex h-10 w-full max-w-[300px] items-center gap-2 rounded-control border border-border bg-surface px-3 text-muted focus-within:border-border-strong focus-within:ring-2 focus-within:ring-accent/30 max-sm:max-w-none"><Search size={15} /><input className="min-w-0 flex-1 border-0 bg-transparent text-[13px] text-ink outline-none" value={query} onChange={(event) => setQuery(event.target.value)} placeholder="搜索工具名称或说明…" aria-label="搜索工具声明" /></label>
    </section>

    {(report.errorCount > 0 || report.warningCount > 0) && <div className={`flex items-start gap-2 text-[13px] ${callout.style}`} role="status">{callout.icon}<div><strong className="font-medium">{callout.title}</strong><p className="mt-0.5 text-xs leading-[18px] text-copy">{callout.text}</p></div></div>}

    <div className="flex flex-col gap-3">
      {filtered.map((entry, index) => <ToolAuditCard key={`${entry.tool.name}-${index}`} audit={entry} onViewDeclaration={() => setSelectedAudit(entry)} />)}
      {!filtered.length && <EmptyState icon={Search} title="没有符合条件的工具" text="试试其他筛选条件或搜索词。" />}
    </div>
    <FormDialog open={Boolean(activeAudit)} onClose={() => setSelectedAudit(undefined)} icon={Code2} title="工具声明" description={activeAudit?.tool.name ?? ""} closeLabel="关闭工具声明" panelClassName="max-w-[720px]" footer={<Button type="button" onClick={() => setSelectedAudit(undefined)}>关闭</Button>}>
      <p className="mb-3 text-xs leading-5 text-muted">平台同步到的工具声明，包括说明、输入与输出 Schema、行为注解及元数据。</p>
      <pre className="m-0 max-h-[60vh] overflow-auto whitespace-pre-wrap break-words rounded-ui border border-border-subtle bg-surface-subtle p-4 font-mono text-xs leading-5 text-copy">{activeAudit ? JSON.stringify(activeAudit.tool, null, 2) : ""}</pre>
    </FormDialog>
  </div>;
}
