import { useCallback, useEffect, useRef, useState } from "react";
import type { ReadResourceResult } from "@modelcontextprotocol/client";
import { apiErrorMessage } from "../../api";
import { appResourceUri } from "../../lib/mcp-capabilities";
import type { ApiClient, Tool } from "../../model";
import type { McpAppFrameHandle } from "./mcp-app-frame";

/** Preserve the selected App and its launch history across workspace navigation. */
export function useMcpAppSession({ visible, serviceId, connectedAt, identityVersion, tools, api }: {
  visible: boolean;
  serviceId?: string;
  connectedAt?: string;
  identityVersion: number;
  tools: Tool[];
  api: ApiClient;
}) {
  const frameRef = useRef<McpAppFrameHandle>(null);
  const [choice, setChoice] = useState<{ serviceId: string; name: string }>();
  const [launched, setLaunched] = useState<ReadonlySet<string>>(() => new Set());
  const [resourceState, setResourceState] = useState<{ key: string; value?: ReadResourceResult; error?: string }>();
  const selectedName = choice?.serviceId === serviceId ? choice?.name : undefined;
  const selectedTool = tools.find((tool) => tool.name === selectedName) ?? tools[0];
  const stop = useCallback(() => frameRef.current?.stop() ?? Promise.resolve(), []);
  const onSelect = async (tool: Tool) => {
    if (!serviceId) return;
    await stop();
    setChoice({ serviceId, name: tool.name });
  };

  // Reopening or reconnecting a service must not silently invoke a business tool twice.
  const entryKey = serviceId && selectedTool ? JSON.stringify([serviceId, selectedTool.name]) : undefined;
  const onAutoLaunch = () => {
    if (entryKey) setLaunched((previous) => new Set(previous).add(entryKey));
  };
  const uri = appResourceUri(selectedTool);
  const resourceKey = JSON.stringify([serviceId, uri, connectedAt, identityVersion]);
  const resource = resourceState?.key === resourceKey ? resourceState : undefined;
  const loaded = Boolean(resource?.value);
  useEffect(() => {
    if (!visible || loaded || !uri || !serviceId) return;
    const controller = new AbortController();
    void api<ReadResourceResult>(`/api/playground/${encodeURIComponent(serviceId)}/resources/read`, {
      method: "POST", body: JSON.stringify({ uri }), signal: controller.signal,
    }).then((value) => {
      if (!controller.signal.aborted) setResourceState({ key: resourceKey, value });
    }).catch((reason) => {
      if (!controller.signal.aborted) setResourceState({ key: resourceKey, error: apiErrorMessage(reason) });
    });
    return () => controller.abort();
  }, [api, loaded, resourceKey, serviceId, uri, visible]);

  return {
    stop, frameRef, frameKey: JSON.stringify([serviceId, selectedTool?.name, uri, connectedAt, identityVersion]),
    frameProps: {
      tools, selectedTool, resource: resource?.value, resourceError: resource?.error,
      autoLaunch: Boolean(visible && entryKey && !launched.has(entryKey)), onAutoLaunch, onSelect,
    },
  };
}
