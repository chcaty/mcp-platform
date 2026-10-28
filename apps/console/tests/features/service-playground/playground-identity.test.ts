import { describe, expect, it } from "vitest";
import { playgroundIdentityLabel, resolvedPlaygroundUser } from "../../../src/features/service-playground/identity";

describe("Playground identity", () => {
  it("uses the Gateway result and distinguishes a failed lookup from anonymous access", () => {
    const user = resolvedPlaygroundUser({ structuredContent: { subject: "id-1", username: "alice", roles: [], groups: [] } });
    expect(playgroundIdentityLabel({ status: "ready", user }, true)).toBe("alice");
    expect(playgroundIdentityLabel({ status: "ready", user: { ...user, subject: "anonymous", username: "" } }, false)).toBe("匿名用户");
    expect(playgroundIdentityLabel({ status: "error", message: "Gateway unavailable" }, true)).toBe("验证失败");
  });

  it("reads text-only MCP results and rejects missing identity", () => {
    expect(resolvedPlaygroundUser({ content: [{ type: "text", text: '{"subject":"id-2"}' }] }).subject).toBe("id-2");
    expect(() => resolvedPlaygroundUser({ content: [{ type: "text", text: "{}" }] })).toThrow("有效的用户身份");
    expect(() => resolvedPlaygroundUser({ isError: true, content: [{ type: "text", text: "denied" }] })).toThrow("denied");
  });
});
