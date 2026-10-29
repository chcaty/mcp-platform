import { useMemo, useState } from "react";
import { Container, Eye, EyeOff, Hammer, Plus, Rocket, RotateCcw, Settings2, Trash2, Zap } from "lucide-react";
import type { CatalogMcp, DeploymentEnvOverrides } from "../../model";
import { FormDialog } from "../../components/form-dialog";
import { TextField } from "../../components/form-fields";
import { LOG_DIALOG_PANEL_CLASS } from "../../components/log-dialog";
import { StatePill } from "./state-pill";
import { PIP_INDEX_PRESETS, type PipIndexPreset } from "./pip-index";
import { resourceInputErrors } from "./deployment-inputs";

/**
 * Publish workspace for one repository MCP. Selecting a service card opens this
 * modal instead of expanding a panel underneath the roster: the roster keeps a
 * stable height and the publication settings appear in the same 880×620 box as
 * the build / deployment log dialogs.
 */
const ENVIRONMENT_NAME = /^[A-Za-z_][A-Za-z0-9_]*$/;

export function McpPublishDialog({ mcp, pipIndexPreset, setPipIndexPreset, mcpIdDraft, setMcpIdDraft, deployTag, setDeployTag, deployCpus, setDeployCpus, deployMemory, setDeployMemory, deployVolumeSizes, setDeployVolumeSizes, envOverrides, setEnvOverrides, invalidVolumeSizeNames, build, deploy, oneClick, busy, syncedAt, onClose }: {
  mcp: CatalogMcp;
  pipIndexPreset: PipIndexPreset | "";
  setPipIndexPreset: (preset: PipIndexPreset | "") => void;
  mcpIdDraft: string;
  setMcpIdDraft: (id: string) => void;
  deployTag: string;
  setDeployTag: (tag: string) => void;
  deployCpus: string;
  setDeployCpus: (value: string) => void;
  deployMemory: string;
  setDeployMemory: (value: string) => void;
  deployVolumeSizes: Record<string, string>;
  setDeployVolumeSizes: (value: Record<string, string>) => void;
  envOverrides: DeploymentEnvOverrides;
  setEnvOverrides: (value: DeploymentEnvOverrides) => void;
  /** Volumes whose entered size is not a Kubernetes quantity; parsed by the caller. */
  invalidVolumeSizeNames: string[];
  build: () => void;
  deploy: () => void;
  oneClick: () => void;
  busy: boolean;
  syncedAt?: string;
  onClose: () => void;
}) {
  const idChanged = Boolean(mcpIdDraft.trim() && mcpIdDraft.trim() !== mcp.id);
  const declaredResources = mcp.runtime?.docker?.resources;
  // A declared volume is either a bare mount path (legacy) or {path, size}; the
  // publish form needs the name and, when declared, the size as a placeholder.
  const declaredVolumes = useMemo(() => Object.entries(mcp.runtime?.docker?.volumes ?? {})
    .map(([name, spec]) => ({ name, size: typeof spec === "string" ? undefined : spec.size })), [mcp]);
  const multiEndpoint = Boolean(mcp.endpoints?.length);
  const declaredEnv = mcp.runtime?.env ?? {};
  const [valuesVisible, setValuesVisible] = useState(true);
  const [newVariable, setNewVariable] = useState("");
  const environmentNames = useMemo(() => [...new Set([...Object.keys(declaredEnv), ...Object.keys(envOverrides)])].sort(), [declaredEnv, envOverrides]);
  const environmentValid = Object.values(envOverrides).every((override) => override.kind !== "secret" || Boolean(override.secretRef.trim()));
  // The caller parses the same state and refuses to submit; here it only has to
  // be visible next to the field that is wrong.
  const volumeSizesValid = invalidVolumeSizeNames.length === 0;
  const resourceErrors = resourceInputErrors(deployCpus, deployMemory);
  const resourcesValid = !resourceErrors.cpus && !resourceErrors.memory;
  const selectedIndex = PIP_INDEX_PRESETS.find((preset) => preset.id === pipIndexPreset);
  const projectIndex = mcp.build?.buildArgs?.PIP_INDEX_URL;

  const setOverride = (name: string, override: DeploymentEnvOverrides[string]) => setEnvOverrides({ ...envOverrides, [name]: override });
  const restoreVariable = (name: string) => {
    const next = { ...envOverrides };
    delete next[name];
    setEnvOverrides(next);
  };
  const addVariable = () => {
    const name = newVariable.trim();
    if (!ENVIRONMENT_NAME.test(name) || environmentNames.includes(name)) return;
    setOverride(name, { kind: "literal", value: "" });
    setNewVariable("");
  };

  return <FormDialog
    open
    onClose={onClose}
    icon={Rocket}
    eyebrow={<>构建与部署 · {mcp.subdir || "仓库根目录"}</>}
    title={<span className="flex min-w-0 items-center gap-2"><span className="truncate">{mcp.displayName}</span><StatePill tone={mcp.dockerfilePresent ? "success" : "danger"}>{mcp.dockerfilePresent ? "可构建" : "配置不完整"}</StatePill></span>}
    description={multiEndpoint ? `一次部署将注册 ${mcp.endpoints?.length} 个独立网关端点。` : "使用仓库声明的默认配置构建镜像并部署到运行环境。"}
    closeLabel="关闭构建与部署设置"
    panelClassName={LOG_DIALOG_PANEL_CLASS}
    footer={<>
      <span className="mr-auto hidden text-xs text-muted sm:block">构建和部署任务在弹窗关闭后仍会继续执行。</span>
      <button className="secondary-button" onClick={build} disabled={busy || !mcp.dockerfilePresent}><Hammer aria-hidden="true" size={15} />仅构建</button>
      <button className="secondary-button" onClick={deploy} disabled={busy || !deployTag.trim() || !environmentValid || !volumeSizesValid || !resourcesValid} title={!deployTag.trim() ? "请先填写已有镜像 Tag" : !environmentValid ? "请填写完整的 Secret 引用" : !volumeSizesValid ? "请修正卷容量格式" : !resourcesValid ? "请修正 CPU 或内存配置" : undefined}><Rocket aria-hidden="true" size={15} />部署已有镜像</button>
      <button className="primary-button min-w-32" onClick={oneClick} disabled={busy || !mcp.dockerfilePresent || !environmentValid || !volumeSizesValid || !resourcesValid} title={!environmentValid ? "请填写完整的 Secret 引用" : !volumeSizesValid ? "请修正卷容量格式" : !resourcesValid ? "请修正 CPU 或内存配置" : "构建当前源码并部署"}><Zap aria-hidden="true" size={15} />构建并部署</button>
    </>}
  >
          <div className="rounded-ui border border-border-subtle bg-surface-subtle px-4 py-3">
            <div className="flex flex-wrap gap-x-5 gap-y-2 text-xs text-copy">
              {mcp.imageRepository && <span className="flex items-center gap-1.5"><Container size={14} /><span className="break-all font-mono">{mcp.imageRepository}</span></span>}
              <span>端口 {mcp.runtime?.port ?? "—"}</span>
              <span>健康检查 {mcp.runtime?.healthPath ?? "/health"}</span>
              <span>MCP 路径 {mcp.runtime?.endpoints?.length ? `${mcp.runtime.endpoints.length} 个端点` : mcp.runtime?.mcpPath ?? "/mcp"}</span>
              <span>构建上下文 {mcp.build?.context ?? "."}</span>
            </div>
            {syncedAt && <p className="mt-2 text-xs text-muted">源码更新于 {new Date(syncedAt).toLocaleString()}</p>}
            <p className="mt-2 text-xs text-muted">仅构建和构建并部署锁定当前源码 <code className="font-mono text-ink" title={mcp.commit}>{mcp.commit.slice(0, 12)}</code>；部署已有镜像使用该镜像的构建清单和运行配置。</p>
          </div>

          <section className="mt-5 rounded-ui border border-border-subtle bg-surface px-4 py-4">
            <div className="flex flex-wrap items-start justify-between gap-4">
              <div>
                <div className="flex items-center gap-2 text-[13px] font-medium text-ink"><Hammer size={15} />构建依赖源</div>
                <p className="mt-1 text-xs text-muted">仅影响本次构建；部署已有镜像不使用此设置。</p>
              </div>
              <select className="form-field__control w-full sm:w-64" aria-label="选择 PyPI 构建依赖源" value={pipIndexPreset} onChange={(event) => setPipIndexPreset(event.target.value as PipIndexPreset | "")}>
                <option value="">跟随项目配置</option>
                {PIP_INDEX_PRESETS.map((preset) => <option key={preset.id} value={preset.id}>{preset.label}</option>)}
              </select>
            </div>
            <p className="mt-2 break-all text-xs leading-5 text-muted">{selectedIndex ? `本次使用 ${selectedIndex.url}` : projectIndex ? `项目配置 ${projectIndex}` : "项目未配置时使用平台 PIP_INDEX_URL，未设置则使用清华 PyPI 镜像源"}。构建时会在每个 FROM 后注入 ENV PIP_INDEX_URL，无需修改仓库中的 Dockerfile。</p>
          </section>

          <section className="mt-5">
            <div className="flex items-center gap-2 text-[13px] font-medium text-ink"><Settings2 size={15} />高级部署设置</div>
            <div className="mt-3 grid grid-cols-1 gap-4 sm:grid-cols-2">
              <TextField label="MCP ID（部署 / 路由 ID）" hint={multiEndpoint ? `多端点 MCP 固定为 ${mcp.id}` : idChanged ? `将部署为 ${mcpIdDraft.trim()}` : `默认来自 mcp.yaml：${mcp.id}`} value={mcpIdDraft} onChange={(event) => setMcpIdDraft(event.target.value)} placeholder={mcp.id} disabled={multiEndpoint} spellCheck={false} />
              <TextField label="已有镜像 Tag" hint="仅支持平台成功构建的 Tag；找不到构建清单时不会部署。上方配置展示的是当前源码。" value={deployTag} onChange={(event) => setDeployTag(event.target.value)} placeholder="填写构建列表中的 Tag" spellCheck={false} />
              <TextField label="CPU 核数" error={resourceErrors.cpus} hint="留空使用 mcp.yaml 声明值或平台默认。" value={deployCpus} onChange={(event) => setDeployCpus(event.target.value)} placeholder={declaredResources?.cpus ? String(declaredResources.cpus) : "1"} inputMode="decimal" spellCheck={false} />
              <TextField label="内存上限" error={resourceErrors.memory} hint="留空使用默认；格式如 512m / 2g。" value={deployMemory} onChange={(event) => setDeployMemory(event.target.value)} placeholder={declaredResources?.memory ?? "512m"} spellCheck={false} />
            </div>
            {declaredVolumes.length > 0 && <div className="mt-3 grid grid-cols-1 gap-4 sm:grid-cols-2">
              {declaredVolumes.map((volume) => <TextField key={volume.name} label={`卷 ${volume.name} 容量`} hint={volume.size ? `mcp.yaml 声明 ${volume.size}；留空则用它。` : "留空使用平台默认。格式如 5Gi / 500Mi。"}
                value={deployVolumeSizes[volume.name] ?? ""} onChange={(event) => setDeployVolumeSizes({ ...deployVolumeSizes, [volume.name]: event.target.value })} placeholder={volume.size ?? "1Gi"} spellCheck={false}
                error={invalidVolumeSizeNames.includes(volume.name) ? "容量格式不合法：需要 Kubernetes 容量值，如 5Gi / 500Mi；留空则用声明的值或平台默认。" : undefined}
              />)}
            </div>}
          </section>

          <section className="mt-5 border-t border-border-subtle pt-5">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div><div className="text-[13px] font-medium text-ink">环境变量</div><p className="mt-1 text-xs text-muted">仓库声明 {Object.keys(declaredEnv).length} · 部署覆盖 {Object.keys(envOverrides).length} · 最终注入 {environmentNames.filter((name) => envOverrides[name]?.kind !== "remove").length}</p></div>
              <button className="secondary-button compact" type="button" onClick={() => setValuesVisible((visible) => !visible)}>{valuesVisible ? <EyeOff size={14} /> : <Eye size={14} />}{valuesVisible ? "隐藏值" : "显示值"}</button>
            </div>

            <div className="mt-3 overflow-hidden rounded-ui border border-border-subtle bg-surface">
              {environmentNames.length === 0 && <div className="px-4 py-5 text-center text-xs text-muted">mcp.yaml 没有声明环境变量，可在下面新增部署变量。</div>}
              {environmentNames.map((name) => {
                const declared = declaredEnv[name];
                const override = envOverrides[name];
                const removed = override?.kind === "remove";
                const kind = override?.kind === "secret" ? "secret" : "literal";
                const value = override?.kind === "literal" ? override.value : override?.kind === "secret" ? override.secretRef : declared ?? "";
                const source = override ? override.kind === "remove" ? "本次移除" : override.kind === "secret" ? "Secret" : "部署覆盖" : "mcp.yaml";
                return <div key={name} className="grid grid-cols-[minmax(140px,0.6fr)_110px_minmax(180px,1fr)_auto] items-center gap-2 border-t border-border-subtle px-3 py-2.5 first:border-t-0 max-sm:grid-cols-1">
                  <div className="min-w-0"><strong className="block break-all font-mono text-xs font-medium text-ink">{name}</strong><span className="break-all text-[10px] text-muted">{source}{valuesVisible && override && declared !== undefined && override.kind !== "remove" ? ` · 默认 ${declared}` : ""}</span></div>
                  {removed ? <span className="text-xs text-muted">不注入</span> : <select aria-label={`${name} 值类型`} className="h-9 rounded-control border border-border bg-surface px-2 text-xs text-ink" value={kind} onChange={(event) => setOverride(name, event.target.value === "secret" ? { kind: "secret", secretRef: "" } : { kind: "literal", value })}><option value="literal">普通值</option><option value="secret">Secret 引用</option></select>}
                  {removed ? <span className="text-xs text-muted">该变量不会传入容器</span> : <input aria-label={`${name} ${kind === "secret" ? "Secret 引用" : "变量值"}`} className="h-9 min-w-0 rounded-control border border-border bg-surface px-3 font-mono text-xs text-ink outline-none focus:border-border-strong focus:ring-2 focus:ring-accent/30" type={valuesVisible ? "text" : "password"} value={value} placeholder={kind === "secret" ? "env:NAME / file:/path / secret-name" : "变量值"} onChange={(event) => setOverride(name, kind === "secret" ? { kind: "secret", secretRef: event.target.value } : { kind: "literal", value: event.target.value })} spellCheck={false} />}
                  <div className="flex justify-end gap-1">
                    {override && <button className="icon-button compact" type="button" onClick={() => restoreVariable(name)} title={declared !== undefined ? "恢复 mcp.yaml 声明" : "删除变量"} aria-label={declared !== undefined ? `恢复 ${name}` : `删除 ${name}`}>{declared !== undefined ? <RotateCcw size={14} /> : <Trash2 size={14} />}</button>}
                    {!removed && declared !== undefined && <button className="icon-button compact" type="button" onClick={() => setOverride(name, { kind: "remove" })} title="本次部署不注入" aria-label={`移除 ${name}`}><Trash2 size={14} /></button>}
                  </div>
                </div>;
              })}
            </div>

            <div className="mt-3 flex gap-2">
              <input aria-label="新增环境变量名" className="h-9 min-w-0 flex-1 rounded-control border border-border bg-surface px-3 font-mono text-xs text-ink outline-none focus:border-border-strong focus:ring-2 focus:ring-accent/30" value={newVariable} onChange={(event) => setNewVariable(event.target.value)} onKeyDown={(event) => { if (event.key === "Enter") { event.preventDefault(); addVariable(); } }} placeholder="新增变量名，例如 LOG_LEVEL" spellCheck={false} />
              <button className="secondary-button compact" type="button" onClick={addVariable} disabled={!ENVIRONMENT_NAME.test(newVariable.trim()) || environmentNames.includes(newVariable.trim())}><Plus size={14} />新增</button>
            </div>
            {newVariable && !ENVIRONMENT_NAME.test(newVariable.trim()) && <p className="mt-2 text-xs text-danger">变量名必须以字母或下划线开头，只能包含字母、数字和下划线。</p>}
            {!environmentValid && <p className="mt-2 text-xs text-danger">Secret 引用不能为空。</p>}
            <p className="mt-2 text-xs leading-5 text-muted">普通值会保存到部署记录；Secret 只保存引用，真实值由平台在启动容器前解析。</p>
          </section>
  </FormDialog>;
}
