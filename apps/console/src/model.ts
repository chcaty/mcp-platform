import type { components } from "./generated/manager-api";

export type Tool = components["schemas"]["ToolDescriptor"];
export type Resource = components["schemas"]["ResourceDescriptor"];
export type ResourceTemplate = components["schemas"]["ResourceTemplateDescriptor"];
export type Prompt = components["schemas"]["PromptDescriptor"];

export type DownstreamAuthentication = components["schemas"]["DownstreamAuthentication"];

export type ServerConfig = {
  displayName: string;
  transport: "stdio" | "http";
  enabled: boolean;
  expose: boolean;
  command?: string;
  url?: string;
  authentication?: DownstreamAuthentication;
};

export type PlaygroundFileInput = components["schemas"]["PlaygroundFileInput"];
export type ServerPlaygroundConfig = components["schemas"]["ServerPlaygroundConfig"];

/** A user-registered external HTTP MCP service (not deployed by this platform).
 *  Header values may be literal strings or `secret:<secretRef>` references. */
export type HttpServerConfig = components["schemas"]["HttpServerConfig"];

export type ExternalServerEntry = components["schemas"]["ExternalServerEntry"];

export type McpCacheHint = components["schemas"]["McpCacheHint"];
export type McpProtocolDiagnostics = components["schemas"]["McpProtocolDiagnostics"];
export type McpServiceCheckReport = components["schemas"]["McpServiceCheckReport"];
export type McpConformanceReport = components["schemas"]["McpConformanceReport"];

export type ServerSnapshot = {
  id: string;
  config: ServerConfig;
  status: "connected" | "error" | "disabled";
  error?: string;
  tools: Tool[];
  resources: Resource[];
  resourceTemplates?: ResourceTemplate[];
  prompts: Prompt[];
  protocol?: McpProtocolDiagnostics;
  playground?: ServerPlaygroundConfig;
  catalog?: {
    uid: string;
    originTypes: Array<"repository" | "deployment" | "local" | "external" | "registry" | "unknown">;
    desiredState: "cataloged" | "enabled" | "disabled";
    observedState: "discovered" | "starting" | "connected" | "degraded" | "error" | "disabled" | "stopped";
    conflicts: string[];
    lastSeenAt: string;
    lastConnectedAt?: string;
  };
};

/** What backs a listed server, so removal can clean the right store. */
export type ServerOrigin = "deployment" | "config" | "source" | "unknown";

export type ServerProvenance = {
  id: string;
  origin: ServerOrigin;
  owners: ServerOrigin[];
  running: boolean;
  deployment?: {
    id?: string;
    state: string;
    image?: string;
    repoId?: string;
    mcpId?: string;
    driver?: string;
    containerId?: string;
    internalUrl?: string;
    updatedAt?: string;
    shared?: boolean;
    /**
     * Volume names declared by the deployed runtime snapshot. Empty/absent means
     * the instance has no persistent storage, so the Console must not offer to
     * delete any.
     */
    volumes?: string[];
  };
};

export type ServerDeleteResult = {
  ok: boolean;
  deploymentRemoved?: boolean;
  /** True when the deployment record was forgotten instead of kept as `stopped` history. */
  purged?: boolean;
  error?: string;
};

export type User = {
  subject: string;
  username?: string;
  email?: string;
  wecom_department_ids?: number[];
  departmentId?: number;
  departmentName?: string;
  roles: string[];
  groups: string[];
  /** Effective wildcard manage permission after user/group/role grants. */
  canManage?: boolean;
};

export type { ApiClient } from "./api";

export type ServiceCatalogOrigin = components["schemas"]["McpServiceOrigin"];

export type ServiceCatalogEntry = components["schemas"]["ServiceCatalogEntry"];

export type PlatformMode = {
  mode: "local" | "git";
  detectedBy: "auto" | "explicit";
  localSourcesEnabled: boolean;
  runtimeControlEnabled: boolean;
  /** Repository definitions are owned by MCP_REPOSITORIES_FILE. */
  repositoriesManaged?: boolean;
  capabilities: {
    localSupervisor: boolean;
    sourceDiscovery: boolean;
    repositories: boolean;
    builds: boolean;
    deployments: boolean;
    pipelines: boolean;
    runtimeInfrastructure: boolean;
  };
  /** Public Gateway origin configured by GATEWAY_PUBLIC_BASE_URL. */
  gatewayPublicBaseUrl?: string;
  /**
   * In-cluster Gateway Service base URL, when the Manager knows one. The service
   * page appends `/mcp` to offer a call entry that works inside the cluster.
   */
  gatewayClusterUrl?: string;
};

// Manager HTTP DTOs come from the OpenAPI contract. Keep view-only state in
// this module, but do not hand-copy wire models that the generator already
// exposes or the Console can silently drift from the Manager response.
export type ToolPublicationDraftBinding = components["schemas"]["ToolPublicationDraftBinding"];
export type ToolPublicationBinding = components["schemas"]["ToolPublicationBinding"];
export type ToolPublicationRevision = components["schemas"]["ToolPublicationRevision"];
export type ToolPublication = components["schemas"]["ToolPublication"];

export type JsonSchema = {
  type?: string | string[];
  title?: string;
  description?: string;
  format?: string;
  default?: unknown;
  examples?: unknown[];
  enum?: unknown[];
  properties?: Record<string, JsonSchema>;
  required?: string[];
  additionalProperties?: boolean | JsonSchema;
  items?: JsonSchema;
  allOf?: JsonSchema[];
  anyOf?: JsonSchema[];
  oneOf?: JsonSchema[];
  minimum?: number;
  maximum?: number;
};

// ---- v2: git catalog, image builds and containerized deployments ----

export type RepositoryAuth = components["schemas"]["RepositoryAuth"];
export type RepositorySpec = components["schemas"]["RepositorySpec"];
export type CatalogMcp = components["schemas"]["CatalogMcp"];
export type McpBuildSpec = components["schemas"]["McpBuildSpec"];
export type McpRuntimeSpec = components["schemas"]["McpRuntimeSpec"];
export type DeploymentEnvOverride = components["schemas"]["DeploymentEnvOverride"];
export type DeploymentEnvOverrides = components["schemas"]["DeploymentEnvOverrides"];
export type LocalRuntimeConfig = components["schemas"]["LocalRuntimeConfig"];
export type McpEndpoint = components["schemas"]["McpEndpoint"];

export type SshPublicKeyResult = {
  secretRef: string;
  /** True when the key is the platform auto-generated (persisted) deploy key. */
  managed?: boolean;
  publicKey: string;
};

/** A repository's own deploy key (`/api/repositories/{id}/ssh-key`). */
export type RepositorySshKeyResult = {
  repoId: string;
  /** Server-side path of the private key git pulls with. */
  secretRef: string;
  managed: true;
  /** authorized_keys line to paste into the Git host for this repository. */
  publicKey: string;
  /** True when the call generated a new pair, false when an existing one was reused. */
  created?: boolean;
};

// ---- Settings-page runtime status (gateway nodes / BuildKit / registry) ----

export type InfraGatewayNode = {
  id: string;
  url: string;
  status: "ok" | "error";
  latencyMs?: number;
  error?: string;
};

export type InfraBuildkit = {
  builder: string;
  status: "ok" | "error";
  detail?: string;
  error?: string;
};

/**
 * The registry built MCP images are pushed to, probed at `<host>/v2/`.
 *
 * A registry that answers 401/403 counts as healthy: it is reachable and the
 * push credentials are a separate concern, reported through `detail`.
 */
export type InfraRegistry = {
  host: string;
  url: string;
  status: "ok" | "error";
  latencyMs?: number;
  detail?: string;
  error?: string;
};

export type InfraStatus = {
  gateway: { nodes: InfraGatewayNode[] };
  buildkit: InfraBuildkit;
  /** Absent from Managers that predate the registry probe. */
  registry?: InfraRegistry;
};

export type RepositoryCheckout = components["schemas"]["RepositoryCheckout"];
export type RepositoryView = components["schemas"]["RepositoryView"];

export type BuildPhase = components["schemas"]["BuildPhase"];
export type BuildJob = components["schemas"]["BuildJob"];
export type DeploymentState = components["schemas"]["DeploymentState"];
export type Deployment = components["schemas"]["Deployment"];

export type PipelinePhase = "queued" | "building" | "deploying" | "done" | "failed";

export type Pipeline = {
  id: string;
  repoId: string;
  mcpId: string;
  deployId?: string;
  buildId?: string;
  deploymentId?: string;
  tag?: string;
  /** Resource overrides applied at deploy time (cpus/memory). */
  resources?: { cpus?: number; memory?: string };
  /** PVC size overrides applied at deploy time, keyed by declared volume name. */
  volumeSizes?: Record<string, string>;
  envOverrides?: DeploymentEnvOverrides;
  phase: PipelinePhase;
  createdAt: string;
  finishedAt?: string;
  error?: string;
};
