import { describe, expect, it } from "vitest";
import type { BuildPhase, DeploymentEnvOverride } from "../../src/model";

describe("Console shared contracts", () => {
  it("accepts Manager build and environment states without a local copy", () => {
    const phase: BuildPhase = "cloning";
    const override: DeploymentEnvOverride = { kind: "secret", secretRef: "env:TOKEN" };
    expect(phase).toBe("cloning");
    expect(override.kind).toBe("secret");
  });
});
