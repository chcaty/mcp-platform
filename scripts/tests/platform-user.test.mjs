import assert from "node:assert/strict";
import { test } from "node:test";
import { getCurrentUser, getPlatformRequestId } from "../../examples/platform-user/platform_user.ts";

function context(user) {
  return { mcpReq: { _meta: { "com.mcp-platform/user-context": user, "com.mcp-platform/request-id": "req-1" } } };
}

test("Gateway users without mapped lists keep their identity", () => {
  const ctx = context({ subject: "alice", issuer: "https://issuer", groups: null, roles: null, audience: null });
  assert.deepEqual(getCurrentUser(ctx), { subject: "alice", issuer: "https://issuer", groups: [], roles: [], audience: [] });
  assert.equal(getPlatformRequestId(ctx), "req-1");
});

test("an explicitly anonymous identity is distinct from missing or malformed metadata", () => {
  const anonymous = { subject: "anonymous", issuer: "mcp-platform-anonymous", groups: null, roles: null, audience: ["mcp-platform"] };
  assert.deepEqual(getCurrentUser(context(anonymous)), { ...anonymous, groups: [], roles: [] });
  assert.equal(getCurrentUser({}), undefined);
  assert.equal(getCurrentUser(context({ ...anonymous, roles: [7] })), undefined);
  assert.equal(getCurrentUser(context({ ...anonymous, subject: "" })), undefined);
});
