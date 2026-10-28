// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { ApiError, type ApiClient } from "../../../src/api";
import { useRepositoryKeys } from "../../../src/features/settings/repository-keys";
import type { RepositorySshKeyResult } from "../../../src/model";

let root: Root;
let host: HTMLDivElement;

beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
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
});
