import { describe, expect, it, vi } from "vitest";
import { ApiError, createApiClient, PLAYGROUND_AUTHORIZATION_HEADER } from "../../src/api";

describe("generated Manager API transport", () => {
  it("targets the OpenAPI base path and attaches the bearer token", async () => {
    const fetchImpl = vi.fn(async (_request: Request) => new Response(JSON.stringify({ subject: "u1" }), {
      status: 200,
      headers: { "content-type": "application/json" },
    }));
    const api = createApiClient("test-token", fetchImpl as typeof fetch, "http://localhost/api");
    expect(await api<{ subject: string }>("/api/me")).toEqual({ subject: "u1" });
    const request = fetchImpl.mock.calls[0]![0];
    expect(request.url.endsWith("/api/me")).toBe(true);
    expect(request.headers.get("authorization")).toBe("Bearer test-token");
  });

  it("keeps the simulated MCP caller token on the dedicated Playground header", async () => {
    const fetchImpl = vi.fn(async (_request: Request) => new Response(JSON.stringify({ ok: true }), {
      status: 200,
      headers: { "content-type": "application/json" },
    }));
    const api = createApiClient("caller-token", fetchImpl as typeof fetch, "http://localhost/api", PLAYGROUND_AUTHORIZATION_HEADER);
    await api("/api/playground/demo/tools/echo/call", { method: "POST", body: "{}" });
    const request = fetchImpl.mock.calls[0]![0];
    expect(request.headers.get(PLAYGROUND_AUTHORIZATION_HEADER)).toBe("Bearer caller-token");
    expect(request.headers.get("authorization")).toBeNull();
  });

  it("surfaces the Manager error payload", async () => {
    const fetchImpl = vi.fn(async () => new Response(JSON.stringify({ error: "denied" }), {
      status: 403,
      headers: { "content-type": "application/json" },
    }));
    await expect(createApiClient("", fetchImpl as typeof fetch, "http://localhost/api")("/api/me")).rejects.toThrow("denied");
  });
  it.each([403, 500])("preserves HTTP %i structured diagnostics", async (status) => {
    const fetchImpl = vi.fn(async () => new Response(JSON.stringify({ error: "denied", code: "operation_failed", requestId: "body-request" }), {
      status, headers: { "content-type": "application/json", "x-request-id": "header-request" },
    }));
    const failure = await createApiClient("", fetchImpl as typeof fetch, "http://localhost/api")("/api/me").catch((error: unknown) => error);
    expect(failure).toBeInstanceOf(ApiError);
    expect(failure).toMatchObject({ message: "denied", status, code: "operation_failed", requestId: "body-request" });
  });

  it("keeps the response request ID when an older error body has no diagnostics", async () => {
    const fetchImpl = vi.fn(async () => new Response(JSON.stringify({ error: "failed" }), {
      status: 500, headers: { "content-type": "application/json", "x-request-id": "header-request" },
    }));
    await expect(createApiClient("", fetchImpl as typeof fetch, "http://localhost/api")("/api/me")).rejects.toMatchObject({ status: 500, requestId: "header-request" });
  });

  it("preserves partial mutation details for state reconciliation", async () => {
    const fetchImpl = vi.fn(async () => new Response(JSON.stringify({ error: "Gateway sync failed", saved: true, id: "pub-1" }), {
      status: 503, headers: { "content-type": "application/json" },
    }));
    await expect(createApiClient("", fetchImpl as typeof fetch, "http://localhost/api")("/api/tool-publications/pub-1", { method: "PUT", body: "{}" }))
      .rejects.toMatchObject({ status: 503, details: { saved: true, id: "pub-1" } });
  });

});
