import { useState } from "react";
import { useMutation } from "@tanstack/react-query";
import type { ApiClient, DownstreamAuthentication, ServerSnapshot } from "../../model";
import { apiErrorMessage } from "../../api";

type Draft = { type: "none" | "bearer" | "api-key"; secretRef: string; header: string };

function authenticationDraft(server: ServerSnapshot): Draft {
  const auth = server.config.authentication;
  return { type: auth?.type ?? "none", secretRef: auth?.secretRef ?? "", header: auth?.type === "api-key" ? auth.header : "X-API-Key" };
}

export function useDownstreamAuthentication(server: ServerSnapshot, api: ApiClient, onChanged: () => Promise<void>) {
  const [draft, setDraft] = useState(() => authenticationDraft(server));
  const [error, setError] = useState<string>();
  const save = useMutation({
    mutationKey: ["service-operation", server.id],
    mutationFn: async () => {
      if (draft.type !== "none" && !draft.secretRef.trim()) throw new Error("请填写 Secret 引用。");
      if (draft.type === "api-key" && !draft.header.trim()) throw new Error("请填写 API Key Header 名称。");
      const authentication: DownstreamAuthentication | null = draft.type === "none" ? null
        : draft.type === "bearer" ? { type: "bearer", secretRef: draft.secretRef.trim() }
          : { type: "api-key", secretRef: draft.secretRef.trim(), header: draft.header.trim() };
      const snapshot = await api<ServerSnapshot>(`/api/servers/${encodeURIComponent(server.id)}/authentication`, {
        method: "PUT", body: JSON.stringify(authentication),
      });
      await onChanged();
      if (snapshot.status === "error") throw new Error(snapshot.error ?? "认证配置已保存，但 MCP 连接测试失败。");
    },
  });
  return {
    draft, setDraft, error, busy: save.isPending,
    reset: () => { setDraft(authenticationDraft(server)); setError(undefined); },
    save: async () => {
      setError(undefined);
      try { await save.mutateAsync(); return true; }
      catch (reason) { setError(apiErrorMessage(reason)); return false; }
    },
  };
}
