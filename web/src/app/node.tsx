// The node selector's state (web run W2, D1 to D4, D6): which member the
// node pages show, kept in the page's address as ?node=<member name> and
// nowhere else; the members, from GET /cluster; the node logged in to; and
// the scope every node-aware request and link reads.

import { createContext, useCallback, useContext, useEffect, useMemo, type ReactNode } from "react";
import { Link, useLocation, useNavigate, type LinkProps } from "react-router";

import { api, NODE_PARAM, type NodeReadOptions } from "@/api/client";
import { useQuery, type Query, type QueryOptions } from "@/api/hooks";
import { PERMISSIONS, type Cluster, type ClusterMember, type Task } from "@/api/types";
import { NodeScopeContext, useNodeScope, type NodeScope } from "@/app/nodescope";
import { useSession } from "@/app/session";
import { SYSTEM_REFRESH_MS, useHomeSystem } from "@/app/system";

/**
 * The node pages (D3): their address keeps the selection, and the links
 * between them carry it. A guest's page is one too: it keeps the selection
 * in its address, though its own requests go to its owner (D6). Every
 * other page (cluster, nodes, users, settings, account) ignores it (D10).
 */
const NODE_PAGES = ["/vms", "/containers", "/storage", "/tasks"];

/** Whether a pathname is a node page (D3). */
export function isNodePage(pathname: string): boolean {
  if (pathname === "/" || pathname === "") return true;
  return NODE_PAGES.some((p) => pathname === p || pathname.startsWith(`${p}/`));
}

/** The selected member name in an address's query string; undefined when none. */
export function selectedIn(search: string): string | undefined {
  const value = new URLSearchParams(search).get(NODE_PARAM);
  return value ? value : undefined;
}

/**
 * A link target with the selection kept (D2): the node parameter is added to
 * a node page's address when a node is given, and to nothing else. Other
 * query parameters and the fragment are kept.
 */
export function nodePath(to: string, node: string | undefined): string {
  const hashAt = to.indexOf("#");
  const hash = hashAt >= 0 ? to.slice(hashAt) : "";
  const rest = hashAt >= 0 ? to.slice(0, hashAt) : to;
  const queryAt = rest.indexOf("?");
  const pathname = queryAt >= 0 ? rest.slice(0, queryAt) : rest;
  const params = new URLSearchParams(queryAt >= 0 ? rest.slice(queryAt + 1) : "");
  params.delete(NODE_PARAM);
  if (node && isNodePage(pathname)) params.set(NODE_PARAM, node);
  const qs = params.toString();
  return `${pathname}${qs ? `?${qs}` : ""}${hash}`;
}

/**
 * Where choosing a node leads from a page: the same node page, or the list a
 * detail page belongs to (a task or a guest of one node is not on another);
 * from a page that ignores the selection, the dashboard.
 */
export function selectionTarget(pathname: string): string {
  for (const p of NODE_PAGES) {
    if (pathname.startsWith(`${p}/`)) return p;
  }
  return isNodePage(pathname) ? pathname : "/";
}

/** The members in name order (D1). */
export function membersByName(members: ClusterMember[]): ClusterMember[] {
  return [...members].sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
}

/** What the shell knows about the cluster's nodes. */
export interface ClusterNodes {
  /** GET /cluster; undefined when the role cannot read it (system:read). */
  cluster: Query<Cluster> | undefined;
  /** The members in name order; empty while unknown. */
  members: ClusterMember[];
  /** The node logged in to: its ID (from GET /system) and member name (from GET /cluster). */
  homeId: string | undefined;
  homeName: string | undefined;
  /** The member name of a node ID, if it is a known member. */
  nameOf: (id: string) => string | undefined;
  /** The member name in the address, when the page is a node page and it is not the node logged in to. */
  selected: string | undefined;
  /** Chooses a member by name; undefined, or the node logged in to, clears the selection. */
  select: (name: string | undefined) => void;
  /** Returns to the node logged in to; undefined while no node is selected. */
  goHome: (() => void) | undefined;
}

const ClusterNodesContext = createContext<ClusterNodes | undefined>(undefined);

/** How often the shell reads GET /cluster for the selector, in the background (D11). */
export const MEMBERS_REFRESH_MS = 30_000;

const NO_NODES: ClusterNodes = {
  cluster: undefined,
  members: [],
  homeId: undefined,
  homeName: undefined,
  nameOf: () => undefined,
  selected: undefined,
  select: () => undefined,
  goHome: undefined,
};

/** The cluster's nodes and the selection; outside the shell, nothing selected. */
export function useClusterNodes(): ClusterNodes {
  return useContext(ClusterNodesContext) ?? NO_NODES;
}

/**
 * Provides the selection and the selected node's scope to the shell and its
 * pages. It reads GET /cluster for the members (a background poll) and,
 * while another node is selected, that node's GET /system for the top bar
 * and the pages.
 */
export function NodeSelectionProvider({ children }: { children: ReactNode }) {
  const { can } = useSession();
  const canCluster = can(PERMISSIONS.systemRead);
  const cluster = useQuery(canCluster ? "cluster" : null, (o) => api.cluster(o), { refreshMs: MEMBERS_REFRESH_MS });
  const home = useHomeSystem();
  const location = useLocation();
  const navigate = useNavigate();

  const homeId = home.data?.node_id || cluster.data?.node_id || undefined;
  const homeName = cluster.data?.node_name || undefined;
  const inAddress = isNodePage(location.pathname) ? selectedIn(location.search) : undefined;
  // The node logged in to, named in the address, is no selection.
  const selected = inAddress !== undefined && inAddress !== homeName ? inAddress : undefined;

  // An address naming the node logged in to is rewritten without it, so
  // that a selection always means another node.
  useEffect(() => {
    if (inAddress !== undefined && homeName !== undefined && inAddress === homeName) {
      void navigate(nodePath(`${location.pathname}${location.search}${location.hash}`, undefined), { replace: true });
    }
  }, [inAddress, homeName, location.pathname, location.search, location.hash, navigate]);

  const members = useMemo(() => membersByName(cluster.data?.members ?? []), [cluster.data]);
  const nameOf = useCallback(
    (id: string) => (id === cluster.data?.node_id ? cluster.data.node_name : members.find((m) => m.id === id)?.name),
    [cluster.data, members],
  );

  const select = useCallback(
    (name: string | undefined) => {
      const target = selectionTarget(location.pathname);
      const keep = target === location.pathname ? location.search : "";
      void navigate(nodePath(`${target}${keep}`, name && name !== homeName ? name : undefined));
    },
    [location.pathname, location.search, homeName, navigate],
  );
  const goHome = useMemo(() => (selected ? () => select(undefined) : undefined), [selected, select]);

  const system = useQuery(selected ? `system@${selected}` : null, (o) => api.system({ ...o, node: selected }), {
    refreshMs: SYSTEM_REFRESH_MS,
  });

  const nodes = useMemo<ClusterNodes>(
    () => ({ cluster: canCluster ? cluster : undefined, members, homeId, homeName, nameOf, selected, select, goHome }),
    [canCluster, cluster, members, homeId, homeName, nameOf, selected, select, goHome],
  );
  const scope = useMemo<NodeScope>(
    () => (selected ? { node: selected, linkNode: selected, label: selected, system } : { label: homeName }),
    [selected, system, homeName],
  );
  return (
    <ClusterNodesContext.Provider value={nodes}>
      <NodeScopeContext.Provider value={scope}>{children}</NodeScopeContext.Provider>
    </ClusterNodesContext.Provider>
  );
}

/**
 * The scope of a node by ID: the node logged in to (no parameter, D4), or a
 * member, named by ID in requests and by name in addresses.
 */
export function useNodeById(id: string | undefined): { node?: string; linkNode?: string; label?: string } {
  const { homeId, homeName, nameOf } = useClusterNodes();
  // While the node logged in to is not known, nothing is sent: a request
  // that names this node would be served here anyway.
  if (!id || homeId === undefined || id === homeId) return { label: homeName };
  const name = nameOf(id);
  return { node: id, linkNode: name ?? id, label: name ?? id };
}

/**
 * The page of a guest owned by another node (D6): its owner's scope, for
 * what the page reads about that node (its system document, its tasks, its
 * media and templates, its metrics) and for its links. The guest's own
 * requests carry no node: skep-api routes them to the owner. `servedBy` is
 * the Skep-Node header of the guest's own GET: absent when this node
 * served it.
 */
export function GuestScope({ servedBy, children }: { servedBy: string | undefined; children: ReactNode }) {
  const owner = useNodeById(servedBy);
  const system = useQuery(owner.node ? `system@${owner.node}` : null, (o) => api.system({ ...o, node: owner.node }), {
    refreshMs: SYSTEM_REFRESH_MS,
  });
  const { node, linkNode, label } = owner;
  const scope = useMemo<NodeScope>(
    () => (node ? { node, linkNode, label, system } : { label }),
    [node, linkNode, label, system],
  );
  return <NodeScopeContext.Provider value={scope}>{children}</NodeScopeContext.Provider>;
}

/**
 * useQuery for a call about the node in scope (D4): the key gets the node,
 * so that another selection fetches again, and the call gets the node
 * parameter. For the node logged in to both are as they were: the same key
 * and no parameter.
 */
export function useNodeQuery<T>(
  key: string | null,
  fetcher: (options: NodeReadOptions) => Promise<T>,
  options: QueryOptions = {},
): Query<T> {
  return useQueryAt(useNodeScope().node, key, fetcher, options);
}

/** useNodeQuery for a given node (a member's name or ID; undefined: the node logged in to). */
export function useQueryAt<T>(
  node: string | undefined,
  key: string | null,
  fetcher: (options: NodeReadOptions) => Promise<T>,
  options: QueryOptions = {},
): Query<T> {
  return useQuery(key === null ? null : node ? `${key}@${node}` : key, (o) => fetcher({ ...o, node }), options);
}

/** A task's node: a member other than the node logged in to, by its task's node_id. */
export function useTaskNode(task: Pick<Task, "node_id"> | undefined): { node?: string; linkNode?: string; label?: string } {
  return useNodeById(task?.node_id);
}

/** Link targets with the scope's node kept on node pages (D2). */
export function useNodePath(): (to: string) => string {
  const { linkNode } = useNodeScope();
  return useCallback((to: string) => nodePath(to, linkNode), [linkNode]);
}

/**
 * A Link that keeps the scope's node on node pages (D2). `at` names another
 * node's scope instead (a task's node, from useTaskNode): its linkNode,
 * undefined for the node logged in to.
 */
export function NodeLink({ to, at, ...rest }: Omit<LinkProps, "to"> & { to: string; at?: { linkNode?: string } }) {
  const scope = useNodeScope();
  return <Link {...rest} to={nodePath(to, (at ?? scope).linkNode)} />;
}
