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
  it("never displays a previous repository key while a new id is entered", async () => {
    let resolveAlpha!: (key: RepositorySshKeyResult) => void;
    const alpha = new Promise<RepositorySshKeyResult>((resolve) => { resolveAlpha = resolve; });
    const api = (async <T,>(path: string): Promise<T> => {
      if (path.includes("/alpha/")) return alpha as T;
      return { repoId: "beta", publicKey: "beta public key", created: true } as T;
    }) as ApiClient;
    let current: ReturnType<typeof useRepositoryKeys>;
    function Probe({ id, registered }: { id: string; registered: boolean }) {
      current = useRepositoryKeys(api, id, true, registered, false);
      return React.createElement("div", null, current.repoKey?.publicKey);
    }

    await act(async () => root.render(React.createElement(Probe, { id: "alpha", registered: true })));
    await act(async () => root.render(React.createElement(Probe, { id: "beta", registered: false })));
    await act(async () => resolveAlpha({ repoId: "alpha", publicKey: "alpha public key", created: true } as RepositorySshKeyResult));
    expect(host.textContent).toBe("");

    await act(async () => current!.generateRepoKey(false));
    expect(host.textContent).toBe("beta public key");
  });

  it("treats only a missing key as normal and reports other read failures", async () => {
    const api = (async <T,>(path: string): Promise<T> => {
      throw new ApiError(path.includes("missing") ? "missing" : "server failed", path.includes("missing") ? 404 : 500);
    }) as ApiClient;
    let current: ReturnType<typeof useRepositoryKeys>;
    function Probe({ id }: { id: string }) {
      current = useRepositoryKeys(api, id, true, true, false);
      return React.createElement("div", null, current.repoKeyError);
    }

    await act(async () => root.render(React.createElement(Probe, { id: "missing" })));
    expect(current!.repoKeyError).toBeUndefined();
    await act(async () => root.render(React.createElement(Probe, { id: "broken" })));
    expect(current!.repoKeyError).toBe("server failed");
  });

  it.each(["repository", "platform"])("discards a delayed %s key copy after closing and reopening the editor", async (kind) => {
    vi.useFakeTimers();
    let finishCopy!: (success: boolean) => void;
    copyText.mockReturnValueOnce(new Promise<boolean>((resolve) => { finishCopy = resolve; }));
    const api = (async <T,>(): Promise<T> => ({ repoId: "repo", publicKey: "public key", created: true }) as T) as ApiClient;
    let current!: ReturnType<typeof useRepositoryKeys>;
    function Probe({ open }: { open: boolean }) {
      current = useRepositoryKeys(api, "repo", true, kind === "repository", open);
      return React.createElement("div", null, current.repoKeyError ?? current.platformKeyError ?? (current.repoKeyCopied || current.platformCopied ? "copied" : "ready"));
    }
    await act(async () => root.render(React.createElement(Probe, { open: true })));
    let operation!: Promise<void>;
    await act(async () => { operation = kind === "repository" ? current.copyRepoKey() : current.copyPlatformKey(); });
    await act(async () => root.render(React.createElement(Probe, { open: false })));
    await act(async () => root.render(React.createElement(Probe, { open: true })));
    await act(async () => finishCopy(false));
    await operation;
    expect(host.textContent).toBe("ready");
    await act(async () => { await (kind === "repository" ? current.copyRepoKey() : current.copyPlatformKey()); });
    expect(host.textContent).toBe("copied");
    await act(async () => root.render(React.createElement(Probe, { open: false })));
    expect(host.textContent).toBe("ready");
    expect(vi.getTimerCount()).toBe(0);
  });
});
