import { describe, expect, it, vi } from "vitest";
import { teardownApp } from "../../../src/features/mcp-app/mcp-app-lifecycle";

describe("MCP App teardown", () => {
  it("waits for the SDK teardown response and joins concurrent stop paths", async () => {
    let resolve!: (value: Record<string, never>) => void;
    const bridge = { teardownResource: vi.fn(() => new Promise<Record<string, never>>((done) => { resolve = done; })), close: vi.fn(async () => undefined) };
    const first = teardownApp(bridge);
    const second = teardownApp(bridge);
    expect(second).toBe(first);
    expect(bridge.close).not.toHaveBeenCalled();
    expect(bridge.teardownResource).toHaveBeenCalledWith({}, { timeout: 1_000 });
    resolve({});
    await first;
    expect(bridge.close).toHaveBeenCalledOnce();
    await teardownApp(bridge);
    expect(bridge.teardownResource).toHaveBeenCalledOnce();
  });

  it("still closes an App whose graceful teardown fails", async () => {
    const bridge = { teardownResource: vi.fn(async () => { throw new Error("timeout"); }), close: vi.fn(async () => undefined) };
    await teardownApp(bridge);
    expect(bridge.close).toHaveBeenCalledOnce();
  });
});
