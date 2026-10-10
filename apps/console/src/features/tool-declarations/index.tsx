import { useMemo, useState, type ReactNode } from "react";
import { Tab, TabGroup, TabList } from "@headlessui/react";
import { Check, CircleAlert, Code2, FileCheck2, Info, Search, ShieldCheck, SlidersHorizontal } from "lucide-react";
import type { DeclarationStatus, ToolDeclarationAudit, ToolDeclarationReport } from "../../tool-declaration-audit";

type Filter = "all" | DeclarationStatus;

const FILTERS: Array<{ id: Filter; label: string }> = [
  { id: "all", label: "全部" },
  { id: "error", label: "待修复" },
  { id: "warning", label: "待完善" },
  { id: "complete", label: "完整" },
];

const STATUS_LABEL = { error: "不合规", warning: "可完善", complete: "声明完整" } as const;
const STATUS_STYLE: Record<DeclarationStatus, { card: string; icon: string; badge: string }> = {
  error: { card: "border-l-4 border-l-danger", icon: "bg-danger-soft text-danger", badge: "bg-danger-soft text-danger" },
  warning: { card: "border-l-4 border-l-warning", icon: "bg-warning-soft text-warning", badge: "bg-warning-soft text-warning" },
  complete: { card: "border-l-4 border-l-success", icon: "bg-success-soft text-success", badge: "bg-success-soft text-success" },
};

function ToolAuditCard({ audit }: { audit: ToolDeclarationAudit }) {
  const { tool } = audit;
  const style = STATUS_STYLE[audit.status];
  return <article className={`min-w-0 rounded-card border border-border bg-surface p-4 shadow-card ${style.card}`}>
    <header className="flex min-w-0 items-center gap-3">
      <span className={`grid size-8 shrink-0 place-items-center rounded-ui ${style.icon}`}>
        {audit.status === "complete" ? <Check size={16} /> : audit.status === "error" ? <CircleAlert size={16} /> : <Info size={16} />}
      </span>
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <strong className="truncate text-sm font-semibold text-ink">{tool.title || tool.annotations?.title || tool.name || "未命名工具"}</strong>
        <code className="truncate font-mono text-xs text-muted">{tool.name || "<empty>"}</code>
      </div>
      <span className={`inline-flex min-h-6 shrink-0 items-center rounded-full px-2 text-xs font-medium ${style.badge}`}>{STATUS_LABEL[audit.status]}</span>
    </header>

    <div className="mt-3 flex flex-wrap gap-x-3 gap-y-1 rounded-ui bg-surface-subtle px-3 py-2 text-xs text-muted" aria-label="声明概览">
      <span><b className="font-medium text-ink">{audit.parameterCount}</b> 参数</span>
      <span><b className="font-medium text-ink">{audit.requiredCount}</b> 必填</span>
      <span className={audit.hasOutputSchema ? "text-success" : "text-muted"}>{audit.hasOutputSchema ? "有输出 Schema" : "无输出 Schema"}</span>
      <span className={audit.hasAnnotations ? "text-success" : "text-muted"}>{audit.hasAnnotations ? "有行为注解" : "无行为注解"}</span>
    </div>

    {audit.issues.length ? <ul className="mt-3 flex list-none flex-col gap-2 p-0">
      {audit.issues.map((entry, index) => {
        const issueColor = entry.severity === "error" ? "text-danger" : "text-warning";
        return <li key={`${entry.code}-${index}`} className="flex items-start gap-2 border-t border-border-subtle pt-2">
          <span className={`mt-0.5 flex shrink-0 ${issueColor}`}>{entry.severity === "error" ? <CircleAlert size={14} /> : <Info size={14} />}</span>
          <div className="min-w-0"><strong className={`text-[13px] font-medium ${issueColor}`}>{entry.title}</strong><p className="mt-0.5 text-xs leading-[18px] text-copy">{entry.detail}</p></div>
        </li>;
      })}
    </ul> : <div className="mt-3 flex items-center gap-2 border-t border-border-subtle pt-3 text-xs text-success"><FileCheck2 size={16} /><span>名称、Schema、说明和行为注解均已声明。</span></div>}
  </article>;
}

export function ToolDeclarationsView({ report, serviceCheck }: { report: ToolDeclarationReport; serviceCheck?: ReactNode }) {
  const [filter, setFilter] = useState<Filter>("all");
  const [query, setQuery] = useState("");
  const selectedFilterIndex = Math.max(0, FILTERS.findIndex((entry) => entry.id === filter));
  const filtered = useMemo(() => {
    const keyword = query.trim().toLowerCase();
    return report.tools.filter((entry) => {
      if (filter !== "all" && entry.status !== filter) return false;
      return !keyword || `${entry.tool.name} ${entry.tool.title ?? ""} ${entry.tool.description ?? ""}`.toLowerCase().includes(keyword);
    });
  }, [filter, query, report.tools]);

  if (!report.total) return <div className="mx-auto flex w-full max-w-7xl flex-col gap-4 pb-8">{serviceCheck}<div className="flex min-h-72 flex-col items-center justify-center rounded-card border border-border bg-surface p-8 text-center shadow-card"><span className="mb-4 grid size-12 place-items-center rounded-ui bg-surface-muted text-copy"><Code2 size={22} /></span><strong className="text-sm font-medium text-ink">没有可检查的工具</strong></div></div>;

  const callout = report.errorCount
    ? { style: "border-danger-border bg-danger-soft text-danger", icon: <CircleAlert size={17} />, title: `${report.errorCount} 个协议问题需要修复`, text: "这些声明可能导致 Host 无法发现、校验或正确调用工具。" }
    : report.warningCount
      ? { style: "border-warning-border bg-warning-soft text-warning", icon: <Info size={17} />, title: "所有工具均通过协议检查", text: `仍有 ${report.warningCount} 项说明或可选元数据可以补充。` }
      : { style: "border-success-border bg-success-soft text-success", icon: <Check size={17} />, title: "全部声明完整", text: "当前托管工具均通过协议与完整性检查。" };

  return <div className="mx-auto flex w-full max-w-7xl flex-col gap-4 pb-8">
    {serviceCheck}

    <section className="flex items-stretch justify-between gap-6 rounded-card border border-border bg-surface p-6 shadow-card max-lg:flex-col max-sm:p-4">
      <div className="flex min-w-0 items-start gap-3">
        <span className="grid size-12 shrink-0 place-items-center rounded-ui bg-accent-soft text-accent"><ShieldCheck size={21} /></span>
        <div><span className="mb-1 flex font-mono text-xs text-muted">MCP 工具声明</span><h2 className="text-[22px] font-semibold leading-[30px] text-ink">能力完整性检查</h2></div>
      </div>
      <div className="grid min-w-[400px] grid-cols-4 rounded-ui border border-border-subtle bg-surface-subtle max-lg:min-w-0 max-sm:grid-cols-2" role="status" aria-label="工具声明检查结果">
        <div className="flex min-h-20 flex-col items-center justify-center p-2 text-center"><strong className="text-[22px] font-semibold text-ink">{report.total}</strong><span className="mt-1 text-xs text-muted">工具总数</span></div>
        <div className="flex min-h-20 flex-col items-center justify-center border-l border-border-subtle p-2 text-center"><strong className={report.errorToolCount ? "text-[22px] font-semibold text-danger" : "text-[22px] font-semibold text-success"}>{report.compliantCount}</strong><span className="mt-1 text-xs text-muted">协议合规</span></div>
        <div className="flex min-h-20 flex-col items-center justify-center border-l border-border-subtle p-2 text-center max-sm:border-l-0 max-sm:border-t"><strong className="text-[22px] font-semibold text-success">{report.completeCount}</strong><span className="mt-1 text-xs text-muted">声明完整</span></div>
        <div className="flex min-h-20 flex-col items-center justify-center border-l border-border-subtle p-2 text-center max-sm:border-t"><strong className={`text-[22px] font-semibold ${report.errorCount ? "text-danger" : report.warningCount ? "text-warning" : "text-success"}`}>{report.errorCount + report.warningCount}</strong><span className="mt-1 text-xs text-muted">检查项</span></div>
      </div>
    </section>

    <section className="flex items-center justify-between gap-3 max-sm:flex-col max-sm:items-stretch" aria-label="筛选检查结果">
      <TabGroup selectedIndex={selectedFilterIndex} onChange={(index) => setFilter(FILTERS[index]?.id ?? "all")}>
        <TabList className="flex items-center gap-1 overflow-x-auto rounded-control bg-surface-muted p-1 text-muted">
          <SlidersHorizontal className="mx-1 shrink-0 max-sm:hidden" size={15} />
          {FILTERS.map((item) => <Tab key={item.id} className="inline-flex min-h-8 shrink-0 items-center gap-1 rounded-ui border-0 bg-transparent px-3 text-[13px] font-medium text-copy outline-none data-hover:text-ink data-selected:bg-surface data-selected:text-ink data-selected:shadow-card data-focus:ring-2 data-focus:ring-accent/30">
            {item.label}{item.id === "error" && report.errorToolCount > 0 ? <span className="min-w-4 rounded-full bg-surface-strong px-1 text-center text-xs">{report.errorToolCount}</span> : item.id === "warning" && report.warningToolCount > 0 ? <span className="min-w-4 rounded-full bg-surface-strong px-1 text-center text-xs">{report.warningToolCount}</span> : null}
          </Tab>)}
        </TabList>
      </TabGroup>
      <label className="flex h-10 w-full max-w-[300px] items-center gap-2 rounded-control border border-border bg-surface px-3 text-muted focus-within:border-border-strong focus-within:ring-2 focus-within:ring-accent/30 max-sm:max-w-none"><Search size={15} /><input className="min-w-0 flex-1 border-0 bg-transparent text-[13px] text-ink outline-none" value={query} onChange={(event) => setQuery(event.target.value)} placeholder="搜索工具名称或说明…" aria-label="搜索工具声明" /></label>
    </section>

    <div className={`flex items-start gap-3 rounded-ui border px-4 py-3 text-[13px] ${callout.style}`}>{callout.icon}<div><strong className="font-medium">{callout.title}</strong><p className="mt-1 text-xs leading-[18px]">{callout.text}</p></div></div>

    <div className="grid grid-cols-2 items-start gap-3 max-lg:grid-cols-1">
      {filtered.map((entry, index) => <ToolAuditCard key={`${entry.tool.name}-${index}`} audit={entry} />)}
      {!filtered.length && <div className="col-span-full rounded-card border border-dashed border-border p-12 text-center text-[13px] text-muted">没有符合当前筛选条件的工具。</div>}
    </div>
  </div>;
}
