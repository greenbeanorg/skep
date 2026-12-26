// The one API client of the interface (ADR 0008, decision 5). No page calls
// fetch itself: every request goes through request(), which maps every
// error to an ApiError, tells the session state about a 401, tells the
// connectivity state about the agent and the network, and marks background
// requests so that they do not extend the session (decision 3).
//
// Requests use the browser's defaults for a same-origin fetch: the session
// cookie travels with credentials "same-origin", and the browser adds
// Origin to anything that is not GET or HEAD, which skep-api requires.
// Nothing about the session is kept here.

import type {
  AuditList,
  ErrorResponse,
  Hardware,
  LoginRequest,
  NewUser,
  PasswordChange,
  RoleList,
  SessionResponse,
  System,
  Task,
  TaskDetail,
  TaskList,
  TaskStatus,
  User,
  UserList,
  UserUpdate,
  MediaList,
  StoragePoolList,
  VM,
  VMActionName,
  VMCreate,
  VMCreated,
  VMList,
  VMUpdate,
  DatasetList,
  Metrics,
  SnapshotCreate,
  SnapshotCreated,
  SnapshotList,
  SnapshotRollback,
  VMClone,
  Container,
  ContainerActionName,
  ContainerClone,
  ContainerConsoleLog,
  ContainerCreate,
  ContainerCreated,
  ContainerList,
  ContainerUpdate,
  Template,
  TemplateList,
  Cluster,
  ClusterGuestList,
  ClusterMaintenance,
  BackupJobSetRequest,
  BackupJobView,
  BackupList,
  BackupStarted,
  GuestKind,
  MoveAbortStarted,
  MoveRequest,
  MoveStarted,
  MoveView,
  NodeReplicaList,
  ReplicationSetRequest,
  ReplicationSetResult,
  ReplicationView,
  RestoreRequest,
  RestoreStarted,
  SetAsideList,
} from "./types";

export const API_PREFIX = "/api/v1";

/** The header that marks a request the interface made by itself. */
export const BACKGROUND_HEADER = "X-Skep-Background";

/**
 * The header skep-api sets, to "none", on every answer to an authenticated
 * request while its node has no quorum (step 8d-1, D32).
 */
export const QUORUM_HEADER = "Skep-Quorum";

/** Client-side error codes, next to the API's. */
export const CODE_NETWORK = "network_error";
export const CODE_UNEXPECTED = "unexpected_response";

/** An error returned by the API, or a failure to reach it (status 0). */
export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  readonly requestId: string | undefined;
  readonly details: Record<string, unknown> | undefined;
  /** For 429: seconds to wait, from Retry-After. */
  readonly retryAfter: number | undefined;
  /** The node parameter the request was sent with, if any. */
  readonly node: string | undefined;
  /** The request's method (GET when not given). */
  readonly method: string;

  constructor(
    status: number,
    code: string,
    message: string,
    extra: {
      requestId?: string;
      details?: Record<string, unknown>;
      retryAfter?: number;
      node?: string;
      method?: string;
    } = {},
  ) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
    this.requestId = extra.requestId;
    this.details = extra.details;
    this.retryAfter = extra.retryAfter;
    this.node = extra.node;
    this.method = extra.method ?? "GET";
  }

  /** The API could not be reached at all. */
  get isNetwork(): boolean {
    return this.status === 0;
  }

  /** The session is gone: expired, revoked, or logged out elsewhere. */
  get isUnauthenticated(): boolean {
    return this.status === 401 && this.code === "unauthenticated";
  }

  /** skep-api answers, but the host agent does not. */
  get isAgentUnavailable(): boolean {
    return this.status === 503 && this.code === "agent_unavailable";
  }
}

export function isApiError(err: unknown): err is ApiError {
  return err instanceof ApiError;
}

/** Turns anything thrown into an ApiError, for display. */
export function toApiError(err: unknown): ApiError {
  if (err instanceof ApiError) return err;
  return new ApiError(0, "client_error", "The response could not be processed.");
}

function isErrorResponse(v: unknown): v is ErrorResponse {
  if (typeof v !== "object" || v === null) return false;
  const e = (v as { error?: unknown }).error;
  return (
    typeof e === "object" &&
    e !== null &&
    typeof (e as { code?: unknown }).code === "string" &&
    typeof (e as { message?: unknown }).message === "string"
  );
}

export interface RequestOptions {
  method?: "GET" | "POST" | "PUT" | "DELETE";
  /** JSON body. */
  body?: unknown;
  signal?: AbortSignal;
  /**
   * The request was not caused by the user (a timer, a refetch on focus).
   * It carries the background header and is not counted as activity for
   * the idle warning.
   */
  background?: boolean;
}

/** What the client reports to whoever listens (the session and connectivity state). */
export interface ClientEvents {
  /** A request got 401 unauthenticated. The login endpoint never reports this. */
  onUnauthenticated: (error: ApiError, background: boolean) => void;
  /** Every finished request, for the connectivity banner. */
  onOutcome: (outcome: Outcome) => void;
  /** A request the user caused was sent, for the idle warning. */
  onUserRequest: (at: number) => void;
  /**
   * An answer to an authenticated request arrived: whether it carried
   * Skep-Quorum: none. Not reported for the login, for a 401, or when
   * skep-api could not be reached (web run W1, D7).
   */
  onQuorum: (none: boolean) => void;
}

export type Outcome = "ok" | "agent_unavailable" | "unreachable";

const listeners: Partial<ClientEvents> = {};

/** Registers the listeners. Returns a function that removes them. */
export function listen(events: Partial<ClientEvents>): () => void {
  Object.assign(listeners, events);
  return () => {
    for (const key of Object.keys(events) as (keyof ClientEvents)[]) {
      if (listeners[key] === events[key]) delete listeners[key];
    }
  };
}

/** The header skep-api sets on a forwarded answer: the serving node's ID. */
export const NODE_HEADER = "Skep-Node";

/** The query parameter that names the node a request is about. */
export const NODE_PARAM = "node";

/**
 * The one place that adds the node parameter (web run W2, D4). Only the
 * calls below for the routes that take it (the node's own routes: system,
 * tasks, VM and container lists and creates, storage, metrics) pass a
 * node here; no other call can. No node, or an empty one, leaves the path
 * as it is: the request is served by the node logged in to, as before.
 */
export function withNode(path: string, node: string | undefined): string {
  if (!node) return path;
  return `${path}${path.includes("?") ? "&" : "?"}${NODE_PARAM}=${encodeURIComponent(node)}`;
}

/** A decoded answer and the node that served it (the Skep-Node header; absent when served here). */
export interface Served<T> {
  body: T;
  servedBy: string | undefined;
}

/** Performs one request against /api/v1 and returns the decoded body. */
export async function request<T>(path: string, options: RequestOptions = {}): Promise<T> {
  return (await send<T>(path, options)).body;
}

/**
 * A request about a node: the path gets the node parameter (withNode), and
 * an error remembers the node it was sent to, so that it can be described
 * as being about that node.
 */
function atNode<T>(path: string, node: string | undefined, options: RequestOptions = {}): Promise<T> {
  return send<T>(withNode(path, node), options, node).then((r) => r.body);
}

/** request(), also returning the node that served the answer. */
export function requestServed<T>(path: string, options: RequestOptions = {}): Promise<Served<T>> {
  return send<T>(path, options);
}

async function send<T>(path: string, options: RequestOptions = {}, node?: string): Promise<Served<T>> {
  const method = options.method ?? "GET";
  const headers: Record<string, string> = { Accept: "application/json" };
  if (options.body !== undefined) headers["Content-Type"] = "application/json";
  if (options.background) headers[BACKGROUND_HEADER] = "1";
  else listeners.onUserRequest?.(Date.now());

  let resp: Response;
  try {
    resp = await fetch(API_PREFIX + path, {
      method,
      headers,
      body: options.body === undefined ? undefined : JSON.stringify(options.body),
      signal: options.signal,
      credentials: "same-origin",
      redirect: "error",
    });
  } catch (err) {
    if (err instanceof DOMException && err.name === "AbortError") throw err;
    listeners.onOutcome?.("unreachable");
    throw new ApiError(0, CODE_NETWORK, "skep-api cannot be reached.", { node, method });
  }

  const servedBy = resp.headers.get(NODE_HEADER)?.trim() || undefined;

  // The login is not an authenticated request and a 401 is no answer
  // about the node: neither says anything about the quorum.
  if (path !== "/auth/login" && resp.status !== 401) {
    listeners.onQuorum?.(resp.headers.get(QUORUM_HEADER)?.trim().toLowerCase() === "none");
  }

  let body: unknown;
  if (resp.status !== 204) {
    const text = await resp.text();
    if (text !== "") {
      try {
        body = JSON.parse(text);
      } catch {
        body = undefined;
      }
    }
  }

  if (!resp.ok) {
    let error: ApiError;
    if (isErrorResponse(body)) {
      const retry = resp.headers.get("Retry-After");
      error = new ApiError(resp.status, body.error.code, body.error.message, {
        requestId: body.error.request_id,
        details: body.error.details,
        retryAfter: retry !== null && /^\d+$/.test(retry) ? Number(retry) : undefined,
        node,
        method,
      });
    } else {
      error = new ApiError(resp.status, CODE_UNEXPECTED, `The API answered with HTTP ${resp.status}.`, {
        requestId: resp.headers.get("X-Request-ID") ?? undefined,
        node,
        method,
      });
    }
    listeners.onOutcome?.(error.isAgentUnavailable ? "agent_unavailable" : "ok");
    if (error.isUnauthenticated && path !== "/auth/login") {
      listeners.onUnauthenticated?.(error, options.background === true);
    }
    throw error;
  }
  listeners.onOutcome?.("ok");
  if (resp.status === 204) return { body: undefined as T, servedBy };
  if (body === undefined) {
    throw new ApiError(resp.status, CODE_UNEXPECTED, "The API answered with something that is not JSON.", {
      requestId: resp.headers.get("X-Request-ID") ?? undefined,
      node,
      method,
    });
  }
  return { body: body as T, servedBy };
}

export interface TaskQuery {
  status?: TaskStatus;
  limit?: number;
  cursor?: string;
}

/** Builds the path of the task list for a query. */
export function tasksPath(q: TaskQuery = {}): string {
  const params = new URLSearchParams();
  if (q.status) params.set("status", q.status);
  if (q.limit) params.set("limit", String(q.limit));
  if (q.cursor) params.set("cursor", q.cursor);
  const qs = params.toString();
  return qs ? `/tasks?${qs}` : "/tasks";
}

export interface AuditQuery {
  limit?: number;
  cursor?: string;
}

export function auditPath(q: AuditQuery = {}): string {
  const params = new URLSearchParams();
  if (q.limit) params.set("limit", String(q.limit));
  if (q.cursor) params.set("cursor", q.cursor);
  const qs = params.toString();
  return qs ? `/audit?${qs}` : "/audit";
}

export interface DatasetQuery {
  pool?: string;
  limit?: number;
  cursor?: string;
}

export function datasetsPath(q: DatasetQuery = {}): string {
  const params = new URLSearchParams();
  if (q.pool) params.set("pool", q.pool);
  if (q.limit) params.set("limit", String(q.limit));
  if (q.cursor) params.set("cursor", q.cursor);
  const qs = params.toString();
  return qs ? `/storage/datasets?${qs}` : "/storage/datasets";
}

/** Options of a read call. */
export interface ReadOptions {
  signal?: AbortSignal;
  background?: boolean;
}

/**
 * Options of a read call on a route about a node: `node` names the member
 * (its name or ID) the request is about; absent, the node logged in to.
 */
export interface NodeReadOptions extends ReadOptions {
  node?: string;
}

/** The read options without the node, for request(). */
function readOnly({ signal, background }: NodeReadOptions): ReadOptions {
  return { signal, background };
}

const enc = encodeURIComponent;

/** Every endpoint of the API the interface uses, typed. */
export const api = {
  // Session (ADR 0008, decision 2). The login asks for a cookie session by
  // sending no "session" field; the token never reaches JavaScript.
  session: (o: ReadOptions = {}) => request<SessionResponse>("/auth/session", readOnly(o)),
  login: (req: LoginRequest) => request<SessionResponse>("/auth/login", { method: "POST", body: req }),
  logout: () => request<void>("/auth/logout", { method: "POST" }),
  changePassword: (req: PasswordChange) => request<void>("/auth/password", { method: "PUT", body: req }),

  // The node. GET /system takes the node parameter; the hardware names
  // its node by ID in the path and takes none.
  system: (o: NodeReadOptions = {}) => atNode<System>("/system", o.node, readOnly(o)),
  hardware: (nodeId: string, o: ReadOptions = {}) => request<Hardware>(`/nodes/${enc(nodeId)}/hardware`, readOnly(o)),

  // Tasks, on the node that runs them.
  tasks: (q: TaskQuery = {}, o: NodeReadOptions = {}) => atNode<TaskList>(tasksPath(q), o.node, readOnly(o)),
  task: (id: string, o: NodeReadOptions = {}) => atNode<TaskDetail>(`/tasks/${enc(id)}`, o.node, readOnly(o)),
  cancelTask: (id: string, node?: string) => atNode<Task>(`/tasks/${enc(id)}/cancel`, node, { method: "POST" }),

  // Users, roles, and the access audit log.
  users: (o: ReadOptions = {}) => request<UserList>("/users", readOnly(o)),
  user: (id: string, o: ReadOptions = {}) => request<User>(`/users/${enc(id)}`, readOnly(o)),
  createUser: (req: NewUser) => request<User>("/users", { method: "POST", body: req }),
  updateUser: (id: string, req: UserUpdate) => request<User>(`/users/${enc(id)}`, { method: "PUT", body: req }),
  deleteUser: (id: string) => request<void>(`/users/${enc(id)}`, { method: "DELETE" }),
  roles: (o: ReadOptions = {}) => request<RoleList>("/roles", readOnly(o)),
  audit: (q: AuditQuery = {}, o: ReadOptions = {}) => request<AuditList>(auditPath(q), readOnly(o)),

  // Virtual machines and the storage they may use (ADR 0009). Every write
  // answers with the task that carries it out. The list and the create are
  // about a node; a VM's own routes are served by its owner and take no
  // node.
  vms: (o: NodeReadOptions = {}) => atNode<VMList>("/vms?limit=200", o.node, readOnly(o)),
  vm: (id: string, o: ReadOptions = {}) => request<VM>(`/vms/${enc(id)}`, readOnly(o)),
  vmServed: (id: string, o: ReadOptions = {}) => requestServed<VM>(`/vms/${enc(id)}`, readOnly(o)),
  createVM: (req: VMCreate, node?: string) => atNode<VMCreated>("/vms", node, { method: "POST", body: req }),
  updateVM: (id: string, req: VMUpdate) => request<Task>(`/vms/${enc(id)}`, { method: "PUT", body: req }),
  deleteVM: (id: string) => request<Task>(`/vms/${enc(id)}`, { method: "DELETE" }),
  vmAction: (id: string, action: VMActionName, timeout?: number) =>
    request<Task>(`/vms/${enc(id)}/actions`, { method: "POST", body: timeout ? { action, timeout } : { action } }),
  storagePools: (o: NodeReadOptions = {}) => atNode<StoragePoolList>("/storage/pools", o.node, readOnly(o)),
  media: (o: NodeReadOptions = {}) => atNode<MediaList>("/storage/media", o.node, readOnly(o)),

  // Snapshots, rollback, and linked clones (ADR 0010 decisions 2 and 3).
  snapshots: (vmId: string, o: ReadOptions = {}) => request<SnapshotList>(`/vms/${enc(vmId)}/snapshots`, readOnly(o)),
  createSnapshot: (vmId: string, req: SnapshotCreate) =>
    request<SnapshotCreated>(`/vms/${enc(vmId)}/snapshots`, { method: "POST", body: req }),
  rollbackSnapshot: (vmId: string, snapId: string, req: SnapshotRollback) =>
    request<Task>(`/vms/${enc(vmId)}/snapshots/${enc(snapId)}/rollback`, { method: "POST", body: req }),
  deleteSnapshot: (vmId: string, snapId: string) =>
    request<Task>(`/vms/${enc(vmId)}/snapshots/${enc(snapId)}`, { method: "DELETE" }),
  cloneVM: (vmId: string, req: VMClone) => request<VMCreated>(`/vms/${enc(vmId)}/clone`, { method: "POST", body: req }),

  // The storage inventory and current resource use (ADR 0010 decisions 1
  // and 15).
  datasets: (q: DatasetQuery = {}, o: NodeReadOptions = {}) => atNode<DatasetList>(datasetsPath(q), o.node, readOnly(o)),
  metrics: (o: NodeReadOptions = {}) => atNode<Metrics>("/metrics", o.node, readOnly(o)),

  // Jails and the templates they are made from (ADR 0010 decisions 7 to
  // 13). Every write answers with the task that carries it out.
  templates: (o: NodeReadOptions = {}) => atNode<TemplateList>("/storage/templates?limit=200", o.node, readOnly(o)),
  template: (id: string, o: NodeReadOptions = {}) => atNode<Template>(`/storage/templates/${enc(id)}`, o.node, readOnly(o)),
  containers: (o: NodeReadOptions = {}) => atNode<ContainerList>("/containers?limit=200", o.node, readOnly(o)),
  container: (id: string, o: ReadOptions = {}) => request<Container>(`/containers/${enc(id)}`, readOnly(o)),
  containerServed: (id: string, o: ReadOptions = {}) => requestServed<Container>(`/containers/${enc(id)}`, readOnly(o)),
  createContainer: (req: ContainerCreate, node?: string) =>
    atNode<ContainerCreated>("/containers", node, { method: "POST", body: req }),
  updateContainer: (id: string, req: ContainerUpdate) => request<Task>(`/containers/${enc(id)}`, { method: "PUT", body: req }),
  deleteContainer: (id: string) => request<Task>(`/containers/${enc(id)}`, { method: "DELETE" }),
  containerAction: (id: string, action: ContainerActionName) =>
    request<Task>(`/containers/${enc(id)}/actions`, { method: "POST", body: { action } }),
  containerConsoleLog: (id: string, o: ReadOptions = {}) =>
    request<ContainerConsoleLog>(`/containers/${enc(id)}/console-log`, readOnly(o)),
  containerSnapshots: (id: string, o: ReadOptions = {}) =>
    request<SnapshotList>(`/containers/${enc(id)}/snapshots`, readOnly(o)),
  createContainerSnapshot: (id: string, req: SnapshotCreate) =>
    request<SnapshotCreated>(`/containers/${enc(id)}/snapshots`, { method: "POST", body: req }),
  rollbackContainerSnapshot: (id: string, snapId: string, req: SnapshotRollback) =>
    request<Task>(`/containers/${enc(id)}/snapshots/${enc(snapId)}/rollback`, { method: "POST", body: req }),
  deleteContainerSnapshot: (id: string, snapId: string) =>
    request<Task>(`/containers/${enc(id)}/snapshots/${enc(snapId)}`, { method: "DELETE" }),
  cloneContainer: (id: string, req: ContainerClone) =>
    request<ContainerCreated>(`/containers/${enc(id)}/clone`, { method: "POST", body: req }),

  // The cluster as this node sees it (web run W1). Maintenance takes no
  // body; it is sent once per call and never repeated here (D5).
  cluster: (o: ReadOptions = {}) => request<Cluster>("/cluster", readOnly(o)),
  clusterGuests: (o: ReadOptions = {}) => request<ClusterGuestList>("/cluster/guests", readOnly(o)),
  setMaintenance: (name: string, on: boolean) =>
    request<ClusterMaintenance>(`/cluster/members/${enc(name)}/maintenance`, { method: on ? "POST" : "DELETE" }),

  // Replication and backups of a guest (ADR 0014, step 9a-4, D5). A guest's
  // routes are served by its owner and take no node; each change is sent
  // once and never repeated here (D7).
  replication: (kind: GuestKind, id: string, o: ReadOptions = {}) =>
    request<ReplicationView>(`${guestPath(kind, id)}/replication`, readOnly(o)),
  setReplication: (kind: GuestKind, id: string, req: ReplicationSetRequest) =>
    request<ReplicationSetResult>(`${guestPath(kind, id)}/replication`, { method: "PUT", body: req }),
  runReplication: (kind: GuestKind, id: string) => request<Task>(`${guestPath(kind, id)}/replication/run`, { method: "POST" }),
  backupGuest: (kind: GuestKind, id: string) => request<BackupStarted>(`${guestPath(kind, id)}/backups`, { method: "POST" }),
  backupJob: (kind: GuestKind, id: string, o: ReadOptions = {}) =>
    request<BackupJobView>(`${guestPath(kind, id)}/backup-job`, readOnly(o)),
  setBackupJob: (kind: GuestKind, id: string, req: BackupJobSetRequest) =>
    request<BackupJobView>(`${guestPath(kind, id)}/backup-job`, { method: "PUT", body: req }),

  // A planned move, on the guest's routes: skep-api serves them on the
  // guest's owner, and none takes a node (ADR 0014 amendment 11, D5).
  move: (kind: GuestKind, id: string, o: ReadOptions = {}) => request<MoveView>(`${guestPath(kind, id)}/move`, readOnly(o)),
  startMove: (kind: GuestKind, id: string, req: MoveRequest) =>
    request<MoveStarted>(`${guestPath(kind, id)}/move`, { method: "POST", body: req }),
  abortMove: (kind: GuestKind, id: string, moveId: string) =>
    request<MoveAbortStarted>(`${guestPath(kind, id)}/move/abort`, { method: "POST", body: { move_id: moveId } }),

  // What a node holds (D5): its backup files, the replicas it keeps and its
  // set-aside copies, read and changed on that node (the node parameter).
  backups: (o: NodeReadOptions = {}) => atNode<BackupList>("/backups", o.node, readOnly(o)),
  restoreBackup: (req: RestoreRequest, node?: string) =>
    atNode<RestoreStarted>("/backups/restore", node, { method: "POST", body: req }),
  replicas: (o: NodeReadOptions = {}) => atNode<NodeReplicaList>("/replicas", o.node, readOnly(o)),
  discardReplica: (guestId: string, node?: string) => atNode<Task>(`/replicas/${enc(guestId)}`, node, { method: "DELETE" }),
  setAside: (o: NodeReadOptions = {}) => atNode<SetAsideList>("/ha/set-aside", o.node, readOnly(o)),
  discardSetAside: (id: string, guestId: string, node?: string) =>
    atNode<Task>(`/ha/set-aside/${enc(id)}/discard`, node, { method: "POST", body: { guest_id: guestId } }),
};

/** A guest's own path: /vms/{id} or /containers/{id}. */
export function guestPath(kind: GuestKind, id: string): string {
  return `${kind === "vm" ? "/vms" : "/containers"}/${enc(id)}`;
}

/**
 * The WebSocket address of a VM's serial console, on this origin. The
 * browser sends the session cookie and Origin with the handshake, which
 * skep-api checks like any other request.
 */
export function consoleURL(vmId: string, loc: Pick<Location, "protocol" | "host"> = window.location): string {
  const scheme = loc.protocol === "https:" ? "wss:" : "ws:";
  return `${scheme}//${loc.host}${API_PREFIX}/vms/${enc(vmId)}/console/serial`;
}

/** Reports a keystroke in the console as user activity, for the idle warning. */
export function reportActivity(): void {
  listeners.onUserRequest?.(Date.now());
}
