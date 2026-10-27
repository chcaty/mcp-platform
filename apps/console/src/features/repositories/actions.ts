import type { BuildJob, Deployment, Pipeline } from "../../model";

// Keep rolling upgrades usable against a Manager predating action metadata.
// An explicit server denial always takes precedence over these legacy rules.
export function buildActions(job: BuildJob): NonNullable<BuildJob["actions"]> {
  return job.actions ?? {
    deploy: { allowed: job.phase === "done" && Boolean(job.imageRepository && job.tag) },
    retry: { allowed: job.phase === "failed" || job.phase === "canceled" },
  };
}

export function deploymentActions(item: Deployment) {
  return item.actions ?? {
    retry: { allowed: item.state === "error" || item.state === "unhealthy" },
    rollback: { allowed: Boolean(item.previousImage) && item.state !== "stopped" && item.state !== "starting" },
    remove: { allowed: item.state !== "stopped" },
  };
}

export function pipelineActions(item: Pipeline): NonNullable<Pipeline["actions"]> {
  return item.actions ?? { retry: { allowed: item.phase === "failed" || item.phase === "canceled" } };
}
