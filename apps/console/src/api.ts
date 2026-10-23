import { useMemo } from "react";
import createClient from "openapi-fetch";
import type { paths } from "./generated/manager-api";

/** Header used only by Manager playground routes to simulate an MCP caller. */
export const PLAYGROUND_AUTHORIZATION_HEADER = "x-mcp-playground-authorization";

/** Preserve transport diagnostics so callers can distinguish missing from denied/failed. */
export class ApiError extends Error {
  constructor(message: string, readonly status: number, readonly code?: string, readonly requestId?: string,
    readonly details?: Record<string, unknown>) {
    super(message);
    this.name = "ApiError";
  }
}

export function apiErrorMessage(reason: unknown): string {
  if (!(reason instanceof ApiError)) return reason instanceof Error ? reason.message : String(reason);
  const details = [`HTTP ${reason.status}`, reason.code, reason.requestId && `requestId: ${reason.requestId}`].filter(Boolean);
  return `${reason.message}（${details.join(" · ")}）`;
}

/** Lightweight JSON API client, optionally bound to one explicit auth header. */
export function createApiClient(token = "", fetchImpl: typeof fetch = fetch, baseUrl = "/api",
  authorizationHeader = "authorization") {
  const client = createClient<paths>({
    baseUrl,
    headers: token ? { [authorizationHeader]: `Bearer ${token}` } : undefined,
    fetch: fetchImpl,
  });
  return async function api<T>(path: string, options: RequestInit = {}): Promise<T> {
    const method = (options.method ?? "GET").toUpperCase();
    const body = typeof options.body === "string" ? JSON.parse(options.body) : options.body;
    const result = await client.request(method as never, path.replace(/^\/api/, "") as never, {
      ...(body === undefined ? {} : { body }),
      ...(options.headers ? { headers: options.headers as HeadersInit } : {}),
      ...(options.signal ? { signal: options.signal } : {}),
    } as never);
    if (!result.response.ok) {
      if (result.response.status === 401 && typeof window !== "undefined") {
        window.dispatchEvent(new Event("mcp-platform-auth-changed"));
      }
      const rawError: unknown = result.error;
      const error = rawError && typeof rawError === "object" && !Array.isArray(rawError)
        ? rawError as Record<string, unknown> : undefined;
      throw new ApiError(typeof error?.error === "string" ? error.error : `请求失败（${result.response.status}）`, result.response.status,
        typeof error?.code === "string" ? error.code : undefined,
        typeof error?.requestId === "string" ? error.requestId : result.response.headers.get("x-request-id") ?? undefined,
        error);
    }
    return result.data as T;
  };
}

export type ApiClient = <T>(path: string, options?: RequestInit) => Promise<T>;

/** Stable management API client. Playground identity is intentionally separate. */
export function useApi(): ApiClient {
  return useMemo(() => createApiClient(), []);
}
