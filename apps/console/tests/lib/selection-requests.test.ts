import { describe, expect, it } from "vitest";
import { createSelectionRequests } from "../../src/lib/selection-requests";

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((settle) => { resolve = settle; });
  return { promise, resolve };
}

describe("selection-bound Playground responses", () => {
  it.each(["tool", "resource"])("ignores a delayed %s response after another selection starts", async (kind) => {
    const requests = createSelectionRequests();
    let displayed = "waiting";
    let busy = false;
    const run = async (result: Promise<string>) => {
      const current = requests.begin();
      busy = true;
      try {
        const value = await result;
        if (current()) displayed = value;
      } finally { if (current()) busy = false; }
    };
    requests.select(JSON.stringify(["server-A", kind, "identity-A"]));
    const oldResult = deferred<string>();
    const oldRequest = run(oldResult.promise);
    requests.select(JSON.stringify(["server-B", kind, "identity-A"]));
    const newResult = deferred<string>();
    const newRequest = run(newResult.promise);
    oldResult.resolve("output-A");
    await oldRequest;
    expect(displayed).toBe("waiting");
    expect(busy).toBe(true);
    newResult.resolve("output-B");
    await newRequest;
    expect(displayed).toBe("output-B");
    expect(busy).toBe(false);
  });

  it("does not revive an old request after leaving and returning to a selection", () => {
    const requests = createSelectionRequests();
    requests.select("A");
    const old = requests.begin();
    requests.select("B");
    requests.select("A");
    expect(old()).toBe(false);
    expect(requests.begin()()).toBe(true);
  });

  it("keeps a response current across rerenders but rejects older concurrent requests", () => {
    const requests = createSelectionRequests();
    requests.select("A");
    const old = requests.begin();
    requests.select("A");
    expect(old()).toBe(true);
    const latest = requests.begin();
    expect(old()).toBe(false);
    expect(latest()).toBe(true);
    requests.invalidate();
    expect(latest()).toBe(false);
  });

  it("invalidates responses when only the simulated identity changes", () => {
    const requests = createSelectionRequests();
    requests.select(JSON.stringify(["server", "tool", "identity-A"]));
    const old = requests.begin();
    requests.select(JSON.stringify(["server", "tool", "identity-B"]));
    expect(old()).toBe(false);
  });

  it("marks a rejected stale request ineligible to publish its error", async () => {
    const requests = createSelectionRequests();
    requests.select("resource-A");
    const current = requests.begin();
    requests.select("resource-B");
    let displayedError: string | undefined;
    await Promise.reject(new Error("failure from A")).catch((reason: Error) => {
      if (current()) displayedError = reason.message;
    });
    expect(displayedError).toBeUndefined();
  });
});
