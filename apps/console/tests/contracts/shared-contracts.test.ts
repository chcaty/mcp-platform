import { describe, expect, expectTypeOf, it } from "vitest";
import type { BuildPhase, DeploymentEnvOverride } from "../../src/model";
import type { components, operations, paths } from "../../src/generated/manager-api";

describe("Console shared contracts", () => {
  it("accepts Manager build and environment states without a local copy", () => {
    const phase: BuildPhase = "cloning";
    const override: DeploymentEnvOverride = { kind: "secret", secretRef: "env:TOKEN" };
    expect(phase).toBe("cloning");
    expect(override.kind).toBe("secret");
  });

  it("describes trusted Console capabilities independently of model credentials", () => {
    const capabilities: components["schemas"]["ConsoleCapabilities"] = { canManage: true, authentication: "trusted-entrypoint" };
    expectTypeOf<typeof capabilities>().toEqualTypeOf<{ canManage: true; authentication: "trusted-entrypoint" }>();
    const status: operations["getAuthorizationCodeStatus"]["responses"][200]["content"]["application/json"] = {
      enabled: false, writeEnabled: false, endpoint: "https://manager.example.test/mcp/management",
    };
    expect(capabilities.canManage).toBe(true);
    expect(status.endpoint).toContain("/mcp/management");
  });

  it("restricts code creation to explicit MCP scopes and returns raw codes only on creation", () => {
    const input: operations["createAuthorizationCode"]["requestBody"]["content"]["application/json"] = {
      name: "Weather model", mcpIds: ["weather"], permissions: ["deploy", "publish"],
    };
    const created: operations["createAuthorizationCode"]["responses"][201]["content"]["application/json"] = {
      authorization: { id: "49cf9263-974c-4b8f-903a-d745f8fbd80c", ...input, enabled: true, createdAt: "2026-10-29T00:00:00Z" },
      code: "one-time-model-credential",
    };
    expectTypeOf<components["schemas"]["AuthorizationCodePermission"]>().toEqualTypeOf<"deploy" | "publish">();
    expectTypeOf<Extract<keyof components["schemas"]["AuthorizationCodeRecord"], "code" | "codeHash">>().toEqualTypeOf<never>();
    expect(created.authorization.mcpIds).toEqual(["weather"]);
    expect(created.code).toBe("one-time-model-credential");
  });

  it("removes account sessions and account administration from the Manager contract", () => {
    expectTypeOf<Extract<keyof paths, "/auth/status" | "/auth/setup" | "/auth/login" | "/auth/logout" | "/accounts" | "/accounts/{accountId}">>().toEqualTypeOf<never>();
    expectTypeOf<Extract<keyof components["schemas"], "PlatformManagementIdentity" | "PlatformAccountRole" | "PlatformAccount" | "PlatformAuthStatus" | "PlatformAuthInput" | "PlatformAccountCreate" | "PlatformAccountUpdate">>().toEqualTypeOf<never>();
  });
});
