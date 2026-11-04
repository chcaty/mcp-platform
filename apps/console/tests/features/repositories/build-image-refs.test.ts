import { describe, expect, it } from "vitest";
import type { BuildJob } from "../../../src/model";
import { buildImageRefs, indexBuildImages } from "../../../src/features/repositories/build-image-refs";

describe("build image references", () => {
  it("matches both the published tag and digest-pinned deployment", () => {
    const job = { imageRepository: "registry/reports", tag: "v2", digest: `sha256:${"a".repeat(64)}` } as BuildJob;
    expect(buildImageRefs(job)).toEqual([`registry/reports:v2`, `registry/reports@${job.digest}`]);
  });

  it("keeps artifacts scoped to their MCP and prefers the newest successful build", () => {
    const newest: BuildJob = { id: "new", repoId: "repo", mcpId: "first", phase: "done", ref: "main",
      imageRepository: "shared", tag: "v2", digest: "sha256:current", createdAt: "2026-11-04T00:00:00Z" };
    const second = { ...newest, id: "second", mcpId: "second" };
    const older = { ...newest, id: "old", digest: "sha256:old" };
    const failed: BuildJob = { ...newest, id: "failed", phase: "failed" };
    const artifacts = indexBuildImages([failed, newest, second, older]);
    expect(artifacts.get("first")?.get("shared:v2")).toBe(newest);
    expect(artifacts.get("second")?.get("shared:v2")).toBe(second);
    expect(artifacts.get("first")?.get("shared@sha256:current")).toBe(newest);
    expect(artifacts.get("first")?.get("shared@sha256:old")).toBe(older);
  });
});
