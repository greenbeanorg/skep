// One shared poll of GET /system for the app shell and the pages that show
// the node (the dashboard, the node page, settings). It is the single
// cached resource of the interface; a data-fetching library is
// reconsidered when more are needed (ADR 0008, decision 8).
//
// This poll is always the node logged in to. With another node selected
// (web run W2), or on the page of another node's guest, useSystem() returns
// that node's system document, which the scope's provider reads.

import { createContext, useContext, type ReactNode } from "react";

import { api } from "@/api/client";
import { useQuery, type Query } from "@/api/hooks";
import type { System } from "@/api/types";
import { useNodeScope } from "@/app/nodescope";

const SystemContext = createContext<Query<System> | undefined>(undefined);

export const SYSTEM_REFRESH_MS = 15_000;

export function SystemProvider({ children, enabled }: { children: ReactNode; enabled: boolean }) {
  const query = useQuery(enabled ? "system" : null, (o) => api.system(o), { refreshMs: SYSTEM_REFRESH_MS });
  return <SystemContext.Provider value={query}>{children}</SystemContext.Provider>;
}

/** GET /system of the node logged in to, whatever node is selected. */
export function useHomeSystem(): Query<System> {
  const ctx = useContext(SystemContext);
  if (!ctx) throw new Error("useSystem must be used inside SystemProvider");
  return ctx;
}

/** GET /system of the node this part of the interface is about (web run W2, D3). */
export function useSystem(): Query<System> {
  const home = useHomeSystem();
  return useNodeScope().system ?? home;
}
