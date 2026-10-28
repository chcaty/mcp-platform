import { useEffect, useState } from "react";
import { KeyRound } from "lucide-react";
import type { ApiClient, PlatformMode, ServerSnapshot, ServiceCatalogEntry } from "../../model";
import { SelectControl } from "../../components/common";
import { FormDialog } from "../../components/form-dialog";
import { InlineNotice } from "../../components/inline-notice";
import { GatewayAccessPanel } from "./gateway-access-panel";
import { RemoveServerPanel } from "./remove-server-panel";
import { RuntimeInstancePanel } from "./runtime-instance-panel";
import { ServiceOverview } from "./service-overview";

import { catalogDeletionGuidance } from "../service-catalog";
import { useDownstreamAuthentication } from "./use-downstream-authentication";
import { useServiceRemoval } from "./service-removal";

const inputClass = "h-10 w-full rounded-control border border-border bg-surface px-3 text-[13px] text-ink outline-none focus:border-border-strong focus:ring-2 focus:ring-accent/30";

export function ServiceConnectionView({ server, catalog, api, platformMode, canManage, onChanged, onRemoved, onError }: {
  server: ServerSnapshot;
  catalog?: ServiceCatalogEntry;
  api: ApiClient;
  platformMode?: PlatformMode;
  canManage: boolean;
  onChanged: () => Promise<void>;
  onRemoved: (id: string) => Promise<void>;
  onError?: (message?: string) => void;
}) {
  const authentication = useDownstreamAuthentication(server, api, onChanged);
  const removal = useServiceRemoval(api, server.id, onRemoved, onError);
  const { draft: { type: authenticationType, secretRef, header }, busy, error: authenticationError,
    reset: onOpenAuthentication, save: onSaveAuthentication } = authentication;
  const { provenance, armed: removeArmed, removing, checking: checkingRemoval, purgeStorage,
    setPurgeStorage: onPurgeStorageChange, request: onRequestRemove, cancel: onCancelRemove } = removal;
  const onConfirmRemove = () => void removal.confirm();
  const removalGuidance = catalog ? catalogDeletionGuidance(catalog) : undefined;
  const onAuthenticationTypeChange = (type: "none" | "bearer" | "api-key") => authentication.setDraft((draft) => ({ ...draft, type }));
  const onSecretRefChange = (secretRef: string) => authentication.setDraft((draft) => ({ ...draft, secretRef }));
  const onHeaderChange = (header: string) => authentication.setDraft((draft) => ({ ...draft, header }));
  const [authenticationOpen, setAuthenticationOpen] = useState(false);
  const savedAuthentication = server.config.authentication;

  useEffect(() => {
    setAuthenticationOpen(false);
  }, [server.id]);

  return <div className="grid grid-cols-1 items-start gap-4 sm:grid-cols-2">
    {removal.error && <InlineNotice className="col-span-full" tone="danger">{removal.error}</InlineNotice>}
    <ServiceOverview server={server} provenance={provenance} />

    <GatewayAccessPanel
      serverId={server.id}
      publicBaseUrl={platformMode?.gatewayPublicBaseUrl ?? ""}
      clusterBaseUrl={platformMode?.gatewayClusterUrl}
      provenance={provenance}
    />

    <RuntimeInstancePanel server={server} provenance={provenance} api={api} canManage={canManage} />

    {canManage && server.config.transport === "http" && <>
      <section className="col-span-full flex min-w-0 items-center gap-3 rounded-card border border-border bg-surface p-4 shadow-card max-sm:flex-wrap">
        <span className="grid size-10 flex-none place-items-center rounded-ui bg-surface-muted text-copy"><KeyRound size={18} /></span>
        <div className="min-w-0 flex-1"><span className="section-kicker">下游认证</span><h2 className="text-[14px] font-semibold">平台访问下游 MCP 的凭据</h2><p className="mt-0.5 truncate text-xs text-copy">{!savedAuthentication ? "当前无认证" : savedAuthentication.type === "bearer" ? `Bearer Token · ${savedAuthentication.secretRef}` : `API Key · ${savedAuthentication.header} · ${savedAuthentication.secretRef}`}</p></div>
        <button className="secondary-button flex-none max-sm:w-full" onClick={() => { onOpenAuthentication(); setAuthenticationOpen(true); }}>配置凭据</button>
      </section>
      <FormDialog
        open={authenticationOpen}
        onClose={() => { if (!busy) setAuthenticationOpen(false); }}
        icon={KeyRound}
        title="下游 MCP 访问凭据"
        description="仅用于 Platform 连接下游 MCP，与调用身份 JWT 无关。"
        closeLabel="关闭下游认证配置"
        panelClassName="max-w-[640px]"
        bodyClassName="grid gap-4"
        footer={<><button className="secondary-button" onClick={() => setAuthenticationOpen(false)} disabled={busy}>取消</button><button className="primary-button" onClick={() => { void onSaveAuthentication().then((saved) => { if (saved) setAuthenticationOpen(false); }); }} disabled={busy}>{busy ? "连接中…" : "保存并测试"}</button></>}
      >
              {authenticationError && <InlineNotice tone="danger">{authenticationError}</InlineNotice>}
              <div className="flex min-w-0 flex-col gap-2 text-[13px] font-medium text-copy"><span>认证方式</span><SelectControl value={authenticationType} options={[{ value: "none", label: "无认证" }, { value: "bearer", label: "Bearer Token" }, { value: "api-key", label: "API Key Header" }]} onChange={onAuthenticationTypeChange} disabled={busy} ariaLabel="下游认证方式" /></div>
              {authenticationType !== "none" && <label className="flex min-w-0 flex-col gap-2 text-[13px] font-medium text-copy"><span>Secret 引用</span><input className={inputClass} value={secretRef} onChange={(event) => onSecretRefChange(event.target.value)} placeholder="env:EXCEL_MCP_TOKEN 或密钥名" disabled={busy} /></label>}
              {authenticationType === "api-key" && <label className="flex min-w-0 flex-col gap-2 text-[13px] font-medium text-copy"><span>Header 名称</span><input className={inputClass} value={header} onChange={(event) => onHeaderChange(event.target.value)} placeholder="X-API-Key" disabled={busy} /></label>}
      </FormDialog>
    </>}

    {canManage && <RemoveServerPanel provenance={provenance} armed={removeArmed} removing={removing} checking={checkingRemoval} purgeStorage={purgeStorage} onPurgeStorageChange={onPurgeStorageChange} onRequest={onRequestRemove} onConfirm={onConfirmRemove} onCancel={onCancelRemove} guidance={removalGuidance} />}
  </div>;
}
