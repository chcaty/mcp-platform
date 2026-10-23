import type { BuildJob } from "../../model";

/** Deployments are pinned by digest; older records may still contain a tag. */
export function buildImageRefs(job: BuildJob): string[] {
  return [`${job.imageRepository}:${job.tag}`,
    ...(job.digest ? [`${job.imageRepository}@${job.digest}`] : [])];
}
