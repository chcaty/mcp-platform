import { describe, expect, it } from "vitest";
import type { BuildJob } from "../../../src/model";
import { buildImageRefs } from "../../../src/features/repositories/build-image-refs";

describe("build image references", () => {
  it("matches both the published tag and digest-pinned deployment", () => {
    const job = { imageRepository: "registry/reports", tag: "v2", digest: `sha256:${"a".repeat(64)}` } as BuildJob;
    expect(buildImageRefs(job)).toEqual([`registry/reports:v2`, `registry/reports@${job.digest}`]);
  });
});
