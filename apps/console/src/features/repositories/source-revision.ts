import type { BuildJob, CatalogMcp, Deployment, RepositoryRuntime } from "../../model";
import { buildImageRefs } from "./build-image-refs";

export type SourceRevisionState = "current" | "outdated" | "unknown";

/**
 * Compare a build with the current source at MCP granularity. New records use
 * the content fingerprint; commit equality is retained only as a safe legacy
 * fallback. Different repository commits without fingerprints are unknown,
 * because another service or a README may have been the only thing changed.
 */
export function sourceRevisionState(mcp: CatalogMcp | undefined, build: BuildJob | undefined): SourceRevisionState {
  if (!mcp || !build || build.phase !== "done") return "unknown";
  if (mcp.sourceRevision && build.sourceRevision) return mcp.sourceRevision === build.sourceRevision ? "current" : "outdated";
  if (mcp.commit && build.commit === mcp.commit) return "current";
  return "unknown";
}

/** Bounded compatibility projection for Managers without the summary API. */
export function legacyRepositorySummary(mcps: CatalogMcp[], builds: BuildJob[], deployments: Deployment[]): RepositoryRuntime["summary"] {
  const sources = new Map(mcps.map((mcp) => [mcp.id, mcp]));
  const currentBuilds = new Set(builds.filter((job) => sourceRevisionState(sources.get(job.mcpId), job) === "current").map((job) => job.mcpId));
  const artifacts = new Map<string, BuildJob>();
  for (const job of builds) {
    if (job.phase !== "done") continue;
    for (const image of buildImageRefs(job)) {
      const key = `${job.mcpId}\0${image}`;
      if (!artifacts.has(key)) artifacts.set(key, job);
    }
  }
  const current = new Set<string>(); const outdated = new Set<string>(); const unknown = new Set<string>();
  for (const item of deployments) {
    if (item.state === "stopped" || item.state === "error") continue;
    const job = artifacts.get(`${item.mcpId}\0${item.image}`);
    const state = sourceRevisionState(sources.get(item.mcpId), job);
    (state === "current" ? current : state === "outdated" ? outdated : unknown).add(item.mcpId);
  }
  return { currentBuilds: currentBuilds.size, currentDeployments: current.size, outdatedDeployments: outdated.size, unknownDeployments: unknown.size };
}
