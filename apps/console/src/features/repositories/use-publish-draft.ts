import { useEffect, useRef, useState } from "react";
import { apiErrorMessage } from "../../api";
import type { ApiClient, CatalogMcp, Deployment, DeploymentEnvOverrides, RepositoryRuntime } from "../../model";
import { createSelectionRequests } from "../../lib/selection-requests";
import { deployedVolumeSizes } from "./deployment-inputs";
import type { PipIndexPreset } from "./pip-index";

/** Keeps a publish draft bound to the selected repository and source revision. */
export function usePublishDraft({ api, repoId, repoMcps, overview, setError }: {
  api: ApiClient;
  repoId?: string;
  repoMcps: CatalogMcp[];
  overview?: RepositoryRuntime;
  setError: (message?: string) => void;
}) {
  const [selectedMcpId, setSelectedMcpId] = useState<string>();
  const [mcpIdDraft, setMcpIdDraft] = useState("");
  const [publishOpen, setPublishOpen] = useState(false);
  const [pipIndexPreset, setPipIndexPreset] = useState<PipIndexPreset | "">("");
  const [publishMcp, setPublishMcp] = useState<CatalogMcp>();
  const [publishLoading, setPublishLoading] = useState(false);
  const publishRequests = useRef(createSelectionRequests());
  const publishController = useRef<AbortController | undefined>(undefined);

  const [deployTag, setDeployTag] = useState("");
  const [deployCpus, setDeployCpus] = useState("");
  const [deployMemory, setDeployMemory] = useState("");
  const [deployVolumeSizes, setDeployVolumeSizes] = useState<Record<string, string>>({});
  const [deployEnvOverrides, setDeployEnvOverrides] = useState<DeploymentEnvOverrides>({});

  const selection = useRef({ repoMcps, overview });
  selection.current = { repoMcps, overview };
  const activeDeployId = mcpIdDraft.trim() || publishMcp?.id || "";

  const openPublish = async (mcp: CatalogMcp, tag?: string) => {
    if (!repoId || !overview) return;
    publishController.current?.abort();
    const controller = new AbortController();
    publishController.current = controller;
    publishRequests.current.select(`${repoId}:${mcp.id}`);
    const isCurrent = publishRequests.current.begin();
    setSelectedMcpId(mcp.id);
    setPublishLoading(true);
    setError(undefined);
    try {
      // A bounded history page cannot prove that no older/custom-ID instance
      // exists. Resolve this service before prefilling resource/env settings.
      const instances = await api<Deployment[]>(`/api/deployments?repoId=${encodeURIComponent(repoId)}&mcpId=${encodeURIComponent(mcp.id)}&current=true`, { signal: controller.signal });
      if (!isCurrent()) return;
      const { repoMcps: currentMcps, overview: currentRuntime } = selection.current;
      if (!currentMcps.some((item) => item.id === mcp.id && item.repoId === repoId && item.commit === mcp.commit && item.sourceRevision === mcp.sourceRevision)) {
        setError("仓库源码在读取部署配置期间发生变化，请重新打开构建与部署设置。");
        return;
      }
      if (instances.some((item) => item.repoId !== repoId || item.mcpId !== mcp.id)) throw new Error("部署配置查询返回了其他服务的记录，请刷新后重试。");
      const previous = instances[0];
      setPipIndexPreset("");
      setMcpIdDraft(previous?.id ?? mcp.id);
      setDeployCpus(previous?.runtime?.docker?.resources?.cpus ? String(previous.runtime.docker.resources.cpus) : "");
      setDeployMemory(previous?.runtime?.docker?.resources?.memory ?? "");
      setDeployVolumeSizes(deployedVolumeSizes(previous?.runtime?.docker?.volumes));
      setDeployEnvOverrides(structuredClone(previous?.envOverrides ?? {}));
      // Catalog and runtime are independent queries and can refresh in either order.
      const currentTag = currentRuntime?.sourceCommit === mcp.commit
        ? currentRuntime.services.find((service) => service.mcpId === mcp.id)?.currentBuild?.tag : undefined;
      setDeployTag(tag ?? currentTag ?? "");
      setPublishMcp(mcp);
      setPublishOpen(true);
    } catch (reason) {
      if (isCurrent()) setError(`无法读取现有部署配置：${apiErrorMessage(reason)}`);
    } finally {
      if (isCurrent()) setPublishLoading(false);
    }
  };

  useEffect(() => {
    setPublishOpen(false);
    setPublishMcp(undefined);
    setPublishLoading(false);
    return () => {
      publishRequests.current.invalidate();
      publishController.current?.abort();
    };
  }, [repoId]);
  useEffect(() => {
    if (publishOpen && !repoMcps.some((mcp) => mcp.id === selectedMcpId)) setPublishOpen(false);
  }, [publishOpen, repoMcps, selectedMcpId]);

  return { selectedMcpId, openPublish, publishOpen, setPublishOpen, publishMcp, publishLoading,
    pipIndexPreset, setPipIndexPreset, mcpIdDraft, setMcpIdDraft, activeDeployId,
    deployTag, setDeployTag, deployCpus, setDeployCpus, deployMemory, setDeployMemory,
    deployVolumeSizes, setDeployVolumeSizes, deployEnvOverrides, setDeployEnvOverrides };
}
