import type { Deployment } from "../../model";

let operationSequence = 0;

/** Client identity is separate from the reused deployment entity ID. */
export interface DeploymentWatch {
  kind: "deploy";
  id: string;
  title: string;
  operation: { id: string; completion: Promise<Deployment> };
}

export function createDeploymentWatch(id: string, title: string, completion: Promise<Deployment>): DeploymentWatch {
  return { kind: "deploy", id, title, operation: { id: `deployment-${++operationSequence}`, completion } };
}

/** An accepted POST result is the version floor for later observations. */
export function isAcceptedDeploymentVersion(candidate: Deployment, accepted: Deployment): boolean {
  if (candidate.id !== accepted.id || candidate.image !== accepted.image) return false;
  if (candidate.updatedAt === accepted.updatedAt) return true;
  const candidateTime = Date.parse(candidate.updatedAt ?? "");
  const acceptedTime = Date.parse(accepted.updatedAt ?? "");
  return Number.isFinite(candidateTime) && Number.isFinite(acceptedTime) && candidateTime > acceptedTime;
}
