import { useEffect, useMemo, useRef, useState } from "react";
import { apiErrorMessage } from "../../api";
import type { ApiClient, BuildJob, CatalogMcp, Deployment, DeploymentEnvOverrides } from "../../model";
import { createSelectionRequests } from "../../lib/selection-requests";
import { deployedVolumeSizes } from "./deployment-inputs";
import type { PipIndexPreset } from "./pip-index";
import { sourceRevisionState } from "./source-revision";

/** Keeps a publish draft bound to the selected repository and source revision. */
export function usePublishDraft({ api, repoId, repoMcps, repoBuilds, currentCommit, setError }: {
  api: ApiClient;
  repoId?: string;
  repoMcps: CatalogMcp[];
  repoBuilds: BuildJob[];
  currentCommit?: string;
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

  const currentCatalog = useRef(repoMcps);
  currentCatalog.current = repoMcps;
  const selectedMcp = repoMcps.find((mcp) => mcp.id === selectedMcpId) ?? repoMcps[0];
  const latestCurrentBuildTag = useMemo(() => repoBuilds.find((job) => job.mcpId === selectedMcp?.id && sourceRevisionState(selectedMcp, job) === "current")?.tag, [repoBuilds, selectedMcp]);
  // The edited deploy id: fall back to the yml-derived MCP id when cleared/changed-back.
  const activeDeployId = mcpIdDraft.trim() || publishMcp?.id || selectedMcp?.id || "";

  const openPublish = async (mcp: CatalogMcp, tag?: string) => {
    if (!repoId) return;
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
      if (!currentCatalog.current.some((item) => item.id === mcp.id && item.repoId === repoId && item.commit === mcp.commit && item.sourceRevision === mcp.sourceRevision)) {
        setError("仓库源码在读取发布配置期间发生变化，请重新打开发布设置。");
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
      setDeployTag(tag ?? repoBuilds.find((job) => job.mcpId === mcp.id && sourceRevisionState(mcp, job) === "current")?.tag ?? "");
      setPublishMcp(mcp);
      setPublishOpen(true);
    } catch (reason) {
      if (isCurrent()) setError(`无法读取现有部署配置：${apiErrorMessage(reason)}`);
    } finally {
      if (isCurrent()) setPublishLoading(false);
    }
  };

  // Follow the selected MCP to set the editable id (default from mcp.yaml).
  useEffect(() => {
    if (selectedMcp?.id && !publishOpen) {
      setMcpIdDraft(selectedMcp.id);
    }
  }, [selectedMcp?.id, publishOpen]);

  useEffect(() => {
    if (!publishOpen) setDeployTag(latestCurrentBuildTag ?? "");
  }, [repoId, selectedMcp?.id, currentCommit, latestCurrentBuildTag, publishOpen]);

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

  return { selectedMcpId: selectedMcp?.id, setSelectedMcpId, selectedMcp, openPublish, publishOpen, setPublishOpen, publishMcp, publishLoading,
    pipIndexPreset, setPipIndexPreset, mcpIdDraft, setMcpIdDraft, activeDeployId,
    deployTag, setDeployTag, deployCpus, setDeployCpus, deployMemory, setDeployMemory,
    deployVolumeSizes, setDeployVolumeSizes, deployEnvOverrides, setDeployEnvOverrides };
}
