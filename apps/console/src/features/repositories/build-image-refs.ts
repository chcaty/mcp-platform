import type { BuildJob } from "../../model";

/** Deployments are pinned by digest; older records may still contain a tag. */
export function buildImageRefs(job: BuildJob): string[] {
  return [`${job.imageRepository}:${job.tag}`,
    ...(job.digest ? [`${job.imageRepository}@${job.digest}`] : [])];
}

/** Keep the first successful build for each MCP/artifact; histories are newest first. */
export function indexBuildImages(builds: BuildJob[]): Map<string, Map<string, BuildJob>> {
  const services = new Map<string, Map<string, BuildJob>>();
  for (const job of builds) {
    if (job.phase !== "done") continue;
    const images = services.get(job.mcpId) ?? new Map<string, BuildJob>();
    services.set(job.mcpId, images);
    for (const image of buildImageRefs(job)) {
      if (!images.has(image)) images.set(image, job);
    }
  }
  return services;
}
