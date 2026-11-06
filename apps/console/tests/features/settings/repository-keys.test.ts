// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError, type ApiClient } from "../../../src/api";
import { useRepositoryKeys } from "../../../src/features/settings/repository-keys";
import type { RepositorySshKeyResult } from "../../../src/model";

const { copyText } = vi.hoisted(() => ({ copyText: vi.fn() }));
vi.mock("../../../src/lib/clipboard", () => ({ copyText }));

let root: Root;
let host: HTMLDivElement;

beforeEach(() => {
  copyText.mockReset().mockResolvedValue(true);
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  vi.useRealTimers();
});

describe("repository deploy key ownership", () => {
  it("defers the platform key request until a new repository has a valid ID", async () => {
    const api = vi.fn(async () => ({ publicKey: "fallback" }));
    function Probe({ id }: { id: string }) {
      useRepositoryKeys(api as ApiClient, id, true, false);
      return null;
    }
    for (const id of ["", "bad/id"]) {
      await act(async () => root.render(React.createElement(Probe, { id })));
      expect(api).not.toHaveBeenCalled();
    }
    await act(async () => root.render(React.createElement(Probe, { id: "valid" })));
    expect(api).toHaveBeenCalledExactlyOnceWith("/api/settings/ssh-public-key", expect.anything());
  });

  it.each([200, 404, 500])("waits for the dedicated key before deciding on fallback (%s)", async (status) => {
    let finish!: () => void;
    const pending = new Promise<void>((resolve) => { finish = resolve; });
    const api = vi.fn(async (path: string) => {
      if (path === "/api/settings/ssh-public-key") return { publicKey: "platform" };
      await pending;
      if (status !== 200) throw new ApiError("key lookup failed", status);
      return { publicKey: "dedicated" };
    });
    let keys!: ReturnType<typeof useRepositoryKeys>;
    function Probe() {
      keys = useRepositoryKeys(api as ApiClient, "repo", true, true);
      return null;
    }
    await act(async () => root.render(React.createElement(Probe)));
    expect(keys.repoKeyLoading).toBe(true);
    expect(api.mock.calls.map(([path]) => path)).toEqual(["/api/repositories/repo/ssh-key"]);
    await act(async () => finish());
    expect(api.mock.calls.some(([path]) => path === "/api/settings/ssh-public-key")).toBe(status === 404);
    if (status === 200) expect(keys.repoKey?.publicKey).toBe("dedicated");
    if (status === 404) expect(keys.platformKey?.publicKey).toBe("platform");
    if (status === 500) expect(keys.repoKeyError).toContain("key lookup failed");
  });

  it("never displays a previous repository key while a new id is entered", async () => {
    let resolveAlpha!: (key: RepositorySshKeyResult) => void;
    const alpha = new Promise<RepositorySshKeyResult>((resolve) => { resolveAlpha = resolve; });
    const api = (async <T,>(path: string): Promise<T> => {
      if (path.includes("/alpha/")) return alpha as T;
      return { repoId: "beta", publicKey: "beta public key", created: true } as T;
    }) as ApiClient;
    let current: ReturnType<typeof useRepositoryKeys>;
    function Probe({ id, registered }: { id: string; registered: boolean }) {
      current = useRepositoryKeys(api, id, true, registered);
      return React.createElement("div", null, current.repoKey?.publicKey);
    }

    await act(async () => root.render(React.createElement(Probe, { id: "alpha", registered: true })));
    await act(async () => root.render(React.createElement(Probe, { id: "beta", registered: false })));
    await act(async () => resolveAlpha({ repoId: "alpha", publicKey: "alpha public key", created: true } as RepositorySshKeyResult));
    expect(host.textContent).toBe("");

    await act(async () => current!.generateRepoKey(false));
    expect(host.textContent).toBe("beta public key");
  });

  it.each([false, true])("allows a single key write and limits rotation to registered repositories (%s)", async (registered) => {
    let finish!: () => void;
    const pending = new Promise<void>((resolve) => { finish = resolve; });
    const api = vi.fn(async (path: string, options?: RequestInit) => {
      if (options?.method === "POST") {
        await pending;
        return { publicKey: "returned", created: registered };
      }
      return { publicKey: path.includes("/settings/") ? "fallback" : "original" };
    });
    let keys!: ReturnType<typeof useRepositoryKeys>;
    function Probe() { keys = useRepositoryKeys(api as ApiClient, "repo", true, registered); return null; }
    await act(async () => root.render(React.createElement(Probe)));
    if (!registered) {
      await act(async () => keys.generateRepoKey(true));
      expect(api.mock.calls.filter(([, options]) => options?.method === "POST")).toHaveLength(0);
    }
    let first!: Promise<void>;
    await act(async () => { first = keys.generateRepoKey(registered); await keys.generateRepoKey(registered); });
    expect(keys.repoKeyWriting).toBe(true);
    expect(api.mock.calls.filter(([, options]) => options?.method === "POST")).toEqual([
      ["/api/repositories/repo/ssh-key", { method: "POST", body: JSON.stringify({ regenerate: registered }) }],
    ]);
    await act(async () => { finish(); await first; });
    expect(keys.repoKey?.publicKey).toBe("returned");
    expect(keys.repoKeyNotice).toContain(registered ? "更新" : "复用");
  });

  it("recovers the current public key without repeating a rotation whose response was lost", async () => {
    const writes: boolean[] = [];
    const api = (async (path: string, options?: RequestInit) => {
      expect(path).toBe("/api/repositories/repo/ssh-key");
      if (options?.method !== "POST") return { publicKey: "before" };
      const { regenerate } = JSON.parse(String(options.body));
      writes.push(regenerate);
      if (regenerate) throw new Error("connection lost");
      return { publicKey: "after", created: false };
    }) as ApiClient;
    let keys!: ReturnType<typeof useRepositoryKeys>;
    function Probe() { keys = useRepositoryKeys(api, "repo", true, true); return null; }
    await act(async () => root.render(React.createElement(Probe)));
    await act(async () => keys.generateRepoKey(true));
    expect(keys.repoKeyError).toContain("connection lost");
    expect(keys.repoKey).toBeUndefined();
    expect(keys.platformKey).toBeUndefined();
    await keys.copyRepoKey();
    expect(copyText).not.toHaveBeenCalled();
    await act(async () => keys.generateRepoKey(false));
    expect(keys.repoKey?.publicKey).toBe("after");
    expect(writes).toEqual([true, false]);
  });

  it.each(["repository", "platform"])("discards a delayed %s key copy after closing and reopening the editor", async (kind) => {
    vi.useFakeTimers();
    let finishCopy!: (success: boolean) => void;
    copyText.mockReturnValueOnce(new Promise<boolean>((resolve) => { finishCopy = resolve; }));
    const api = (async <T,>(): Promise<T> => ({ repoId: "repo", publicKey: "public key", created: true }) as T) as ApiClient;
    let current!: ReturnType<typeof useRepositoryKeys>;
    function Probe() {
      current = useRepositoryKeys(api, "repo", true, kind === "repository");
      return React.createElement("div", null, current.repoKeyError ?? current.platformKeyError ?? (current.repoKeyCopied || current.platformCopied ? "copied" : "ready"));
    }
    await act(async () => root.render(React.createElement(Probe)));
    let operation: Promise<unknown> | undefined;
    await act(async () => { operation = kind === "repository" ? current.copyRepoKey() : current.copyPlatformKey(); });
    await act(async () => root.render(null));
    await act(async () => root.render(React.createElement(Probe)));
    await act(async () => finishCopy(false));
    await operation;
    expect(host.textContent).toBe("ready");
    await act(async () => { await (kind === "repository" ? current.copyRepoKey() : current.copyPlatformKey()); });
    expect(host.textContent).toBe("copied");
    await act(async () => root.render(null));
    expect(host.textContent).toBe("");
    expect(vi.getTimerCount()).toBe(0);
  });
});
