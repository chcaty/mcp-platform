// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, it, vi } from "vitest";
import { usePlaygroundIdentity } from "../../../src/features/service-playground/use-playground-identity";

const { lookup } = vi.hoisted(() => ({ lookup: vi.fn() }));
vi.mock("../../../src/api", async (original) => ({
  ...await original<typeof import("../../../src/api")>(),
  createApiClient: (token: string) => (_path: string, options: RequestInit) => lookup(token, options),
}));

afterEach(() => { vi.unstubAllGlobals(); localStorage.clear(); });

it.each(["success", "failure"])("ignores a late %s from verifying the previously applied token", async (outcome) => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const root = createRoot(document.createElement("div"));
  const user = (subject: string) => ({ structuredContent: { subject } });
  lookup.mockReset().mockImplementation(async (token: string) => user(token || "default"));
  let panel!: ReturnType<typeof usePlaygroundIdentity>;
  function Probe({ active }: { active: boolean }) { panel = usePlaygroundIdentity(active); return null; }
  try {
    await act(async () => root.render(React.createElement(Probe, { active: false })));
    expect(lookup).not.toHaveBeenCalled();
    await act(async () => root.render(React.createElement(Probe, { active: true })));
    expect(panel.label).toBe("default");
    let finish!: () => void;
    lookup.mockReturnValueOnce(new Promise((resolve, reject) => {
      finish = () => outcome === "success" ? resolve(user("stale")) : reject(new Error("stale error"));
    }));
    const verification = panel.testCurrentUser("").catch(() => undefined);
    await act(async () => panel.setDraft("second"));
    await act(async () => panel.save());
    expect(panel.label).toBe("second");
    await act(async () => { finish(); await verification; });
    expect(panel.label).toBe("second");
  } finally { await act(async () => root.unmount()); }
});
