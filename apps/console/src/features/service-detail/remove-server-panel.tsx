import { AlertTriangle, Info, Trash2 } from "lucide-react";
import type { ServerProvenance } from "../../model";
import { cx } from "../../components/common";
import { Button } from "../../components/button";

export function RemoveServerPanel({ provenance, armed, removing, checking = false, purgeStorage, onPurgeStorageChange, onRequest, onConfirm, onCancel, guidance }: {
  provenance?: ServerProvenance;
  armed: boolean;
  removing: boolean;
  checking?: boolean;
  /**
   * Whether the confirm step also destroys the instance's persistent storage.
   * Optional so an unarmed render (and the deletion tests) need not supply it;
   * the checkbox only exists once the flow is armed and the instance declares
   * volumes.
   */
  purgeStorage?: boolean;
  onPurgeStorageChange?: (value: boolean) => void;
  onRequest: () => void;
  onConfirm: () => void;
  onCancel: () => void;
  /**
   * Set when the entry's source cannot be deleted from the Console (a local
   * `mcp-services` project or a repository-only declaration). The panel then
   * explains which file owns the entry instead of offering a delete that the
   * watcher or the next sync would undo.
   */
  guidance?: { title: string; detail: string };
}) {
  if (guidance) {
    return <section className="col-span-full rounded-card border border-border bg-surface p-4 shadow-card">
      <div className="flex items-center gap-3 max-sm:flex-wrap">
        <span className="grid size-10 flex-none place-items-center rounded-ui bg-surface-muted text-muted"><Info size={17} /></span>
        <div className="min-w-0 flex-1"><h2 className="text-[14px] font-semibold leading-5">{guidance.title}</h2><p className="mt-0.5 text-xs leading-[18px] text-copy">{guidance.detail}</p></div>
      </div>
    </section>;
  }

  const ownsDeployment = Boolean(provenance?.owners.includes("deployment"));
  const declaredVolumes = provenance?.deployment?.volumes ?? [];
  const origin = !provenance ? "来源尚未检查"
    : provenance.origin === "deployment" ? "本平台容器部署"
      : provenance.origin === "config" ? "外部服务注册"
        : provenance.origin === "source" ? "本地源码托管"
          : "来源未知（残留注册）";
  const detail = !provenance
    ? "平台会先检查配置、部署记录和本地源码，再显示实际清理范围。"
    : ownsDeployment
      ? "将停止运行实例，并删除部署记录、服务注册和相关配置；「部署日志」里这条历史也会一并消失，镜像与操作者保留在审计日志中。"
      : provenance.origin === "config"
        ? "将移除服务注册及相关配置，不会操作外部运行实例。"
        : provenance.origin === "source"
          ? "该服务由本地 mcp-services 目录托管，请修改或删除对应的 mcp.yaml 项目。"
          : "将清除当前残留的服务注册；若再次出现，需要检查启动配置和部署记录。";

  return <section className={cx("col-span-full rounded-card border bg-surface p-4 shadow-card transition-colors", armed ? "border-danger-border" : "border-border")}>
    <div className="flex items-center gap-3 max-sm:flex-wrap">
      <span className={cx("grid size-10 flex-none place-items-center rounded-ui", armed ? "bg-danger-soft text-danger" : "bg-surface-muted text-muted")}><AlertTriangle size={17} /></span>
      <div className="min-w-0 flex-1"><span className="text-[11px] font-medium text-danger">危险操作</span><h2 className="text-[14px] font-semibold leading-5">移除此服务</h2>{!armed && <p className="mt-0.5 text-xs leading-[18px] text-copy">删除前会检查服务来源和实际清理范围。</p>}</div>
      {!armed && <Button tone="danger" className="flex-none max-sm:w-full" onClick={onRequest} disabled={checking}><Trash2 size={15} />{checking ? "检查来源中…" : "检查并删除"}</Button>}
    </div>
    {armed && <div className="mt-4 flex flex-col gap-3 border-t border-danger-border pt-4">
      <p className="flex min-w-0 flex-col gap-1"><strong className="text-[13px] font-medium text-ink">{origin}</strong><span className="text-[13px] leading-5 text-copy">{detail}</span></p>
      {ownsDeployment && declaredVolumes.length > 0 && <label className="flex cursor-pointer items-start gap-2 rounded-ui bg-danger-soft px-3 py-2 text-[13px] leading-5 text-copy">
        <input type="checkbox" className="mt-0.5 size-4 flex-none accent-danger" checked={purgeStorage ?? false} disabled={removing} onChange={(event) => onPurgeStorageChange?.(event.target.checked)} />
        <span>同时删除持久化数据（{declaredVolumes.join("、")}）。<strong className="font-medium text-danger">不可恢复</strong>；不勾选则保留存储卷，之后重新部署同一服务仍能读到原有数据。</span>
      </label>}
      <div className="flex flex-none items-center gap-2 max-sm:flex-col max-sm:items-stretch"><Button variant="primary" tone="danger" onClick={onConfirm} disabled={removing}><AlertTriangle size={15} />{removing ? "删除中…" : ownsDeployment ? (purgeStorage ? "确认删除并清除数据" : "确认删除并停止实例") : "确认移除注册"}</Button><Button onClick={onCancel} disabled={removing}>取消</Button></div>
    </div>}
  </section>;
}
