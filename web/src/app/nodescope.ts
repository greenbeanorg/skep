// The node a part of the interface is about (web run W2). The shell provides
// the selected node (D1 to D3); a guest's page provides its owner (D6).
// Without a provider, the node logged in to: every request is sent as it
// was before the node selector existed.

import { createContext, useContext } from "react";

import type { Query } from "@/api/hooks";
import type { System } from "@/api/types";

export interface NodeScope {
  /**
   * The node parameter for the API's node routes: a member's name or ID.
   * Undefined means the node logged in to, and no parameter is sent (D4).
   */
  node?: string;
  /**
   * The member name the node pages' addresses carry (D2). Undefined means
   * the node logged in to: the addresses carry no parameter.
   */
  linkNode?: string;
  /** The node's name, for display; undefined when it is not known. */
  label?: string;
  /** GET /system of that node; undefined for the node logged in to. */
  system?: Query<System>;
}

export const NodeScopeContext = createContext<NodeScope>({});

/** The node the surrounding part of the interface is about. */
export function useNodeScope(): NodeScope {
  return useContext(NodeScopeContext);
}
