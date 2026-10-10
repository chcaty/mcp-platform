import { useMemo } from "react";
import createClient from "openapi-fetch";
import type { paths } from "./generated/manager-api";

/** Header used only by Manager playground routes to simulate an MCP caller. */
export const PLAYGROUND_AUTHORIZATION_HEADER = "x-mcp-playground-authorization";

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
      const error = result.error as { error?: string } | undefined;
      throw new Error(error?.error ?? `请求失败（${result.response.status}）`);
    }
    return result.data as T;
  };
}

export type ApiClient = <T>(path: string, options?: RequestInit) => Promise<T>;

/** Stable management API client. Playground identity is intentionally separate. */
export function useApi(): ApiClient {
  return useMemo(() => createApiClient(), []);
}
