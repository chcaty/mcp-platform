import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";

const ManagementScope = createContext<string | undefined>(undefined);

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

/** Console queries share one cache namespace, independent of model or Playground credentials. */
export function ManagementQueryProvider({ scope = "console", children }: { scope?: string; children: ReactNode }) {
  return <ScopedQueries key={scope} scope={scope}>{children}</ScopedQueries>;
}

export function useManagementScope(): string {
  const scope = useContext(ManagementScope);
  if (scope === undefined) throw new Error("ManagementQueryProvider is missing");
  return scope;
}
