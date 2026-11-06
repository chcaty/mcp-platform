import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useIsMutating } from "@tanstack/react-query";
import type { ReadResourceResult } from "@modelcontextprotocol/client";
import type { ApiClient, ServerSnapshot } from "../../model";
import type { ServiceTab } from "../../app/navigation/console-location";
import { apiErrorMessage } from "../../api";
import { appResourceUri, isAppOnlyTool } from "../../lib/mcp-capabilities";
import { auditToolDeclarations } from "../tool-declarations/audit";
import type { McpAppFrameHandle } from "../mcp-app/mcp-app-frame";

type ServiceChoice<T> = { serviceId?: string; value: T };

/** State shared across service panels; drafts and results belong to their panels. */
export function useServiceWorkspace({ active = true, selectedId, selected, playgroundApi, identityKey, initialTab, onError }: {
  active?: boolean;
  selectedId?: string;
  selected?: ServerSnapshot;
  playgroundApi: ApiClient;
  identityKey: string;
  initialTab?: ServiceTab;
  onError?: (message?: string) => void;
}) {
  const [tabChoice, setTabChoice] = useState<ServiceChoice<ServiceTab> | undefined>(
    initialTab ? { serviceId: selectedId, value: initialTab } : undefined);
  const [appChoice, setAppChoice] = useState<ServiceChoice<string>>();
  const [launched, setLaunched] = useState<ReadonlySet<string>>(() => new Set());
  const [resourceState, setResourceState] = useState<{ key: string; value?: ReadResourceResult; error?: string }>();
  const appFrameRef = useRef<McpAppFrameHandle>(null);
  // A local epoch remounts identity-bound panels without putting a credential
  // into React keys, management caches or navigation state.
  const identity = useRef({ key: identityKey, version: 0 });
  if (identity.current.key !== identityKey) identity.current = { key: identityKey, version: identity.current.version + 1 };
  const stopApp = useCallback(() => appFrameRef.current?.stop() ?? Promise.resolve(), []);
  const tools = useMemo(() => selected?.tools.filter((tool) => !appResourceUri(tool) && !isAppOnlyTool(tool)) ?? [], [selected]);
  const appTools = useMemo(() => selected?.tools.filter((tool) => Boolean(appResourceUri(tool))) ?? [], [selected]);
  const declarationReport = useMemo(() => auditToolDeclarations(selected?.tools ?? [], selected?.resources ?? []), [selected?.tools, selected?.resources]);
  const hasMcpApp = appTools.length > 0;
  const serviceTabs = useMemo<ServiceTab[]>(() => hasMcpApp
    ? ["app", "tools", "resources", "prompts", "declarations", "connection"]
    : ["tools", "resources", "prompts", "declarations", "connection"], [hasMcpApp]);
  const serviceId = selected?.id;
  const chosenTab = tabChoice?.serviceId === serviceId && tabChoice && serviceTabs.includes(tabChoice.value) ? tabChoice.value : undefined;
  const serviceTab = chosenTab ?? (hasMcpApp ? "app" : "tools");
  const setServiceTab = useCallback((value: ServiceTab) => {
    if (serviceId) setTabChoice({ serviceId, value });
  }, [serviceId]);
  const requestTab = useCallback((value: ServiceTab, id: string) => setTabChoice({ serviceId: id, value }), []);
  const urlTab = selected ? serviceTab : tabChoice?.serviceId === selectedId ? tabChoice?.value : undefined;
  const selectedAppTool = appTools.find((tool) => appChoice?.serviceId === serviceId && tool.name === appChoice?.value) ?? appTools[0];
  const selectAppTool = useCallback((value: string) => setAppChoice({ serviceId, value }), [serviceId]);
  const selectedAppKey = serviceId && selectedAppTool ? `${serviceId}\u0000${selectedAppTool.name}` : undefined;
  const markAutoLaunched = useCallback((key: string) => setLaunched((previous) => new Set(previous).add(key)), []);
  const uri = appResourceUri(selectedAppTool);
  const connectedAt = selected?.protocol?.connectedAt;
  const appVisible = active && serviceTab === "app";
  const resourceKey = JSON.stringify([serviceId, uri, connectedAt, identity.current.version]);
  const appDocument = resourceState?.key === resourceKey ? resourceState : undefined;
  const loaded = Boolean(appDocument?.value);

  useEffect(() => {
    if (!appVisible || loaded || !uri || !serviceId) return;
    const controller = new AbortController();
    void playgroundApi<ReadResourceResult>(`/api/playground/${encodeURIComponent(serviceId)}/resources/read`, {
      method: "POST", body: JSON.stringify({ uri }), signal: controller.signal,
    }).then((value) => { if (!controller.signal.aborted) setResourceState({ key: resourceKey, value }); })
      .catch((reason) => { if (!controller.signal.aborted) setResourceState({ key: resourceKey, error: apiErrorMessage(reason) }); });
    return () => controller.abort();
  }, [appVisible, loaded, playgroundApi, serviceId, uri, resourceKey]);

  const managementBusy = useIsMutating({ mutationKey: ["service-operation", serviceId] }) > 0;
  return { selectedId, selected, tools, appTools, declarationReport, hasMcpApp, serviceTabs, serviceTab,
    setServiceTab, requestTab, urlTab, selectedAppTool, selectAppTool, selectedAppKey,
    autoLaunch: Boolean(appVisible && selectedAppKey && !launched.has(selectedAppKey)), markAutoLaunched,
    appFrameRef, stopApp, appResource: appDocument?.value, appResourceError: appDocument?.error,
    identityKey, identityVersion: identity.current.version, managementBusy, reportError: onError };
}
