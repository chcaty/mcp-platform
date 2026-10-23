import { useEffect, useMemo, useRef, useState } from "react";
import { createApiClient, PLAYGROUND_AUTHORIZATION_HEADER } from "../../api";
import { playgroundIdentityLabel, resolvedPlaygroundUser, type PlaygroundIdentity } from "./identity";

export function usePlaygroundIdentity(connecting: boolean, stopApp: () => Promise<void>) {
  const [token, setToken] = useState(() => localStorage.getItem("mcp-playground-token") ?? localStorage.getItem("mcp-token") ?? "");
  const [draft, setDraft] = useState(token);
  const [identity, setIdentity] = useState<PlaygroundIdentity>({ status: "loading" });
  const [revision, setRevision] = useState(0);
  const [open, setOpen] = useState(false);
  const request = useRef(0);
  const api = useMemo(() => createApiClient(token, fetch, "/api", PLAYGROUND_AUTHORIZATION_HEADER), [token]);
  const label = playgroundIdentityLabel(identity, Boolean(token));

  useEffect(() => {
    if (connecting) return;
    const current = ++request.current;
    setIdentity({ status: "loading" });
    void api<unknown>("/api/platform/tools/platform_get_current_user/call", {
      method: "POST", body: "{}",
    }).then((result) => {
      if (current === request.current) setIdentity({ status: "ready", user: resolvedPlaygroundUser(result) });
    }).catch((reason: unknown) => {
      if (current === request.current) setIdentity({ status: "error", message: reason instanceof Error ? reason.message : String(reason) });
    });
    return () => { request.current++; };
  }, [connecting, revision, api]);

  const openDialog = () => { setDraft(token); setOpen(true); setRevision((value) => value + 1); };
  const clear = () => { void stopApp().then(() => {
    localStorage.removeItem("mcp-token");
    localStorage.removeItem("mcp-playground-token");
    setDraft(""); setToken(""); setRevision((value) => value + 1); setOpen(false);
  }); };
  const save = () => { void stopApp().then(() => {
    localStorage.removeItem("mcp-token");
    if (draft.trim()) localStorage.setItem("mcp-playground-token", draft.trim());
    else localStorage.removeItem("mcp-playground-token");
    setToken(draft.trim()); setRevision((value) => value + 1); setOpen(false);
  }); };

  const testCurrentUser = async (candidateToken: string): Promise<unknown> => {
    try {
      const result = await createApiClient(candidateToken, fetch, "/api", PLAYGROUND_AUTHORIZATION_HEADER)<unknown>("/api/platform/tools/platform_get_current_user/call", {
        method: "POST", body: "{}",
      });
      const user = resolvedPlaygroundUser(result);
      if (candidateToken === token) {
        request.current++;
        setIdentity({ status: "ready", user });
      }
      return result;
    } catch (reason) {
      if (candidateToken === token) {
        request.current++;
        setIdentity({ status: "error", message: reason instanceof Error ? reason.message : String(reason) });
      }
      throw reason;
    }
  };

  return { token, draft, setDraft, identity, label, open, setOpen, openDialog, clear, save, testCurrentUser, api };
}
