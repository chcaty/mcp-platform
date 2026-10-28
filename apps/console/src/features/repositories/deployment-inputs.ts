import type { CatalogMcp, DeploymentEnvOverrides } from "../../model";

const MEMORY_PATTERN = /^\d+(\.\d+)?[kmg]$/i;

/** Keep invalid user input visible instead of silently replacing it with defaults. */
export function resourceInputErrors(cpus: string, memory: string): { cpus?: string; memory?: string } {
  const errors: { cpus?: string; memory?: string } = {};
  if (cpus.trim() && (!Number.isFinite(Number(cpus)) || Number(cpus) <= 0)) {
    errors.cpus = "CPU 核数必须是大于 0 的数字，例如 0.5 或 2。";
  }
  if (memory.trim() && (!MEMORY_PATTERN.test(memory.trim()) || Number(memory.trim().slice(0, -1)) <= 0)) {
    errors.memory = "内存格式不合法，请填写大于 0 的容量，例如 512m 或 2g。";
  }
  return errors;
}

/**
 * Parse deploy-time resource inputs into a resources override object. Returns
 * undefined when both fields are blank (no override, mcp.yaml/defaults apply).
 * Invalid memory is coerced to undefined with the caller responsible for UI.
 */
export function parseResources(cpus: string, memory: string): { cpus?: number; memory?: string } | undefined {
  const cpuNumber = cpus.trim() ? Number(cpus.trim()) : NaN;
  const mem = memory.trim().toLowerCase();
  const hasCpus = Number.isFinite(cpuNumber) && cpuNumber > 0;
  const hasMemory = mem.length > 0 && MEMORY_PATTERN.test(mem);
  if (!hasCpus && !hasMemory) return undefined;
  const resources: { cpus?: number; memory?: string } = {};
  if (hasCpus) resources.cpus = cpuNumber;
  if (hasMemory) resources.memory = mem;
  return resources;
}

/** Kubernetes storage quantity accepted for a per-volume size override. */
const STORAGE_PATTERN = /^\d+(\.\d+)?(Ki|Mi|Gi|Ti|Pi|Ei|k|M|G|T|P|E)?$/;

/**
 * Parse per-volume size inputs into a deploy-time override. Blank fields are
 * dropped (the declared size or the platform default applies); an invalid value
 * is dropped as well, but its volume is listed in `invalid` so the caller can
 * refuse to deploy on a silent fallback to the default.
 */
export function parseVolumeSizes(values: Record<string, string>): { sizes?: Record<string, string>; invalid: string[] } {
  const volumeSizes: Record<string, string> = {};
  const invalid: string[] = [];
  for (const [name, value] of Object.entries(values)) {
    const size = value.trim();
    if (!size) continue;
    if (STORAGE_PATTERN.test(size)) volumeSizes[name] = size;
    else invalid.push(name);
  }
  return { sizes: Object.keys(volumeSizes).length ? volumeSizes : undefined, invalid };
}

/** Names whose entered size is not a Kubernetes storage quantity. */
export function invalidVolumeSizes(values: Record<string, string>): string[] {
  return parseVolumeSizes(values).invalid;
}

/**
 * Seed the size inputs from an already deployed runtime spec. A volume is either
 * a bare mount path (legacy) or {path, size}, so only the sized form contributes
 * a prefill; the rest keep the platform default as their placeholder.
 */
export function deployedVolumeSizes(volumes: Record<string, string | { path: string; size?: string }> | undefined): Record<string, string> {
  const sizes: Record<string, string> = {};
  for (const [name, spec] of Object.entries(volumes ?? {})) {
    if (typeof spec !== "string" && spec.size) sizes[name] = spec.size;
  }
  return sizes;
}

type DeploymentInput = {
  mcp: Pick<CatalogMcp, "id" | "endpoints">;
  activeDeployId: string;
  cpus: string;
  memory: string;
  volumeSizes: Record<string, string>;
  envOverrides: DeploymentEnvOverrides;
};

/** Build the shared deploy and pipeline overrides after validating volume sizes. */
export function deploymentOverrides(input: DeploymentInput) {
  const parsed = parseVolumeSizes(input.volumeSizes);
  const id = !input.mcp.endpoints?.length && input.activeDeployId !== input.mcp.id ? input.activeDeployId : undefined;
  const resources = parseResources(input.cpus, input.memory);
  return {
    invalidVolumeSizes: parsed.invalid,
    overrides: {
      ...(id ? { id } : {}),
      ...(resources ? { resources } : {}),
      ...(parsed.sizes ? { volumeSizes: parsed.sizes } : {}),
      ...(Object.keys(input.envOverrides).length ? { envOverrides: input.envOverrides } : {}),
    },
  };
}
