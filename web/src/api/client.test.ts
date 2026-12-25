import { afterEach, describe, expect, it, vi } from "vitest";

import { api, ApiError, auditPath, BACKGROUND_HEADER, listen, request, tasksPath, withNode } from "./client";

function respond(status: number, body: unknown, headers: Record<string, string> = {}): ReturnType<typeof vi.fn> {
  const fn = vi.fn(
    async () =>
      new Response(status === 204 ? null : typeof body === "string" ? body : JSON.stringify(body), {
        status,
        headers: { "Content-Type": "application/json", ...headers },
      }),
  );
  vi.stubGlobal("fetch", fn);
  return fn;
}

function lastInit(fn: ReturnType<typeof vi.fn>): RequestInit {
  const call = fn.mock.calls.at(-1) as [string, RequestInit] | undefined;
  if (!call) throw new Error("fetch was not called");
  return call[1];
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("request", () => {
  it("returns the decoded body and calls the versioned path with same-origin credentials", async () => {
    const fn = respond(200, { status: "ok" });
    await expect(request("/health")).resolves.toEqual({ status: "ok" });
    expect(fn).toHaveBeenCalledWith("/api/v1/health", expect.objectContaining({ method: "GET", credentials: "same-origin" }));
    const headers = lastInit(fn).headers as Record<string, string>;
    expect(headers.Accept).toBe("application/json");
    expect(headers[BACKGROUND_HEADER]).toBeUndefined();
  });

  it("marks background requests and reports user requests", async () => {
    const fn = respond(200, {});
    const onUserRequest = vi.fn();
    const stop = listen({ onUserRequest });
    await request("/system", { background: true });
    expect((lastInit(fn).headers as Record<string, string>)[BACKGROUND_HEADER]).toBe("1");
    expect(onUserRequest).not.toHaveBeenCalled();
    await request("/system");
    expect((lastInit(fn).headers as Record<string, string>)[BACKGROUND_HEADER]).toBeUndefined();
    expect(onUserRequest).toHaveBeenCalledTimes(1);
    stop();
  });

  it("sends JSON bodies with the content type the API insists on", async () => {
    const fn = respond(200, { user: {} });
    await api.login({ username: "andy", password: "pw" });
    const init = lastInit(fn);
    expect(init.method).toBe("POST");
    expect((init.headers as Record<string, string>)["Content-Type"]).toBe("application/json");
    expect(init.body).toBe(JSON.stringify({ username: "andy", password: "pw" }));
  });

  it("turns the error envelope into an ApiError with details and the request ID", async () => {
    respond(403, {
      error: { code: "forbidden", message: "your role does not allow this", request_id: "r1", details: { permission: "user:manage" } },
    });
    const err = await request("/users").catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect(err).toMatchObject({ status: 403, code: "forbidden", requestId: "r1", details: { permission: "user:manage" } });
  });

  it("reads Retry-After on 429", async () => {
    respond(429, { error: { code: "rate_limited", message: "too many" } }, { "Retry-After": "7" });
    await expect(request("/auth/login", { method: "POST", body: {} })).rejects.toMatchObject({
      status: 429,
      code: "rate_limited",
      retryAfter: 7,
    });
  });

  it("handles a non-JSON error body", async () => {
    respond(502, "Bad Gateway", { "X-Request-ID": "gw1" });
    await expect(request("/system")).rejects.toMatchObject({ status: 502, code: "unexpected_response", requestId: "gw1" });
  });

  it("returns undefined for 204", async () => {
    respond(204, null);
    await expect(api.logout()).resolves.toBeUndefined();
  });

  it("reports an unreachable API as status 0 and tells the connectivity listener", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => {
        throw new TypeError("fetch failed");
      }),
    );
    const onOutcome = vi.fn();
    const stop = listen({ onOutcome });
    const err = await request("/system").catch((e: unknown) => e);
    expect(err).toMatchObject({ status: 0, code: "network_error" });
    expect((err as ApiError).isNetwork).toBe(true);
    expect(onOutcome).toHaveBeenCalledWith("unreachable");
    stop();
  });

  it("reports 503 agent_unavailable as an outcome, and a success as ok", async () => {
    const onOutcome = vi.fn();
    const stop = listen({ onOutcome });
    respond(503, { error: { code: "agent_unavailable", message: "the host agent is not reachable" } });
    const err = await request("/system").catch((e: unknown) => e);
    expect((err as ApiError).isAgentUnavailable).toBe(true);
    expect(onOutcome).toHaveBeenLastCalledWith("agent_unavailable");
    respond(200, {});
    await request("/system");
    expect(onOutcome).toHaveBeenLastCalledWith("ok");
    stop();
  });

  it("tells the session listener about 401 unauthenticated, but not for the login", async () => {
    const onUnauthenticated = vi.fn();
    const stop = listen({ onUnauthenticated });
    respond(401, { error: { code: "unauthenticated", message: "authentication is required" } });
    await request("/system", { background: true }).catch(() => undefined);
    expect(onUnauthenticated).toHaveBeenCalledTimes(1);
    expect(onUnauthenticated.mock.calls[0]?.[1]).toBe(true);
    // A wrong password is a 401 too, with another code.
    respond(401, { error: { code: "invalid_credentials", message: "no" } });
    await api.login({ username: "a", password: "b" }).catch(() => undefined);
    expect(onUnauthenticated).toHaveBeenCalledTimes(1);
    // An expired session answering the login path itself never happens,
    // but a 401 unauthenticated there must not log the login page out.
    respond(401, { error: { code: "unauthenticated", message: "no" } });
    await api.login({ username: "a", password: "b" }).catch(() => undefined);
    expect(onUnauthenticated).toHaveBeenCalledTimes(1);
    stop();
  });

  it("never follows a redirect", async () => {
    const fn = respond(200, {});
    await request("/system");
    expect(lastInit(fn).redirect).toBe("error");
  });
});

describe("paths", () => {
  it("encodes only what is set", () => {
    expect(tasksPath()).toBe("/tasks");
    expect(tasksPath({ status: "failed", limit: 25 })).toBe("/tasks?status=failed&limit=25");
    expect(tasksPath({ cursor: "a b" })).toBe("/tasks?cursor=a+b");
    expect(auditPath()).toBe("/audit");
    expect(auditPath({ limit: 50, cursor: "12" })).toBe("/audit?limit=50&cursor=12");
  });

  it("escapes IDs in paths", async () => {
    const fn = respond(200, {});
    await api.task("a/b");
    expect(fn).toHaveBeenCalledWith("/api/v1/tasks/a%2Fb", expect.anything());
  });
});

describe("the quorum header (web run W1, D7)", () => {
  it("reports Skep-Quorum: none on answers, refusals included, and its absence", async () => {
    const onQuorum = vi.fn();
    const stop = listen({ onQuorum });
    respond(200, {}, { "Skep-Quorum": "none" });
    await request("/system", { background: true });
    expect(onQuorum).toHaveBeenLastCalledWith(true);
    respond(503, { error: { code: "no_quorum", message: "m", details: { reason: "no_quorum", outcome: "not_written" } } }, {
      "Skep-Quorum": "none",
    });
    await expect(request("/cluster/members/star/maintenance", { method: "POST" })).rejects.toBeInstanceOf(ApiError);
    expect(onQuorum).toHaveBeenLastCalledWith(true);
    respond(200, {});
    await request("/system");
    expect(onQuorum).toHaveBeenLastCalledWith(false);
    expect(onQuorum).toHaveBeenCalledTimes(3);
    stop();
  });

  it("says nothing for the login, a 401, or an unreachable API", async () => {
    const onQuorum = vi.fn();
    const stop = listen({ onQuorum });
    respond(200, { user: {} }, { "Skep-Quorum": "none" });
    await api.login({ username: "a", password: "b" });
    respond(401, { error: { code: "unauthenticated", message: "m" } });
    await expect(request("/system")).rejects.toBeInstanceOf(ApiError);
    vi.stubGlobal("fetch", vi.fn(async () => Promise.reject(new TypeError("down"))));
    await expect(request("/system")).rejects.toBeInstanceOf(ApiError);
    expect(onQuorum).not.toHaveBeenCalled();
    stop();
  });

  it("the maintenance call is one POST or DELETE without a body, never repeated", async () => {
    const fn = respond(503, { error: { code: "no_quorum", message: "m", details: { outcome: "unknown" } } });
    await expect(api.setMaintenance("star", true)).rejects.toBeInstanceOf(ApiError);
    expect(fn).toHaveBeenCalledTimes(1);
    expect(fn).toHaveBeenLastCalledWith("/api/v1/cluster/members/star/maintenance", expect.objectContaining({ method: "POST" }));
    expect(lastInit(fn).body).toBeUndefined();
    respond(200, { name: "star", maintenance: false });
    await api.setMaintenance("star", false);
    expect(lastInit(vi.mocked(fetch) as unknown as ReturnType<typeof vi.fn>).method).toBe("DELETE");
  });
});

// Web run W2, D4 and V2: the one place that adds the node parameter. Every
// call of the client is in this table, with whether its route takes the
// node parameter (internal/api: scope node and forwardable). A call whose
// route does not take it never sends one, even when handed one.
describe("the node parameter", () => {
  const id = "0123456789abcdef0123456789abcdef";
  const snap = "fedcba9876543210fedcba9876543210";
  type Row = { takesNode: boolean; method: string; path: string; call: (node?: string) => Promise<unknown> };
  const opts = (node?: string) => ({ node }) as never;
  const TABLE: Record<keyof typeof api, Row> = {
    session: { takesNode: false, method: "GET", path: "/auth/session", call: (n) => api.session(opts(n)) },
    login: { takesNode: false, method: "POST", path: "/auth/login", call: () => api.login({ username: "a", password: "b" }) },
    logout: { takesNode: false, method: "POST", path: "/auth/logout", call: () => api.logout() },
    changePassword: {
      takesNode: false,
      method: "PUT",
      path: "/auth/password",
      call: () => api.changePassword({ current_password: "a", new_password: "b" }),
    },
    system: { takesNode: true, method: "GET", path: "/system", call: (n) => api.system({ node: n }) },
    hardware: { takesNode: false, method: "GET", path: `/nodes/${id}/hardware`, call: (n) => api.hardware(id, opts(n)) },
    tasks: { takesNode: true, method: "GET", path: "/tasks?limit=5", call: (n) => api.tasks({ limit: 5 }, { node: n }) },
    task: { takesNode: true, method: "GET", path: `/tasks/${id}`, call: (n) => api.task(id, { node: n }) },
    cancelTask: { takesNode: true, method: "POST", path: `/tasks/${id}/cancel`, call: (n) => api.cancelTask(id, n) },
    users: { takesNode: false, method: "GET", path: "/users", call: (n) => api.users(opts(n)) },
    user: { takesNode: false, method: "GET", path: `/users/${id}`, call: (n) => api.user(id, opts(n)) },
    createUser: {
      takesNode: false,
      method: "POST",
      path: "/users",
      call: () => api.createUser({ username: "u", password: "p", role: "viewer" }),
    },
    updateUser: { takesNode: false, method: "PUT", path: `/users/${id}`, call: () => api.updateUser(id, {}) },
    deleteUser: { takesNode: false, method: "DELETE", path: `/users/${id}`, call: () => api.deleteUser(id) },
    roles: { takesNode: false, method: "GET", path: "/roles", call: (n) => api.roles(opts(n)) },
    audit: { takesNode: false, method: "GET", path: "/audit?limit=50", call: (n) => api.audit({ limit: 50 }, opts(n)) },
    vms: { takesNode: true, method: "GET", path: "/vms?limit=200", call: (n) => api.vms({ node: n }) },
    vm: { takesNode: false, method: "GET", path: `/vms/${id}`, call: (n) => api.vm(id, opts(n)) },
    vmServed: { takesNode: false, method: "GET", path: `/vms/${id}`, call: (n) => api.vmServed(id, opts(n)) },
    createVM: { takesNode: true, method: "POST", path: "/vms", call: (n) => api.createVM({} as never, n) },
    updateVM: { takesNode: false, method: "PUT", path: `/vms/${id}`, call: () => api.updateVM(id, {} as never) },
    deleteVM: { takesNode: false, method: "DELETE", path: `/vms/${id}`, call: () => api.deleteVM(id) },
    vmAction: { takesNode: false, method: "POST", path: `/vms/${id}/actions`, call: () => api.vmAction(id, "start") },
    storagePools: { takesNode: true, method: "GET", path: "/storage/pools", call: (n) => api.storagePools({ node: n }) },
    media: { takesNode: true, method: "GET", path: "/storage/media", call: (n) => api.media({ node: n }) },
    snapshots: { takesNode: false, method: "GET", path: `/vms/${id}/snapshots`, call: (n) => api.snapshots(id, opts(n)) },
    createSnapshot: {
      takesNode: false,
      method: "POST",
      path: `/vms/${id}/snapshots`,
      call: () => api.createSnapshot(id, {} as never),
    },
    rollbackSnapshot: {
      takesNode: false,
      method: "POST",
      path: `/vms/${id}/snapshots/${snap}/rollback`,
      call: () => api.rollbackSnapshot(id, snap, {} as never),
    },
    deleteSnapshot: {
      takesNode: false,
      method: "DELETE",
      path: `/vms/${id}/snapshots/${snap}`,
      call: () => api.deleteSnapshot(id, snap),
    },
    cloneVM: { takesNode: false, method: "POST", path: `/vms/${id}/clone`, call: () => api.cloneVM(id, {} as never) },
    datasets: {
      takesNode: true,
      method: "GET",
      path: "/storage/datasets?pool=tank",
      call: (n) => api.datasets({ pool: "tank" }, { node: n }),
    },
    metrics: { takesNode: true, method: "GET", path: "/metrics", call: (n) => api.metrics({ node: n }) },
    templates: { takesNode: true, method: "GET", path: "/storage/templates?limit=200", call: (n) => api.templates({ node: n }) },
    template: { takesNode: true, method: "GET", path: `/storage/templates/${id}`, call: (n) => api.template(id, { node: n }) },
    containers: { takesNode: true, method: "GET", path: "/containers?limit=200", call: (n) => api.containers({ node: n }) },
    container: { takesNode: false, method: "GET", path: `/containers/${id}`, call: (n) => api.container(id, opts(n)) },
    containerServed: {
      takesNode: false,
      method: "GET",
      path: `/containers/${id}`,
      call: (n) => api.containerServed(id, opts(n)),
    },
    createContainer: { takesNode: true, method: "POST", path: "/containers", call: (n) => api.createContainer({} as never, n) },
    updateContainer: {
      takesNode: false,
      method: "PUT",
      path: `/containers/${id}`,
      call: () => api.updateContainer(id, {} as never),
    },
    deleteContainer: { takesNode: false, method: "DELETE", path: `/containers/${id}`, call: () => api.deleteContainer(id) },
    containerAction: {
      takesNode: false,
      method: "POST",
      path: `/containers/${id}/actions`,
      call: () => api.containerAction(id, "start"),
    },
    containerConsoleLog: {
      takesNode: false,
      method: "GET",
      path: `/containers/${id}/console-log`,
      call: (n) => api.containerConsoleLog(id, opts(n)),
    },
    containerSnapshots: {
      takesNode: false,
      method: "GET",
      path: `/containers/${id}/snapshots`,
      call: (n) => api.containerSnapshots(id, opts(n)),
    },
    createContainerSnapshot: {
      takesNode: false,
      method: "POST",
      path: `/containers/${id}/snapshots`,
      call: () => api.createContainerSnapshot(id, {} as never),
    },
    rollbackContainerSnapshot: {
      takesNode: false,
      method: "POST",
      path: `/containers/${id}/snapshots/${snap}/rollback`,
      call: () => api.rollbackContainerSnapshot(id, snap, {} as never),
    },
    deleteContainerSnapshot: {
      takesNode: false,
      method: "DELETE",
      path: `/containers/${id}/snapshots/${snap}`,
      call: () => api.deleteContainerSnapshot(id, snap),
    },
    cloneContainer: {
      takesNode: false,
      method: "POST",
      path: `/containers/${id}/clone`,
      call: () => api.cloneContainer(id, {} as never),
    },
    cluster: { takesNode: false, method: "GET", path: "/cluster", call: (n) => api.cluster(opts(n)) },
    clusterGuests: { takesNode: false, method: "GET", path: "/cluster/guests", call: (n) => api.clusterGuests(opts(n)) },
    setMaintenance: {
      takesNode: false,
      method: "POST",
      path: "/cluster/members/star/maintenance",
      call: () => api.setMaintenance("star", true),
    },
    replication: {
      takesNode: false,
      method: "GET",
      path: `/containers/${id}/replication`,
      call: (n) => api.replication("container", id, opts(n)),
    },
    setReplication: {
      takesNode: false,
      method: "PUT",
      path: `/vms/${id}/replication`,
      call: () => api.setReplication("vm", id, { target: "star", interval_s: 900 }),
    },
    move: { takesNode: false, method: "GET", path: `/vms/${id}/move`, call: (n) => api.move("vm", id, opts(n)) },
    startMove: {
      takesNode: false,
      method: "POST",
      path: `/containers/${id}/move`,
      call: () => api.startMove("container", id, { to: "n2", discard_snapshots: false }),
    },
    abortMove: { takesNode: false, method: "POST", path: `/vms/${id}/move/abort`, call: () => api.abortMove("vm", id, "m1") },
    runReplication: {
      takesNode: false,
      method: "POST",
      path: `/containers/${id}/replication/run`,
      call: () => api.runReplication("container", id),
    },
    backupGuest: { takesNode: false, method: "POST", path: `/vms/${id}/backups`, call: () => api.backupGuest("vm", id) },
    backupJob: { takesNode: false, method: "GET", path: `/vms/${id}/backup-job`, call: (n) => api.backupJob("vm", id, opts(n)) },
    setBackupJob: {
      takesNode: false,
      method: "PUT",
      path: `/containers/${id}/backup-job`,
      call: () => api.setBackupJob("container", id, { enabled: false }),
    },
    backups: { takesNode: true, method: "GET", path: "/backups", call: (n) => api.backups({ node: n }) },
    restoreBackup: {
      takesNode: true,
      method: "POST",
      path: "/backups/restore",
      call: (n) => api.restoreBackup({ backup_id: id, mode: "new" }, n),
    },
    replicas: { takesNode: true, method: "GET", path: "/replicas", call: (n) => api.replicas({ node: n }) },
    discardReplica: { takesNode: true, method: "DELETE", path: `/replicas/${id}`, call: (n) => api.discardReplica(id, n) },
    setAside: { takesNode: true, method: "GET", path: "/ha/set-aside", call: (n) => api.setAside({ node: n }) },
    discardSetAside: {
      takesNode: true,
      method: "POST",
      path: `/ha/set-aside/${snap}/discard`,
      call: (n) => api.discardSetAside(snap, id, n),
    },
  };

  it("lists every call of the client", () => {
    expect(Object.keys(TABLE).sort()).toEqual(Object.keys(api).sort());
  });

  it.each(Object.entries(TABLE))("%s: no node, no parameter; a node only where the route takes it", async (_name, row) => {
    const fn = respond(200, {});
    await row.call(undefined);
    expect(fn.mock.calls.at(-1)?.[0]).toBe(`/api/v1${row.path}`);
    expect(lastInit(fn).method).toBe(row.method);
    await row.call("star");
    const sep = row.path.includes("?") ? "&" : "?";
    expect(fn.mock.calls.at(-1)?.[0]).toBe(row.takesNode ? `/api/v1${row.path}${sep}node=star` : `/api/v1${row.path}`);
  });

  it("no route outside the node's own takes it", () => {
    const takes = Object.entries(TABLE)
      .filter(([, r]) => r.takesNode)
      .map(([n]) => n)
      .sort();
    expect(takes).toEqual(
      [
        "backups",
        "cancelTask",
        "containers",
        "createContainer",
        "createVM",
        "datasets",
        "discardReplica",
        "discardSetAside",
        "media",
        "metrics",
        "replicas",
        "restoreBackup",
        "setAside",
        "storagePools",
        "system",
        "task",
        "tasks",
        "template",
        "templates",
        "vms",
      ].sort(),
    );
  });

  it("no guest, auth, users, roles, audit or cluster route takes the node (step 9a-4, V2)", () => {
    const scoped = /^\/(vms|containers)\/|^\/(auth|users|roles|audit|cluster)(\/|\?|$)/;
    for (const [name, row] of Object.entries(TABLE)) {
      if (scoped.test(row.path)) expect([name, row.takesNode]).toEqual([name, false]);
    }
  });

  it("a change is sent once with its body, byte for byte (step 9a-4, D5, D7)", async () => {
    const fn = respond(200, {});
    await api.setReplication("container", id, { target: "star", interval_s: 900 });
    expect(lastInit(fn).body).toBe('{"target":"star","interval_s":900}');
    await api.setReplication("vm", id, { target: null });
    expect(lastInit(fn).body).toBe('{"target":null}');
    await api.startMove("container", id, { to: "n2", discard_snapshots: false });
    expect(lastInit(fn).body).toBe('{"to":"n2","discard_snapshots":false}');
    await api.abortMove("vm", id, "m1");
    expect(lastInit(fn).body).toBe('{"move_id":"m1"}');
    await api.setBackupJob("vm", id, { enabled: true, keep: 7 });
    expect(lastInit(fn).body).toBe('{"enabled":true,"keep":7}');
    await api.discardSetAside(snap, id, "star");
    expect(fn.mock.calls.at(-1)?.[0]).toBe(`/api/v1/ha/set-aside/${snap}/discard?node=star`);
    expect(lastInit(fn).body).toBe(`{"guest_id":"${id}"}`);
    await api.restoreBackup({ backup_id: id, mode: "over" }, "star");
    expect(lastInit(fn).body).toBe(`{"backup_id":"${id}","mode":"over"}`);
    expect(fn).toHaveBeenCalledTimes(7);
    // A failed change is not sent again.
    const failing = respond(503, { error: { code: "node_unreachable", message: "x", details: { outcome: "unknown" } } });
    await api.runReplication("container", id).catch(() => undefined);
    expect(failing).toHaveBeenCalledTimes(1);
    await api.startMove("container", id, { to: "n2" }).catch(() => undefined);
    expect(failing).toHaveBeenCalledTimes(2);
    await api.abortMove("container", id, "m1").catch(() => undefined);
    expect(failing).toHaveBeenCalledTimes(3);
  });

  it("encodes the node and keeps the other parameters", () => {
    expect(withNode("/system", undefined)).toBe("/system");
    expect(withNode("/system", "")).toBe("/system");
    expect(withNode("/system", "star")).toBe("/system?node=star");
    expect(withNode("/vms?limit=200", "a b&c")).toBe("/vms?limit=200&node=a%20b%26c");
  });

  it("an error remembers the node and the method it was sent with", async () => {
    respond(503, {
      error: { code: "node_unreachable", message: "x", details: { node_id: "n2", node_name: "star", outcome: "not_written" } },
    });
    const err = (await api.createContainer({} as never, "star").catch((e: unknown) => e)) as ApiError;
    expect(err.node).toBe("star");
    expect(err.method).toBe("POST");
    const plain = (await api.cluster().catch((e: unknown) => e)) as ApiError;
    expect(plain.node).toBeUndefined();
    expect(plain.method).toBe("GET");
  });

  it("a guest's own GET reports the node that served it", async () => {
    respond(200, { id }, { "Skep-Node": "node-star" });
    await expect(api.containerServed(id)).resolves.toEqual({ body: { id }, servedBy: "node-star" });
    respond(200, { id });
    await expect(api.vmServed(id)).resolves.toEqual({ body: { id }, servedBy: undefined });
  });
});
