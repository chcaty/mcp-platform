/**
 * Reference helper for reading the current user asserted by MCP Platform.
 *
 * Copy this file into a downstream TypeScript MCP project. This file is not a
 * published SDK and performs no authentication. The Gateway attaches the
 * identity resolved by the configured authentication mode to the request.
 */

const USER_CONTEXT_KEY = "com.mcp-platform/user-context";
const REQUEST_ID_KEY = "com.mcp-platform/request-id";

export interface PlatformUser {
  subject: string;
  username?: string;
  email?: string;
  tenantId?: string;
  wecom_department_ids?: number[];
  departmentId?: number;
  departmentName?: string;
  groups: string[];
  roles: string[];
  issuer: string;
  audience: string[];
  expiresAt?: number;
}

export interface McpRequestContextLike {
  mcpReq?: {
    _meta?: Record<string, unknown>;
  };
}

/** Return the verified platform user associated with the current MCP request. */
export function getCurrentUser(ctx: McpRequestContextLike): PlatformUser | undefined {
  const value = ctx.mcpReq?._meta?.[USER_CONTEXT_KEY];
  if (!isRecord(value)) return undefined;

  const subject = requiredString(value.subject);
  const groups = stringArray(value.groups);
  const roles = stringArray(value.roles);
  const issuer = requiredString(value.issuer);
  const audience = stringArray(value.audience);
  if (!subject || !groups || !roles || !issuer || !audience) return undefined;

  return {
    subject,
    ...optionalStringProperty("username", value.username),
    ...optionalStringProperty("email", value.email),
    ...optionalStringProperty("tenantId", value.tenantId),
    ...optionalNumberArrayProperty("wecom_department_ids", value.wecom_department_ids),
    ...optionalIntegerProperty("departmentId", value.departmentId),
    ...optionalStringProperty("departmentName", value.departmentName),
    groups,
    roles,
    issuer,
    audience,
    ...optionalNumberProperty("expiresAt", value.expiresAt),
  };
}

/** Return the platform request ID for log and audit correlation. */
export function getPlatformRequestId(ctx: McpRequestContextLike): string | undefined {
  return requiredString(ctx.mcpReq?._meta?.[REQUEST_ID_KEY]);
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function requiredString(value: unknown): string | undefined {
  return typeof value === "string" && value.length > 0 ? value : undefined;
}

function stringArray(value: unknown): string[] | undefined {
  if (value === null) return [];
  return Array.isArray(value) && value.every((item) => typeof item === "string")
    ? value
    : undefined;
}

function optionalStringProperty<K extends string>(key: K, value: unknown): Partial<Record<K, string>> {
  const parsed = requiredString(value);
  return parsed ? { [key]: parsed } as Record<K, string> : {};
}

function optionalNumberProperty<K extends string>(key: K, value: unknown): Partial<Record<K, number>> {
  return typeof value === "number" && Number.isFinite(value)
    ? { [key]: value } as Record<K, number>
    : {};
}

function optionalIntegerProperty<K extends string>(key: K, value: unknown): Partial<Record<K, number>> {
  return typeof value === "number" && Number.isSafeInteger(value) && value >= 0
    ? { [key]: value } as Record<K, number>
    : {};
}

function optionalNumberArrayProperty<K extends string>(key: K, value: unknown): Partial<Record<K, number[]>> {
  return Array.isArray(value) && value.every((item) => typeof item === "number" && Number.isSafeInteger(item) && item >= 0)
    ? { [key]: value } as Record<K, number[]>
    : {};
}
