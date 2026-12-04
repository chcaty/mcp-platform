import { useEffect, useState } from "react";
import { KeyRound } from "lucide-react";
import type { ApiClient, PlatformMode, ServerSnapshot, ServiceCatalogEntry } from "../../model";
import { SelectControl } from "../../components/select-control";
import { FormDialog } from "../../components/form-dialog";
import { TextField } from "../../components/form-fields";
import { InlineNotice } from "../../components/inline-notice";
import { GatewayAccessPanel } from "./gateway-access-panel";
import { RemoveServerPanel } from "./remove-server-panel";
import { RuntimeInstancePanel } from "./runtime-instance-panel";
import { ServiceOverview } from "./service-overview";

import { catalogDeletionGuidance } from "../service-catalog/model";
import { useDownstreamAuthentication } from "./use-downstream-authentication";
import { useServiceRemoval } from "./service-removal";
import { Button } from "../../components/button";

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
        <Button className="flex-none max-sm:w-full" onClick={() => { onOpenAuthentication(); setAuthenticationOpen(true); }}>配置凭据</Button>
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
        footer={<><Button onClick={() => setAuthenticationOpen(false)} disabled={busy}>取消</Button><Button variant="primary" onClick={() => { void onSaveAuthentication().then((saved) => { if (saved) setAuthenticationOpen(false); }); }} disabled={busy}>{busy ? "连接中…" : "保存并测试"}</Button></>}
      >
        {authenticationError && <InlineNotice tone="danger">{authenticationError}</InlineNotice>}
        <div className="form-field"><span className="form-field__label">认证方式</span><SelectControl value={authenticationType} options={[{ value: "none", label: "无认证" }, { value: "bearer", label: "Bearer Token" }, { value: "api-key", label: "API Key Header" }]} onChange={onAuthenticationTypeChange} disabled={busy} ariaLabel="下游认证方式" /></div>
        {authenticationType !== "none" && <TextField label="Secret 引用" value={secretRef} onChange={(event) => onSecretRefChange(event.target.value)} placeholder="env:MCP_TOKEN 或 file:/run/secrets/mcp-token" hint="env: 读取 Gateway 的环境变量；file: 读取 Gateway 可访问的密钥文件，文件内容只放 Token。本地托管使用 WSL 路径；Docker/Kubernetes 使用 Gateway 容器内路径，并让所有 Gateway 副本都能读取。MCP 自身的环境变量不会自动共享。" disabled={busy} />}
        {authenticationType === "api-key" && <TextField label="Header 名称" value={header} onChange={(event) => onHeaderChange(event.target.value)} placeholder="X-API-Key" disabled={busy} />}
      </FormDialog>
    </>}

    {canManage && <RemoveServerPanel provenance={provenance} armed={removeArmed} removing={removing} checking={checkingRemoval} purgeStorage={purgeStorage} onPurgeStorageChange={onPurgeStorageChange} onRequest={onRequestRemove} onConfirm={onConfirmRemove} onCancel={onCancelRemove} guidance={removalGuidance} />}
  </div>;
}
