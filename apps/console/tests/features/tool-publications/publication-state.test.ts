// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../../../src/api";
import type { ApiClient, ToolPublication } from "../../../src/model";
import { useToolPublications } from "../../../src/features/tool-publications/use-tool-publications";
import { toForm } from "../../../src/features/tool-publications/publication-model";
import { managementQueries } from "../../helpers/management-queries";

const { copyText } = vi.hoisted(() => ({ copyText: vi.fn() }));
vi.mock("../../../src/lib/clipboard", () => ({ copyText }));

const publication = (): ToolPublication => ({
  id: "office", displayName: "Office", enabled: true, description: "Tools",
  draft: [{ sourceServerId: "source", sourceToolName: "query", exposedName: "query" }],
  createdAt: "2026-10-28T00:00:00Z", updatedAt: "2026-10-28T00:00:00Z",
});
let root: Root | undefined;
let host: HTMLDivElement;
let state: ReturnType<typeof useToolPublications>;
let frames: Array<{ error?: string; visible: number; editorOpen: boolean; draft: string }>;
function Probe({ api }: { api: ApiClient }) {
  state = useToolPublications(api);
  frames.push({ error: state.loadError, visible: state.publications.length, editorOpen: state.editorOpen, draft: state.form.displayName });
  return React.createElement("p", null, state.form.displayName);
}
async function mount(api: ApiClient, count = 1) {
  await act(async () => root!.render(managementQueries(React.createElement(Probe, { api }))));
  await vi.waitFor(() => expect(state.publications).toHaveLength(count));
  await act(async () => state.selectPublication(state.publications[0]!));
}
beforeEach(() => {
  frames = [];
  copyText.mockReset().mockResolvedValue(true);
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
});
afterEach(async () => { await act(async () => root?.unmount()); host.remove(); });

describe("publication operations", () => {
  it("refreshes a list without replacing an unsaved editor draft", async () => {
    let saved = publication();
    await mount(vi.fn(async () => [saved]) as ApiClient);
    await act(async () => state.setForm((draft) => ({ ...draft, displayName: "Unsaved edit" })));
    saved = { ...saved, displayName: "Changed elsewhere" };
    await act(async () => state.refresh());
    expect(state.publications[0]?.displayName).toBe("Changed elsewhere");
    expect(state.form.displayName).toBe("Unsaved edit");
  });

  it("keeps cached publications and the editor draft after a temporary read failure", async () => {
    let unavailable = false;
    const api = vi.fn(async () => {
      if (unavailable) throw new ApiError("temporarily offline", 503);
      return [publication()];
    });
    await mount(api as ApiClient);
    await act(async () => state.setForm((draft) => ({ ...draft, displayName: "Unsaved private draft" })));
    unavailable = true;
    await act(async () => state.refresh().catch(() => undefined));
    expect(state.publications).toHaveLength(1);
    expect(state.editorOpen).toBe(true);
    expect(state.form.displayName).toBe("Unsaved private draft");
    expect(state.loadError).toContain("temporarily offline");
  });

  it.each([401, 403, 404])("hides cached publications and clears editing after a %s list response", async (status) => {
    let denied = false;
    const saved = publication();
    const api = vi.fn(async () => {
      if (denied) throw new ApiError("access unavailable", status);
      return [saved];
    });
    await mount(api as ApiClient);
    await act(async () => state.setForm((draft) => ({ ...draft, displayName: "Unsaved private draft" })));
    denied = true;
    await act(async () => state.refresh().catch(() => undefined));
    expect(state.publications).toEqual([]);
    expect(state.selected).toBeUndefined();
    expect(state.editorOpen).toBe(false);
    expect(state.form).toMatchObject({ id: "", displayName: "", draft: [] });
    expect(host.textContent).not.toContain("Unsaved private draft");
    const deniedFrames = frames.filter((frame) => frame.error === "access unavailable");
    expect(deniedFrames.length).toBeGreaterThan(0);
    expect(deniedFrames.every((frame) => frame.visible === 0 && !frame.editorOpen && frame.draft === "")).toBe(true);
    await act(async () => { state.selectPublication(saved); state.startCreate(); await state.perform("save"); });
    expect(state.editorOpen).toBe(false);
    expect(state.form.displayName).toBe("");
    denied = false;
    await act(async () => state.refresh());
    expect(state.publications).toHaveLength(1);
    expect(state.editorOpen).toBe(false);
    expect(state.form.displayName).toBe("");
  });

  it("keeps the editor and draft after a rejected delete", async () => {
    const api = vi.fn(async (_path: string, options?: RequestInit) => {
      if (options?.method === "DELETE") throw new ApiError("Forbidden", 403);
      return [publication()];
    });
    await mount(api as ApiClient);
    await act(async () => state.setForm((draft) => ({ ...draft, displayName: "Keep this edit" })));
    await act(async () => state.remove());
    expect(state.editorOpen).toBe(true);
    expect(state.form.displayName).toBe("Keep this edit");
    expect(state.publications).toHaveLength(1);
    expect(state.error).toContain("删除失败：Forbidden");
  });

  it("does not let a delayed pre-save list replace the accepted write", async () => {
    let resolveOld!: (value: ToolPublication[]) => void;
    let signal: AbortSignal | undefined;
    let reads = 0;
    const previous = publication();
    const accepted = { ...previous, displayName: "Saved edit" };
    const api = vi.fn(async (_path: string, options?: RequestInit) => {
      if (options?.method === "PUT") return accepted;
      if (++reads === 1) return [previous];
      signal = options?.signal as AbortSignal;
      return new Promise<ToolPublication[]>((resolve) => { resolveOld = resolve; });
    });
    await mount(api as ApiClient);
    let refresh!: Promise<void>;
    await act(async () => { refresh = state.refresh().catch(() => undefined); });
    await act(async () => state.perform("save"));
    expect(signal?.aborted).toBe(true);
    await act(async () => { resolveOld([previous]); await refresh; });
    expect(state.publications[0]?.displayName).toBe("Saved edit");
  });

  it("removes a confirmed deleted record while reporting pending Gateway sync", async () => {
    const api = vi.fn(async (_path: string, options?: RequestInit) => {
      if (options?.method === "DELETE") throw new ApiError("sync offline", 503, undefined, undefined, { deleted: true });
      return [publication()];
    });
    await mount(api as ApiClient);
    await act(async () => state.remove());
    expect(state.editorOpen).toBe(false);
    expect(state.publications).toHaveLength(0);
    expect(state.error).toContain("已删除，但网关同步未完成");
  });

  it("reads back an activated revision after publish returns partial success", async () => {
    let saved = publication();
    const api = vi.fn(async (path: string, options?: RequestInit) => {
      if (options?.method === "PUT") return saved;
      if (path.endsWith("/publish")) {
        saved = { ...saved, activeRevision: { revision: 3, publishedAt: "2026-10-28T00:00:00Z", tools: [] } };
        throw new ApiError("sync offline", 503, undefined, undefined, { persistedRevision: 3 });
      }
      return [saved];
    });
    await mount(api as ApiClient);
    await act(async () => state.perform("publish"));
    expect(state.selected?.activeRevision?.revision).toBe(3);
    expect(state.error).toContain("配置修订 3 已保存，但网关同步未完成");
    expect(state.message).toBeUndefined();
  });

  it("keeps one busy operation across saving and publishing", async () => {
    let release!: (value: ToolPublication) => void;
    const pending = new Promise<ToolPublication>((resolve) => { release = resolve; });
    const api = vi.fn(async (_path: string, options?: RequestInit) => options?.method === "PUT" ? pending : [publication()]);
    await mount(api as ApiClient);
    let first!: Promise<void>;
    await act(async () => { first = state.perform("save"); });
    expect(state.busy).toBe(true);
    await act(async () => state.perform("save"));
    expect(api.mock.calls.filter(([, options]) => options?.method === "PUT")).toHaveLength(1);
    await act(async () => {
      state.selectPublication({ ...publication(), id: "other", displayName: "Other" });
      state.startCreate();
      state.setEditorOpen(false);
    });
    expect(state.form.id).toBe("office");
    expect(state.editorOpen).toBe(true);
    await act(async () => { release(publication()); await first; });
    expect(state.busy).toBe(false);
  });

  it("does not silently remove draft bindings while opening the editor", () => {
    const saved = publication();
    saved.draft[0]!.title = "Retain existing mapping";
    const draft = toForm(saved);
    expect(draft.draft).toEqual(saved.draft);
    draft.draft[0]!.title = "Edited";
    expect(saved.draft[0]?.title).toBe("Retain existing mapping");
  });
});

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((finish) => { resolve = finish; });
  return { promise, resolve };
}

function activePublication(id = "office"): ToolPublication {
  return { ...publication(), id, activeRevision: { revision: 1, publishedAt: "2026-10-28T00:00:00Z", tools: [] } };
}

describe("publication request ownership", () => {
  it("does not resume an old publish after list access is revoked and restored", async () => {
    const saved = deferred<ToolPublication>();
    let denied = false;
    let signal: AbortSignal | undefined;
    const api = vi.fn(async (_path: string, options?: RequestInit) => {
      if (options?.method === "PUT") { signal = options.signal as AbortSignal; return saved.promise; }
      if (denied) throw new ApiError("access unavailable", 403);
      return [publication()];
    });
    await mount(api as ApiClient);
    let oldOperation!: Promise<void>;
    await act(async () => { oldOperation = state.perform("publish"); });
    denied = true;
    await act(async () => state.refresh().catch(() => undefined));
    expect(signal?.aborted).toBe(true);
    expect(state.busy).toBe(false);
    denied = false;
    await act(async () => state.refresh());
    await act(async () => {
      state.selectPublication(state.publications[0]!);
      state.setForm((draft) => ({ ...draft, displayName: "New editing session" }));
    });
    await act(async () => { saved.resolve({ ...publication(), displayName: "Old accepted save" }); await oldOperation; });
    expect(state.form.displayName).toBe("New editing session");
    expect(state.message).toBeUndefined();
    expect(api.mock.calls.some(([, options]) => options?.method === "POST")).toBe(false);
  });

  it("allows the new API to save while an old completion cannot clear its busy state", async () => {
    const oldSave = deferred<ToolPublication>();
    const newSave = deferred<ToolPublication>();
    let oldSignal: AbortSignal | undefined;
    const oldApi = vi.fn(async (_path: string, options?: RequestInit) => {
      if (options?.method === "PUT") { oldSignal = options.signal as AbortSignal; return oldSave.promise; }
      return [publication()];
    });
    const newApi = vi.fn(async (_path: string, options?: RequestInit) => options?.method === "PUT" ? newSave.promise : [publication()]);
    await mount(oldApi as ApiClient);
    let oldOperation!: Promise<void>;
    await act(async () => { oldOperation = state.perform("save"); });
    await act(async () => root!.render(managementQueries(React.createElement(Probe, { api: newApi as ApiClient }))));
    expect(oldSignal?.aborted).toBe(true);
    expect(state.busy).toBe(false);
    await act(async () => state.setForm((draft) => ({ ...draft, displayName: "New API draft" })));
    let newOperation!: Promise<void>;
    await act(async () => { newOperation = state.perform("save"); });
    expect(newApi.mock.calls.some(([, options]) => options?.method === "PUT")).toBe(true);
    await act(async () => { oldSave.resolve(publication()); await oldOperation; });
    expect(state.busy).toBe(true);
    expect(state.form.displayName).toBe("New API draft");
    await act(async () => { newSave.resolve({ ...publication(), displayName: "New API accepted" }); await newOperation; });
    expect(state.busy).toBe(false);
    expect(state.form.displayName).toBe("New API accepted");
  });

  it("aborts an unmounted editor without continuing its save-and-publish chain", async () => {
    const saved = deferred<ToolPublication>();
    let signal: AbortSignal | undefined;
    const api = vi.fn(async (_path: string, options?: RequestInit) => {
      if (options?.method === "PUT") { signal = options.signal as AbortSignal; return saved.promise; }
      return [publication()];
    });
    await mount(api as ApiClient);
    let oldOperation!: Promise<void>;
    await act(async () => { oldOperation = state.perform("publish"); });
    await act(async () => { root!.unmount(); root = undefined; });
    expect(signal?.aborted).toBe(true);
    await act(async () => { saved.resolve(publication()); await oldOperation; });
    expect(api.mock.calls.some(([, options]) => options?.method === "POST")).toBe(false);
  });

  it("keeps the latest copied entry when an older clipboard operation completes later", async () => {
    const first = deferred<boolean>();
    copyText.mockReturnValueOnce(first.promise);
    const office = activePublication();
    const finance = activePublication("finance");
    await mount(vi.fn(async () => [office, finance]) as ApiClient, 2);
    let oldCopy!: Promise<void>;
    await act(async () => { oldCopy = state.copyAddress(office); });
    await act(async () => state.copyAddress(finance));
    expect(state.copiedId).toBe("finance");
    await act(async () => { first.resolve(true); await oldCopy; });
    expect(state.copiedId).toBe("finance");
    expect(state.error).toBeUndefined();
  });

  it("does not show a previous editing session's delayed copy failure after reopening", async () => {
    const first = deferred<boolean>();
    copyText.mockReturnValueOnce(first.promise);
    const office = activePublication();
    await mount(vi.fn(async () => [office]) as ApiClient);
    let oldCopy!: Promise<void>;
    await act(async () => { oldCopy = state.copyAddress(office); });
    await act(async () => state.setEditorOpen(false));
    await act(async () => state.selectPublication(office));
    await act(async () => state.copyAddress(office));
    await act(async () => { first.resolve(false); await oldCopy; });
    expect(state.copiedId).toBe("office");
    expect(state.error).toBeUndefined();
  });
});
