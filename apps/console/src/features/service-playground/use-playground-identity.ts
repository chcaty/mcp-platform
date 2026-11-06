import { useEffect, useMemo, useRef, useState } from "react";
import { createApiClient, PLAYGROUND_AUTHORIZATION_HEADER, type ApiClient } from "../../api";
import { playgroundIdentityLabel, resolvedPlaygroundUser, type PlaygroundIdentity } from "./identity";
import { readPreference, writePreference } from "../../lib/preferences";

function readCurrentUser(api: ApiClient, signal?: AbortSignal) {
  return api<unknown>("/api/platform/tools/platform_get_current_user/call", { method: "POST", body: "{}", signal });
}

export function usePlaygroundIdentity(active: boolean) {
  const [token, setToken] = useState(() => readPreference("mcp-playground-token") ?? readPreference("mcp-token") ?? "");
  const [draft, setDraft] = useState(token);
  const [identity, setIdentity] = useState<PlaygroundIdentity>({ status: "loading" });
  const [revision, setRevision] = useState(0);
  const [open, setOpen] = useState(false);
  const request = useRef(0);
  const api = useMemo(() => createApiClient(token, fetch, "/api", PLAYGROUND_AUTHORIZATION_HEADER), [token]);
  const label = playgroundIdentityLabel(identity, Boolean(token));

  useEffect(() => {
    if (!active) return;
    const current = ++request.current;
    const controller = new AbortController();
    setIdentity({ status: "loading" });
    void readCurrentUser(api, controller.signal).then((result) => {
      if (current === request.current) setIdentity({ status: "ready", user: resolvedPlaygroundUser(result) });
    }).catch((reason: unknown) => {
      if (current === request.current) setIdentity({ status: "error", message: reason instanceof Error ? reason.message : String(reason) });
    });
    return () => { request.current++; controller.abort(); };
  }, [active, revision, api]);

  const openDialog = () => { setDraft(token); setOpen(true); setRevision((value) => value + 1); };
  const clear = () => {
    writePreference("mcp-token");
    writePreference("mcp-playground-token");
    setDraft(""); setToken(""); setRevision((value) => value + 1); setOpen(false);
  };
  const save = () => {
    writePreference("mcp-token");
    writePreference("mcp-playground-token", draft.trim() || undefined);
    setToken(draft.trim()); setRevision((value) => value + 1); setOpen(false);
  };

  const testCurrentUser = async (candidateToken: string): Promise<unknown> => {
    // A draft lookup can update the active label only while it still owns it.
    const current = candidateToken === token ? ++request.current : undefined;
    try {
      const result = await readCurrentUser(createApiClient(candidateToken, fetch, "/api", PLAYGROUND_AUTHORIZATION_HEADER));
      const user = resolvedPlaygroundUser(result);
      if (current === request.current) setIdentity({ status: "ready", user });
      return result;
    } catch (reason) {
      if (current === request.current) setIdentity({ status: "error", message: reason instanceof Error ? reason.message : String(reason) });
      throw reason;
    }
  };

  return { token, draft, setDraft, identity, label, open, setOpen, openDialog, clear, save, testCurrentUser, api };
}
