import { CheckCircle2, CircleAlert, CircleHelp, Info } from "lucide-react";
import type { MarketReleaseQuality } from "../../model";
import { Button } from "../../components/button";

const qualityLabels: Record<MarketReleaseQuality["status"], string> = {
  passed: "检查通过", warning: "存在待确认警告", failed: "检查未通过", unavailable: "检查结果不可用",
};

export function ReleaseQuality({ quality, snapshot = false, onOpenService, busy = false }: { quality: MarketReleaseQuality; snapshot?: boolean; onOpenService?: (id: string) => void; busy?: boolean }) {
  const color = quality.status === "passed" ? "text-success" : quality.status === "warning" ? "text-warning" : "text-danger";
  const diagnosticServices = [...new Set(quality.checks.flatMap((check) => check.serverId ? [check.serverId] : []))];
  return <section aria-label={snapshot ? "发行检查快照" : "发布条件检查"} className="rounded-ui border border-border-subtle bg-surface-subtle p-3">
    <div className="flex flex-wrap items-center justify-between gap-2 text-xs"><strong className={color}>{snapshot && quality.status === "warning" ? "发布时含已确认警告" : qualityLabels[quality.status]}</strong><span className="text-muted">{snapshot ? "发布时检查" : "检查时间"} · {new Date(quality.checkedAt).toLocaleString("zh-CN")}</span></div>
    <dl className="mt-2 space-y-1 text-xs leading-5 text-muted"><div className="flex flex-wrap gap-x-2"><dt>检查类型</dt><dd>{quality.kind === "native-read-only" ? "原生只读检查" : quality.kind || "未记录检查类型"}</dd></div><div className="flex flex-wrap gap-x-2"><dt>覆盖范围</dt><dd>{quality.coverage || "仅以下已记录检查项，不代表完整协议验证。"}</dd></div></dl>
    <ul className="mt-3 space-y-2">{quality.checks.map((check, index) => {
      const Icon = check.status === "pass" ? CheckCircle2 : check.status === "fail" || check.status === "warning" ? CircleAlert : check.status === "info" ? Info : CircleHelp;
      const checkColor = check.status === "pass" ? "text-success" : check.status === "warning" ? "text-warning" : check.status === "fail" ? "text-danger" : "text-muted";
      return <li key={`${check.id}:${check.serverId ?? ""}:${index}`} className="flex items-start gap-2 text-xs leading-5"><Icon aria-hidden="true" size={14} className={`mt-0.5 flex-none ${checkColor}`} /><span className="min-w-0 break-words text-copy">{check.label}{check.serverId && <span className="ml-2 font-mono text-muted">{check.serverId}</span>}</span></li>;
    })}</ul>
    {!snapshot && <p className="mt-3 text-xs leading-5 text-muted">检查对应当前选择的部署产物；提交发布时 Manager 会重新检查。失败或不可用时，请先到关联服务的“检查”页面处理，再重新检查发布条件。</p>}
    {!snapshot && quality.status !== "passed" && <div className="mt-3 space-y-2"><p className="text-xs leading-5 text-muted">详细诊断可在对应服务的“检查”页查看。</p>{onOpenService && <div className="flex flex-wrap gap-2">{diagnosticServices.map((id) => <Button key={id} size="sm" disabled={busy} onClick={() => onOpenService(id)}>打开对应服务 · {id}</Button>)}</div>}</div>}
  </section>;
}
