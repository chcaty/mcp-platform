// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ApiClient, ServerSnapshot } from "../../../src/model";
import { useDownstreamAuthentication } from "../../../src/features/service-detail/use-downstream-authentication";
import { managementQueries } from "../../helpers/management-queries";

let root: Root;
let host: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
});
afterEach(async () => { await act(async () => root.unmount()); host.remove(); });
const server = (header = "X-Old"): ServerSnapshot => ({
  id: "one", status: "connected", config: { displayName: "One", transport: "http", enabled: true, expose: true,
    authentication: { type: "api-key", secretRef: "env:MCP_TOKEN", header } }, tools: [], resources: [], prompts: [],
});

describe("downstream credentials draft", () => {
  it("preserves edits during inventory updates and resets to the latest saved header on reopen", async () => {
    let credentials!: ReturnType<typeof useDownstreamAuthentication>;
    const api = vi.fn() as unknown as ApiClient;
    const changed = vi.fn(async () => {});
    function Probe({ selected }: { selected: ServerSnapshot }) { credentials = useDownstreamAuthentication(selected, api, changed); return null; }
    await act(async () => root.render(managementQueries(React.createElement(Probe, { selected: server() }))));
    await act(async () => credentials.setDraft((draft) => ({ ...draft, header: "X-Draft" })));
    await act(async () => root.render(managementQueries(React.createElement(Probe, { selected: server("X-New") }))));
    expect(credentials.draft.header).toBe("X-Draft");
    await act(async () => credentials.reset());
    expect(credentials.draft.header).toBe("X-New");
  });

  it("retains failed drafts and reports saved-but-unreachable connections", async () => {
    let credentials!: ReturnType<typeof useDownstreamAuthentication>;
    const api = vi.fn(async () => ({ ...server(), status: "error", error: "peer rejected key" })) as unknown as ApiClient;
    const changed = vi.fn(async () => {});
    function Probe() { credentials = useDownstreamAuthentication(server(), api, changed); return null; }
    await act(async () => root.render(managementQueries(React.createElement(Probe))));
    await act(async () => credentials.setDraft((draft) => ({ ...draft, secretRef: "" })));
    let saved: boolean | undefined;
    await act(async () => { saved = await credentials.save(); });
    expect(saved).toBe(false);
    expect(api).not.toHaveBeenCalled();
    expect(credentials.error).toContain("Secret");
    await act(async () => credentials.setDraft((draft) => ({ ...draft, secretRef: "env:NEW_TOKEN" })));
    await act(async () => { saved = await credentials.save(); });
    expect(saved).toBe(false);
    expect(credentials.draft.secretRef).toBe("env:NEW_TOKEN");
    expect(credentials.error).toContain("peer rejected key");
    expect(changed).toHaveBeenCalledOnce();
  });
});
