import { describe, expect, it } from "vitest";
import { retainUnchangedEntries, retainUnchangedValue } from "../../src/lib/polling-state";

describe("polling state", () => {
  it("keeps the existing state when a poll returns the same data", () => {
    const previous = [{ id: "first", status: "connected", tools: ["read"] }];
    expect(retainUnchangedEntries(previous, structuredClone(previous))).toBe(previous);
    const mode = { repositories: true };
    expect(retainUnchangedValue(mode, { repositories: true })).toBe(mode);
  });

  it("adds a newly discovered service without replacing an unchanged selection", () => {
    const selected = { id: "first", status: "connected" };
    const result = retainUnchangedEntries([selected], [
      { id: "first", status: "connected" },
      { id: "second", status: "starting" },
    ]);
    expect(result).toHaveLength(2);
    expect(result[0]).toBe(selected);
    expect(result[1]?.id).toBe("second");
  });

  it("replaces an entry when its state changes", () => {
    const selected = { id: "first", status: "starting" };
    const result = retainUnchangedEntries([selected], [{ id: "first", status: "connected" }]);
    expect(result[0]).not.toBe(selected);
    expect(result[0]?.status).toBe("connected");
  });
});
