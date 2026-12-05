#!/usr/bin/env python3
# 0.2 release check (from 8gp-api.py): the state file is LABREL_STATE, the agent reader uses skep-rel02;
# adds mkjailon HOST USER NAME NODE (POST /containers?node=NODE from NODE's lab-tpl, the task followed
# with ?node=NODE) and rmid HOST USER ID NODE (DELETE /containers/ID, the task followed with ?node=NODE).
# 8g partition lab (from 8g2-api.py): the state file is LAB8GP_STATE, the agent reader uses skep-8gp.
# 8g-2 (from 8g1-api.py): the agent reader uses skep-8g2; the state file is LAB8G2_STATE (created as {});
# adds check HOST USER NAME... (the named checks of /health, the token optional: USER '-'), and
# fwdwatch HOST USER PWFILE T0MS SECS (GET /health every second for SECS, logging in again on 401;
# prints each change of node_forwarding and of the login answer, with the time since T0MS, epoch ms).
# 8g-1 (from 8f2fix-api.py): the agent reader used skep-8g1; the state file was LAB8G1_STATE.
# 8f-2 fix round (from 8f2-api.py).
"""8f2-api.py (from 8f1-api.py; adds maint HOST USER on|off NAME AGENTIP (POST or
DELETE /cluster/members/NAME/maintenance, and the time until the agent at AGENTIP
answers that value, read there every 200 ms, at most 30 s; AGENTIP "-" does not
watch), follow AGENTIP on|off SECS (only the reading), checks HOST USER (the health
checks maintenance and cluster_maintenance); cluster prints each member's
maintenance): 8f1-api.py (from 8e2b-api.py; adds watchread HOST USER PATH SECS FILE
(GET every 200 ms) and watchcreate HOST USER NAME SECS FILE (POST /containers
from lab-tpl every second, no Idempotency-Key, until its first 202), both with
timestamps and codes in FILE; logout HOST USER ends the session): 8e2b-api.py (from 8e2afix-api.py, from 8e2a-api.py; adds restartpoll HOST USER PATH STARTIP: starts
skep_cluster on STARTIP over ssh and, from that moment, GET PATH through HOST every
second until 200, at most 120 times): 8e2a-api.py (from 8e1fix-api.py; poll HOST USER PATH SECONDS is 8e2b's; 8e2a prints the Location header and adds
createpoll HOST USER PATH JSON POLLHOST KIND NAME: one create through HOST, then at once
GET of the new guest through POLLHOST every 100 ms until 200; wait HOST USER TASK NODE:
follows a task with ?node=NODE): 8e1fix-api.py (from 8e1-api.py; 8e1fix prints each audit entry's request_id
and adds taskget HOST USER ID NODE: GET /tasks/ID?node=NODE, status and the
task's ID, node and status): 8e1-api.py (from 8d2-api.py): the step 8e-1 lab's client of skep-api on smith, langrishe,
star and blazanov (run on merrick). From 8c2-api.py; adds an optional
Idempotency-Key (env IDEM_KEY) and prints the Skep-Quorum header.
8e1 prints the Skep-Node and X-Request-ID headers of every answer and adds:
jailid HOST USER NAME, cluster HOST USER (each member's API pin),
fwdhealth HOST USER (the node_forwarding check).

TLS: the server's certificate is fetched, the SHA-256 of its public key is
compared with what "sudo skep-api tls fingerprint" prints on the host over
ssh, and only then is it trusted, as the only CA. A changed key stops the
script.

Passwords are read from files (a ~/skep-lab-creds file, or a 0600 file the
lab made for a temporary user) and sent only in the login body. They are
never printed, logged or kept. Session tokens are kept in STATE (a 0600
file in the scratchpad, deleted at the end of the run), never printed.

8d2 adds: mkjail HOST USER NAME (from template lab-tpl, waits for the task),
rmjail HOST USER NAME (waits), jails HOST USER, task HOST USER ID,
remove HOST USER NAME CLUSTERID (the public remove).

Usage:
  8c1-api.py login HOST USER PWFILE          prints status, degraded, minutes left
  8c1-api.py req HOST USER METHOD PATH [JSON] prints status and the body (no secrets)
  8c1-api.py health HOST [USER]              prints the health document's cluster_users check
  8c1-api.py users HOST USER                 prints "id username role disabled" lines
  8c1-api.py create HOST USER NAME PWFILE ROLE  creates a user, the password read from PWFILE
  8c1-api.py setpw HOST USER ID PWFILE       sets a user's password from PWFILE
  8c2-api.py audit HOST USER ACTION          prints the newest access audit entries with ACTION
  8c2-api.py admit HOST USER REQFILE OUTFILE  admits the join request in REQFILE; the admission goes to OUTFILE (0600)
"""
import json, os, ssl, subprocess, sys, time, urllib.error, urllib.request

HOSTS = {"smith": "10.79.20.81", "langrishe": "10.79.20.82", "star": "10.79.20.83", "blazanov": "10.79.20.84"}
STATE = os.environ.get("LABREL_STATE", "")
QUORUM = ""
NODE = ""
RID = ""
LOC = ""
CTX = {}


def pinned(host):
    if host in CTX:
        return CTX[host]
    ip = HOSTS[host]
    out = subprocess.run(["ssh", "-n", "-o", "BatchMode=yes", "aba@" + ip, "sudo skep-api tls fingerprint"],
                         capture_output=True, text=True, check=True).stdout
    pin = [l.split()[-1] for l in out.splitlines() if l.startswith("public key:")][0].split(":", 1)[1]
    cert = ssl.get_server_certificate((ip, 8443))
    spki = subprocess.run(["sh", "-c", "openssl x509 -pubkey -noout | openssl pkey -pubin -outform DER | sha256sum"],
                          input=cert.encode(), capture_output=True, check=True).stdout.split()[0].decode()
    if spki != pin:
        sys.exit(f"{host}: the server's key {spki} is not the host's pin {pin}")
    pem = os.path.join(os.path.dirname(STATE), host + "-cert.pem")
    with open(pem, "w") as f:
        f.write(cert)
    ctx = ssl.create_default_context(cafile=pem)
    ctx.check_hostname = False  # the only trusted CA, pinned by its key above
    CTX[host] = (ctx, f"https://{ip}:8443/api/v1")
    return CTX[host]


def tokens():
    try:
        with open(STATE) as f:
            return json.load(f)
    except FileNotFoundError:
        return {}


def save(t):
    fd = os.open(STATE, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w") as f:
        json.dump(t, f)


def call(host, method, path, body=None, token=None):
    ctx, base = pinned(host)
    data = json.dumps(body).encode() if body is not None else None
    r = urllib.request.Request(base + path, data=data, method=method)
    r.add_header("Content-Type", "application/json")
    if token:
        r.add_header("Authorization", "Bearer " + token)
    if os.environ.get("IDEM_KEY"):
        r.add_header("Idempotency-Key", os.environ["IDEM_KEY"])
    global QUORUM, NODE, RID, LOC
    try:
        with urllib.request.urlopen(r, context=ctx, timeout=150) as resp:
            raw = resp.read()
            LOC = resp.headers.get("Location", "")
            QUORUM, NODE, RID = resp.headers.get("Skep-Quorum", ""), resp.headers.get("Skep-Node", ""), resp.headers.get("X-Request-ID", "")
            return resp.status, (json.loads(raw) if raw else None)
    except urllib.error.HTTPError as e:
        raw = e.read()
        QUORUM, NODE, RID = e.headers.get("Skep-Quorum", ""), e.headers.get("Skep-Node", ""), e.headers.get("X-Request-ID", "")
        try:
            return e.code, json.loads(raw)
        except Exception:
            return e.code, raw.decode(errors="replace")


def reader(ip, secs):
    """A loop on the VM that prints the agent's maintenance every 200 ms."""
    n = int(float(secs) * 5)
    cmd = f"i=0; while [ $i -lt {n} ]; do sudo ./skep-rel02/agentsock -actor lab-8f2fix GET /maintenance 2>&1; sleep 0.2; i=$((i+1)); done"
    return subprocess.Popen(["ssh", "-n", "-o", "BatchMode=yes", "aba@" + ip, cmd], stdout=subprocess.PIPE, text=True, bufsize=1)


def await_value(p, want, t0, limit):
    """Reads lines until one says want; the time it arrived, or None."""
    n = 0
    for line in p.stdout:
        at = time.monotonic()
        n += 1
        if f'"enabled":{str(want).lower()}' in line and at >= t0:
            return at - t0, n, line.strip()
        if at - t0 > limit:
            break
    return None, n, ""


def clean(b):
    """The body without a token."""
    if isinstance(b, dict):
        return {k: clean(v) for k, v in b.items() if k != "token"}
    return b


def main():
    if not STATE:
        sys.exit("set LABREL_STATE to a file in the scratchpad")
    cmd = sys.argv[1]
    if cmd == "login":
        host, user, pwfile = sys.argv[2:5]
        with open(os.path.expanduser(pwfile)) as f:
            pw = f.read().rstrip("\r\n")
        st, b = call(host, "POST", "/auth/login", {"username": user, "password": pw, "session": "bearer"})
        pw = None
        if st == 200:
            t = tokens()
            t[host + "/" + user] = b["token"]
            save(t)
            exp = b["session"]["expires_at"]
            left = (time.mktime(time.strptime(exp[:19], "%Y-%m-%dT%H:%M:%S")) - time.mktime(time.gmtime())) / 60
            print(f"{host} login {user}: 200 degraded={b['session'].get('degraded')} minutes_left={left:.0f}")
        else:
            print(f"{host} login {user}: {st} {json.dumps(clean(b))}")
    elif cmd == "logout":
        host, user = sys.argv[2:4]
        st, _ = call(host, "POST", "/auth/logout", None, tokens().get(host + "/" + user))
        print(f"{host} logout {user}: {st}")
    elif cmd == "req":
        host, user, method, path = sys.argv[2:6]
        body = json.loads(sys.argv[6]) if len(sys.argv) > 6 else None
        st, b = call(host, method, path, body, tokens().get(host + "/" + user))
        q = f" [Skep-Quorum: {QUORUM}]" if QUORUM else ""
        q += f" [Skep-Node: {NODE or '-'}] [X-Request-ID: {RID}]" + (f" [Location: {LOC}]" if LOC else "")
        print(f"{host} {method} {path} as {user}: {st}{q} {json.dumps(clean(b))[:2500]}")
    elif cmd == "maint":
        host, user, val, name, ip = sys.argv[2:7]
        pinned(host)
        w = None
        if ip != "-":
            w = reader(ip, 40)
            print("agent before:", w.stdout.readline().strip())
        t0 = time.monotonic()
        st, b = call(host, "POST" if val == "on" else "DELETE", f"/cluster/members/{name}/maintenance", None, tokens().get(host + "/" + user))
        took = time.monotonic() - t0
        print(f"{host} maintenance {val} {name} as {user}: {st} ({took * 1000:.0f} ms) [X-Request-ID: {RID}] {json.dumps(clean(b))[:900]}", flush=True)
        if w:
            at, n, line = await_value(w, val == "on", t0, 30) if st == 200 else (None, 0, "")
            w.terminate()
            print(f"agent at {ip}: " + (f"{line} {at:.2f} s after the request was sent" if at is not None else f"no change seen within 30 s ({n} reads)" if st == 200 else "not watched"))
    elif cmd == "follow":
        ip, val, secs = sys.argv[2:5]
        t0 = time.monotonic()
        w = reader(ip, float(secs) + 5)
        at, n, line = await_value(w, val == "on", t0, float(secs))
        w.terminate()
        print(f"agent at {ip}: " + (f"{line} {at:.2f} s after this started" if at is not None else f"not {val} within {secs} s ({n} reads)"))
    elif cmd == "checks":
        host, user = sys.argv[2:4]
        st, b = call(host, "GET", "/health", None, tokens().get(host + "/" + user))
        c = b.get("checks", {}) if isinstance(b, dict) else {}
        print(f"{host} health {st} status={b.get('status')} maintenance={json.dumps(c.get('maintenance'))} cluster_maintenance={json.dumps(c.get('cluster_maintenance'))}")
    elif cmd == "createpoll":
        host, user, path, body, pollhost, kind = sys.argv[2:8]
        t = tokens()
        pinned(host), pinned(pollhost)  # the TLS contexts first
        st, b = call(host, "POST", path, json.loads(body), t.get(host + "/" + user))
        t0 = time.monotonic()
        print(f"{host} POST {path}: {st} [Skep-Node: {NODE or '-'}] [X-Request-ID: {RID}] [Location: {LOC}] {json.dumps(clean(b))[:500]}")
        if st != 202:
            return
        gid, where = b[kind]["id"], LOC  # call() overwrites LOC
        seen = []
        while time.monotonic() - t0 < 30:
            at = (time.monotonic() - t0) * 1000
            s2, _ = call(pollhost, "GET", where.replace("/api/v1", "", 1), None, t.get(pollhost + "/" + user))
            seen.append(f"{s2}@{at:.0f}ms(done {(time.monotonic() - t0) * 1000:.0f}ms,node {NODE or '-'})")
            if s2 == 200:
                break
            time.sleep(0.1)
        print(f"{pollhost} GET {where}: first {seen[0]}, last {seen[-1]}, {len(seen)} reads: {' '.join(seen)}")
        print(f"id {gid} task {b['task']['id']}")
    elif cmd == "restartpoll":
        host, user, path, ip = sys.argv[2:6]
        t = tokens()
        pinned(host)
        print(f"start command at {time.strftime('%H:%M:%SZ', time.gmtime())}, epoch ms {int(time.time() * 1000)}", flush=True)
        t0 = time.monotonic()
        p = subprocess.Popen(["ssh", "-n", "-o", "BatchMode=yes", "aba@" + ip, "sudo service skep_cluster start"],
                             stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        ended = None
        for i in range(120):
            time.sleep(max(0, t0 + i - time.monotonic()))
            if ended is None and p.poll() is not None:
                ended = time.monotonic() - t0
            at = time.monotonic() - t0
            st, b = call(host, "GET", path, None, t.get(host + "/" + user))
            msg = "" if st == 200 else json.dumps(clean(b))[:260]
            print(f"{at:.1f} s: {st} [Skep-Node: {NODE or '-'}] [X-Request-ID: {RID}] {msg}", flush=True)
            if st == 200:
                print(f"{host} GET {path}: first 200 answered {time.monotonic() - t0:.1f} s after the start command was sent "
                      f"(the command had ended by {ended:.1f} s, exit {p.returncode})")
                break
    elif cmd in ("watchread", "watchcreate"):
        host, user, what, secs, out = sys.argv[2:7]
        t = tokens().get(host + "/" + user)
        pinned(host)
        if cmd == "watchcreate":
            st, b = call(host, "GET", "/storage/templates?limit=200", None, t)
            tpl = [x["id"] for x in b["items"] if x["name"] == "lab-tpl"][0]
        step = 0.2 if cmd == "watchread" else 1.0
        t0, i = time.monotonic(), 0
        with open(out, "w") as f:
            while time.monotonic() - t0 < float(secs):
                time.sleep(max(0, t0 + i * step - time.monotonic()))
                i += 1
                begun = time.time()
                try:
                    if cmd == "watchread":
                        st, b = call(host, "GET", what, None, t)
                    else:
                        st, b = call(host, "POST", "/containers", {"name": what, "template_id": tpl}, t)
                except Exception as e:
                    st, b = 0, {"error": {"code": type(e).__name__}}
                e = b.get("error", {}) if isinstance(b, dict) else {}
                e = e if isinstance(e, dict) else {}
                reason = (e.get("details") or {}).get("reason", "")
                print(f"{begun:.3f} {time.time():.3f} {st} {e.get('code', '') or '-'} {reason or '-'}", file=f, flush=True)
                if cmd == "watchcreate" and st == 202:
                    break
    elif cmd == "watchsum":
        # A watcher's file: every run of equal answers, and the longest time
        # between two 200 (or 202) answers.
        rows = [l.split() for l in open(sys.argv[2])]
        run, n, first, ok, longest = None, 0, 0, None, 0
        def line():
            print(f"  {time.strftime('%H:%M:%S', time.gmtime(first))}.{int(first % 1 * 1000):03d}Z  {n} x {' '.join(run)}")
        for r in rows:
            key = r[2:]
            if key != run:
                if run is not None:
                    line()
                run, n, first = key, 0, float(r[0])
            n += 1
            if r[2] in ("200", "202"):
                if ok is not None:
                    longest = max(longest, float(r[1]) - ok)
                ok = float(r[1])
        line()
        print(f"  {len(rows)} requests, longest time between two good answers {longest:.1f} s")
    elif cmd == "poll":
        # 8e2b: GET PATH every 200 ms for SECONDS; counts per status, every
        # change of status, and the longest time between two 200 answers.
        host, user, path, secs = sys.argv[2:6]
        t = tokens()
        pinned(host)
        t0 = time.monotonic()
        counts, last, ok, longest, i = {}, None, None, 0, 0
        while time.monotonic() - t0 < float(secs):
            time.sleep(max(0, t0 + i * 0.2 - time.monotonic()))
            i += 1
            st, b = call(host, "GET", path, None, t.get(host + "/" + user))
            at = time.monotonic() - t0
            code = b.get("error", {}).get("code", "") if isinstance(b, dict) else ""
            counts[str(st) + " " + code] = counts.get(str(st) + " " + code, 0) + 1
            if (st, code) != last:
                det = json.dumps(b.get("error", {}).get("details")) if isinstance(b, dict) and st != 200 else ""
                print(f"{time.strftime('%H:%M:%SZ', time.gmtime())} +{at:.1f}s {st} {code} [Skep-Node: {NODE or '-'}] {det[:200]}", flush=True)
                last = (st, code)
            if st == 200:
                if ok is not None:
                    longest = max(longest, at - ok)
                ok = at
        print(f"{host} GET {path}: {i} requests in {secs} s: {counts}; longest time without a 200: {longest:.1f} s")
    elif cmd == "wait":
        host, user, tid, node = sys.argv[2:6]
        for _ in range(240):
            st, b = call(host, "GET", "/tasks/" + tid + "?node=" + node, None, tokens().get(host + "/" + user))
            if st == 200 and b["status"] in ("succeeded", "failed", "cancelled", "interrupted"):
                break
            time.sleep(1)
        print(f"{host} task {tid} on {node}: {st} {b.get('type')} {b.get('status')} [Skep-Node: {NODE or '-'}] {json.dumps(b.get('error'))[:300]}")
    elif cmd == "jailid":
        host, user, name = sys.argv[2:5]
        st, b = call(host, "GET", "/containers?limit=200", None, tokens().get(host + "/" + user))
        ids = [c["id"] for c in b.get("items", []) if c["name"] == name] if st == 200 else []
        print(ids[0] if ids else "")
    elif cmd == "cluster":
        host, user = sys.argv[2:4]
        st, b = call(host, "GET", "/cluster", None, tokens().get(host + "/" + user))
        if st != 200:
            print(f"{host} cluster: {st} {json.dumps(clean(b))}")
            return
        for m in b["members"]:
            print(f"{host} member {m['name']} {m['id']} {m['state']} api_pin={m.get('api_pin', '-')} maintenance={m.get('maintenance', '-')} since={m.get('maintenance_since', '-')}")
    elif cmd == "check":
        host, user = sys.argv[2:4]
        st, b = call(host, "GET", "/health", None, tokens().get(host + "/" + user) if user != "-" else None)
        c = b.get("checks", {}) if isinstance(b, dict) else {}
        print(f"{host} health {st} status={b.get('status') if isinstance(b, dict) else b}")
        for n in sys.argv[4:]:
            print(f"  {n}: {json.dumps(c.get(n))}")
    elif cmd == "fwdwatch":
        host, user, pwfile, t0ms, secs = sys.argv[2:7]
        t0 = int(t0ms) / 1000
        pinned(host)
        last, end = None, time.time() + float(secs)
        def since():
            return f"+{time.time() - t0:.1f}s {time.strftime('%H:%M:%SZ', time.gmtime())}"
        while time.time() < end:
            tok = tokens().get(host + "/" + user)
            try:
                st, b = call(host, "GET", "/health", None, tok)
            except Exception as e:
                st, b = 0, {"error": type(e).__name__}
            c = b.get("checks", {}).get("node_forwarding") if isinstance(b, dict) else None
            if st == 200 and c is None:  # no checks: the session is not valid any more
                with open(os.path.expanduser(pwfile)) as f:
                    pw = f.read().rstrip("\r\n")
                ls, lb = call(host, "POST", "/auth/login", {"username": user, "password": pw, "session": "bearer"})
                pw = None
                if ls == 200:
                    t = tokens(); t[host + "/" + user] = lb["token"]; save(t)
                key = f"login {ls} {json.dumps(clean(lb))[:200] if ls != 200 else 'degraded=' + str(lb['session'].get('degraded'))}"
            else:
                key = f"health {st} node_forwarding={json.dumps(c)[:400]}"
            if key != last:
                print(since(), key, flush=True)
                last = key
            if key.startswith("health 200") and '"status": "ok"' in key:
                print(since(), "node_forwarding ok", flush=True)
                break
            time.sleep(1)
    elif cmd == "fwdhealth":
        host, user = sys.argv[2:4]
        st, b = call(host, "GET", "/health", None, tokens().get(host + "/" + user))
        c = b.get("checks", {}).get("node_forwarding") if isinstance(b, dict) else b
        print(f"{host} node_forwarding: {json.dumps(c)}")
    elif cmd == "health":
        host = sys.argv[2]
        tok = tokens().get(host + "/" + sys.argv[3]) if len(sys.argv) > 3 else None
        st, b = call(host, "GET", "/health", None, tok)
        c = b.get("checks", {}).get("cluster_users") if isinstance(b, dict) else b
        print(f"{host} health: {st} status={b.get('status') if isinstance(b, dict) else '?'} cluster_users={json.dumps(c)}")
    elif cmd == "users":
        host, user = sys.argv[2:4]
        st, b = call(host, "GET", "/users", None, tokens().get(host + "/" + user))
        if st != 200:
            print(f"{host} users: {st} {json.dumps(clean(b))}")
            return
        for u in b["items"]:
            print(f"{u['id']} {u['username']} {u['role']} disabled={u['disabled']}")
    elif cmd in ("create", "setpw"):
        host, user, target, pwfile = sys.argv[2:6]
        with open(pwfile) as f:
            pw = f.read().strip()
        if cmd == "create":
            body, method, path = {"username": target, "password": pw, "role": sys.argv[6]}, "POST", "/users"
        else:
            body, method, path = {"password": pw}, "PUT", "/users/" + target
        pw = None
        st, b = call(host, method, path, body, tokens().get(host + "/" + user))
        body = None
        print(f"{host} {method} {path} as {user}: {st} {json.dumps(clean(b))[:600]}")
    elif cmd == "admit":
        # 8c2fix: the admission goes to a 0600 file, never to the output.
        host, user, reqfile, outfile = sys.argv[2:6]
        with open(reqfile) as f:
            req = f.read().strip()
        st, b = call(host, "POST", "/cluster/admissions", {"request": req}, tokens().get(host + "/" + user))
        if st == 200:
            fd = os.open(outfile, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
            with os.fdopen(fd, "w") as f:
                f.write(b["admission"])
            b = {k: v for k, v in b.items() if k != "admission"}
        print(f"{host} POST /cluster/admissions as {user}: {st} {json.dumps(clean(b))[:600]}")
    elif cmd == "guests":
        # 8d1: the inventory, one line per item (name kind owner state flagged task)
        host, user = sys.argv[2:4]
        st, b = call(host, "GET", "/cluster/guests", None, tokens().get(host + "/" + user))
        if st != 200:
            print(f"{host} guests: {st} {json.dumps(clean(b))}")
            return
        print(f"{host} guests: index {b['guests_index']}, {len(b['items'])} items")
        for i in b["items"]:
            print(f"  {i['kind']} {i['name']} {i.get('id','-')} owner={i['owner']['node_name']} {i['state']} flagged={i['flagged']} task={i.get('task_id','-')}")
    elif cmd == "taskcount":
        # 8d1: the number of tasks the agent lists (newest 200), by type
        host, user = sys.argv[2:4]
        st, b = call(host, "GET", "/tasks?limit=200", None, tokens().get(host + "/" + user))
        types = {}
        for t in b.get("items", []):
            types[t["type"]] = types.get(t["type"], 0) + 1
        print(f"{host} tasks: {sum(types.values())} {json.dumps(types, sort_keys=True)}")
    elif cmd == "audit":
        host, user, action = sys.argv[2:5]
        st, b = call(host, "GET", "/audit?limit=100", None, tokens().get(host + "/" + user))
        if st != 200:
            print(f"{host} audit: {st} {json.dumps(clean(b))}")
            return
        for e in b["items"]:
            if e["action"] == action:
                print(f"{host} audit {e['occurred_at']} {e['actor_name']} {e['action']} {e['outcome']} rid={e.get('request_id','')} {e.get('resource_id','')} {json.dumps(e.get('details'))}")
    elif cmd in ("mkjail", "rmjail"):
        host, user, name = sys.argv[2:5]
        tok = tokens().get(host + "/" + user)
        if cmd == "mkjail":
            st, b = call(host, "GET", "/storage/templates?limit=200", None, tok)
            tpl = [t["id"] for t in b.get("items", []) if t["name"] == "lab-tpl"] if st == 200 else []
            if not tpl:
                print(f"{host} mkjail {name}: no template lab-tpl ({st})")
                return
            st, b = call(host, "POST", "/containers", {"name": name, "template_id": tpl[0]}, tok)
        else:
            st, b = call(host, "GET", "/containers?limit=200", None, tok)
            ids = [c["id"] for c in b.get("items", []) if c["name"] == name] if st == 200 else []
            if not ids:
                print(f"{host} rmjail {name}: no such jail ({st})")
                return
            st, b = call(host, "DELETE", "/containers/" + ids[0], None, tok)
        if st != 202:
            print(f"{host} {cmd} {name}: {st} {json.dumps(clean(b))[:600]}")
            return
        task = b.get("task", b)
        tid = task["id"]
        for _ in range(240):
            st2, t = call(host, "GET", "/tasks/" + tid, None, tok)
            if st2 == 200 and t["status"] in ("succeeded", "failed", "cancelled", "interrupted"):
                break
            time.sleep(1)
        print(f"{host} {cmd} {name}: 202 task {tid} {t.get('status')} {json.dumps(t.get('error'))[:300]}")
    elif cmd in ("mkjailon", "rmid"):
        host, user, what, node = sys.argv[2:6]
        tok = tokens().get(host + "/" + user)
        if cmd == "mkjailon":
            st, b = call(host, "GET", "/storage/templates?limit=200&node=" + node, None, tok)
            tpl = [t["id"] for t in b.get("items", []) if t["name"] == "lab-tpl"] if st == 200 else []
            if not tpl:
                print(f"{host} mkjailon {what} {node}: no template lab-tpl ({st} {json.dumps(clean(b))[:300]})")
                sys.exit(1)
            st, b = call(host, "POST", "/containers?node=" + node, {"name": what, "template_id": tpl[0]}, tok)
        else:
            st, b = call(host, "DELETE", "/containers/" + what, None, tok)
        if st != 202:
            print(f"{host} {cmd} {what}: {st} Skep-Node={NODE} {json.dumps(clean(b))[:600]}")
            sys.exit(1)
        print(f"{host} {cmd} {what}: 202 Skep-Node={NODE}")
        task = b.get("task", b)
        tid = task["id"]
        t = {}
        for _ in range(240):
            st2, t = call(host, "GET", "/tasks/" + tid + "?node=" + node, None, tok)
            if st2 == 200 and t["status"] in ("succeeded", "failed", "cancelled", "interrupted"):
                break
            time.sleep(1)
        rid = (t.get("resource") or {}).get("id", "") if isinstance(t, dict) else ""
        print(f"{host} {cmd} {what}: task {tid} {t.get('status')} resource={rid or t.get('resource_id', '')} {json.dumps(t.get('error'))[:300]}")
    elif cmd == "taskget":
        host, user, tid, node = sys.argv[2:6]
        st, b = call(host, "GET", "/tasks/" + tid + "?node=" + node, None, tokens().get(host + "/" + user))
        if st == 200:
            print(f"{host} GET /tasks/{tid}?node={node}: 200 id={b.get('id')} node_id={b.get('node_id')} status={b.get('status')}")
        else:
            print(f"{host} GET /tasks/{tid}?node={node}: {st} {json.dumps(clean(b))[:400]}")
    elif cmd == "firsttask":
        host, user = sys.argv[2:4]
        st, b = call(host, "GET", "/tasks?limit=1", None, tokens().get(host + "/" + user))
        items = b.get("items", []) if isinstance(b, dict) else []
        print(items[0]["id"] if st == 200 and items else f"none ({st})")
    elif cmd == "jails":
        host, user = sys.argv[2:4]
        st, b = call(host, "GET", "/containers?limit=200", None, tokens().get(host + "/" + user))
        names = sorted(c["name"] for c in b.get("items", [])) if st == 200 else b
        print(f"{host} jails: {st} {names}")
    elif cmd == "task":
        host, user, tid = sys.argv[2:5]
        st, t = call(host, "GET", "/tasks/" + tid, None, tokens().get(host + "/" + user))
        print(f"{host} task {tid}: {st} {t.get('status') if isinstance(t, dict) else t}")
    elif cmd == "remove":
        host, user, name, cid = sys.argv[2:6]
        st, b = call(host, "POST", "/cluster/members/" + name + "/remove", {"cluster_id": cid}, tokens().get(host + "/" + user))
        print(f"{host} POST /cluster/members/{name}/remove as {user}: {st} {json.dumps(clean(b))[:2500]}")
    else:
        sys.exit(__doc__)


if __name__ == "__main__":
    main()
