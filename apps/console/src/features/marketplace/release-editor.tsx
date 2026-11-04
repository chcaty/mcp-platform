import { CheckCircle2, PackageCheck, RefreshCw, Undo2 } from "lucide-react";
import { Button } from "../../components/button";
import { SelectControl } from "../../components/select-control";
import { FormDialog } from "../../components/form-dialog";
import { TextAreaField, TextField } from "../../components/form-fields";
import { InlineNotice } from "../../components/inline-notice";
import { ReleaseQuality } from "./release-quality";
import type { ReleaseWorkflow } from "./use-release-workflow";

export function ReleaseEditor({ name, workflow, onOpenService }: { name: string; workflow: ReleaseWorkflow; onOpenService?: (id: string) => void }) {
  const { editorOpen, instances, deploymentId, candidate, version, setVersion, notes, setNotes,
    acknowledgeWarnings, setAcknowledgeWarnings, busy, error } = workflow;
  const acceptable = candidate && ["passed", "warning"].includes(candidate.quality.status);
  const canPublish = Boolean(acceptable && version.trim() && (candidate.quality.status !== "warning" || acknowledgeWarnings));
  return <FormDialog open={editorOpen} onClose={workflow.closeEditor} icon={PackageCheck} title={`发布发行版本 · ${name}`}
    description="先核对部署产物及检查结果，再确认将固定版本上架。发布不会构建镜像或重新部署实例。" closeLabel="关闭发行版本发布" panelClassName="max-w-[760px]" bodyClassName="space-y-4"
    footer={<><Button onClick={workflow.closeEditor} disabled={busy === "publish"}>取消</Button><Button variant="primary" onClick={() => void workflow.publish()} disabled={Boolean(busy) || !canPublish}><CheckCircle2 aria-hidden="true" size={15} />{busy === "publish" ? "正在发布…" : "确认发布"}</Button></>}>
    {error && <InlineNotice tone="danger">{error}</InlineNotice>}
    <div className="grid items-end gap-3 sm:grid-cols-[minmax(0,1fr)_auto]">
      <div className="form-field"><span className="form-field__label">检查部署实例</span><SelectControl ariaLabel="选择发行检查实例" value={deploymentId} onChange={workflow.selectDeployment} disabled={Boolean(busy)} options={[
        { value: "", label: "选择健康且产物固定的部署实例" }, ...instances.map((instance) => ({ value: instance.id, label: `${instance.id} · ${instance.commit!.slice(0, 12)}` })),
      ]} /></div>
      <Button onClick={() => void workflow.check()} disabled={Boolean(busy) || !deploymentId}><RefreshCw aria-hidden="true" size={15} className={busy === "check" ? "motion-safe:animate-spin" : undefined} />{busy === "check" ? "正在检查…" : "检查发布条件"}</Button>
    </div>
    {candidate && <>
      <dl className="grid gap-x-4 gap-y-2 rounded-ui border border-border-subtle bg-surface-subtle p-3 text-xs sm:grid-cols-[80px_minmax(0,1fr)]">
        <dt className="text-muted">固定提交</dt><dd className="break-all font-mono text-copy">{candidate.commit}</dd>
        <dt className="text-muted">镜像摘要</dt><dd className="break-all font-mono text-copy">{candidate.digest}</dd>
        <dt className="text-muted">构建记录</dt><dd className="break-all font-mono text-copy">{candidate.buildId}</dd>
      </dl>
      <ReleaseQuality quality={candidate.quality} busy={busy === "publish"} onOpenService={onOpenService ? (id) => { workflow.closeEditor(); onOpenService(id); } : undefined} />
      {!acceptable && <InlineNotice tone="warning">当前发布条件未满足。请处理检查项后重新检查，检查失败或不可用时无法发布。</InlineNotice>}
      {acceptable && <>
        <TextField label="发行版本号" indicator="必填" value={version} maxLength={80} onChange={(event) => setVersion(event.currentTarget.value)} placeholder="例如 1.0.0" disabled={busy === "publish"} />
        <TextAreaField label="版本说明" value={notes} maxLength={4000} onChange={(event) => setNotes(event.currentTarget.value)} placeholder="说明本版本的用途、变化与注意事项。" disabled={busy === "publish"} />
        {candidate.quality.status === "warning" && <label className="flex cursor-pointer items-start gap-2 rounded-ui border border-warning-border bg-warning-soft p-3 text-[13px] leading-5 text-copy"><input type="checkbox" checked={acknowledgeWarnings} onChange={(event) => setAcknowledgeWarnings(event.currentTarget.checked)} disabled={busy === "publish"} className="mt-1 size-4 flex-none accent-accent" /><span>我已了解以上检查警告，确认仍发布此版本。</span></label>}
      </>}
    </>}
  </FormDialog>;
}

export function ReleaseWithdrawal({ workflow }: { workflow: ReleaseWorkflow }) {
  const { withdrawing, busy, error, withdrawReason, setWithdrawReason } = workflow;
  return <FormDialog open={Boolean(withdrawing)} onClose={workflow.closeWithdraw} icon={Undo2} title={`撤回上架 · ${withdrawing?.version ?? ""}`}
    description="撤回会限制该发行版本的后续部署；现有实例继续运行，仓库管理部署流程不受影响。" closeLabel="关闭发行版本撤回" panelClassName="max-w-[560px]" bodyClassName="space-y-4"
    footer={<><Button onClick={workflow.closeWithdraw} disabled={busy === "withdraw"}>取消</Button><Button variant="primary" tone="danger" onClick={() => void workflow.withdraw()} disabled={Boolean(busy) || !withdrawReason.trim()}>{busy === "withdraw" ? "正在撤回…" : "确认撤回上架"}</Button></>}>
    {error && <InlineNotice tone="danger">{error}</InlineNotice>}
    {withdrawing && <p className="break-all font-mono text-xs leading-5 text-muted">{withdrawing.commit}<br />{withdrawing.digest}</p>}
    <TextAreaField label="撤回原因" indicator="必填" value={withdrawReason} maxLength={1000} onChange={(event) => setWithdrawReason(event.currentTarget.value)} disabled={busy === "withdraw"} placeholder="记录撤回原因，供后续使用者查看。" />
  </FormDialog>;
}
