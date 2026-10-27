import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { PlatformAccount } from "./platform-auth";

const ManagementScope = createContext<string | undefined>(undefined);

// No session credential or Playground token belongs in a management cache key.
export function managementScope(account: PlatformAccount): string {
  return JSON.stringify([account.id, account.role, account.enabled, [...account.mcpIds].sort()]);
}

function ScopedQueries({ scope, children }: { scope: string; children: ReactNode }) {
  const [client] = useState(() => new QueryClient({
    defaultOptions: {
      queries: { staleTime: 5_000, gcTime: 5 * 60_000, retry: false, refetchOnWindowFocus: true },
      mutations: { retry: false },
    },
  }));
  useEffect(() => () => { void client.cancelQueries(); client.clear(); }, [client]);
  return <ManagementScope.Provider value={scope}><QueryClientProvider client={client}>{children}</QueryClientProvider></ManagementScope.Provider>;
}

/** A principal/permission change unmounts observers and discards their cache. */
export function ManagementQueryProvider({ scope, children }: { scope: string; children: ReactNode }) {
  return <ScopedQueries key={scope} scope={scope}>{children}</ScopedQueries>;
}

export function useManagementScope(): string {
  const scope = useContext(ManagementScope);
  if (scope === undefined) throw new Error("ManagementQueryProvider is missing");
  return scope;
}
