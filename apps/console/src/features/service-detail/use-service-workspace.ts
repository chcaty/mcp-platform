import { useCallback, useMemo, useRef, useState } from "react";
import { useIsMutating } from "@tanstack/react-query";
import type { ApiClient, ServerSnapshot } from "../../model";
import type { ServiceTab } from "../../app/navigation/console-location";
import { appResourceUri, isAppOnlyTool } from "../../lib/mcp-capabilities";
import { auditToolDeclarations } from "../tool-declarations/audit";
import { useMcpAppSession } from "../mcp-app/use-mcp-app-session";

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
  const [tabChoice, setTabChoice] = useState<{ serviceId?: string; value: ServiceTab } | undefined>(
    initialTab ? { serviceId: selectedId, value: initialTab } : undefined);
  // A local epoch remounts identity-bound panels without putting a credential
  // into React keys, management caches or navigation state.
  const identity = useRef({ key: identityKey, version: 0 });
  if (identity.current.key !== identityKey) identity.current = { key: identityKey, version: identity.current.version + 1 };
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
  const app = useMcpAppSession({
    visible: active && serviceTab === "app", serviceId, connectedAt: selected?.protocol?.connectedAt,
    identityVersion: identity.current.version, tools: appTools, api: playgroundApi,
  });
  const managementBusy = useIsMutating({ mutationKey: ["service-operation", serviceId] }) > 0;
  return { selectedId, selected, tools, app, declarationReport, appToolCount: appTools.length, serviceTabs, serviceTab, setServiceTab, requestTab, urlTab,
    identityKey, identityVersion: identity.current.version, managementBusy, reportError: onError };
}
