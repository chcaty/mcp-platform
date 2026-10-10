import type { BuildJob, CatalogMcp } from "../../model";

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
