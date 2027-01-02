"""lab7.py CASE: step 9c-1b1's lab check on the helpers of lab.py to lab6.py.
Cases: tools, H0, H1, H2, H3, H4, H5, H6, G, Z, end. A single pass
each; stops at the first unexpected answer. guard.py watches both guests from
their creation on: the hosts four times a second (jls; /dev/vmm and bhyve),
the three nodes' lists twice a second."""
import threading
import lab, lab2, lab4, lab6
from lab6 import *

J = "ha-j1"
V = "ha-v1"
for m in (lab, lab2, lab4, lab6):
    m.J = J
lab.V = V
lab6.MAX_STOPS = 8
TMP = "/tmp/skep9c1b1-tools"
lab6.TMP = TMP
BAK = lab.CONF + ".pre-9c1b1"
KINDS = (("jail", J), ("vm", V))
MAX_KILLS = 6


def guard_ok(c):
    for g in ("jail", "vm"):
        if os.path.exists(os.path.join(LAB, f"guard-{g}.VIOLATION")):
            raise Stop("two copies: " + open(os.path.join(LAB, f"guard-{g}.VIOLATION")).read())
        b = os.path.join(LAB, f"guard-{g}.beat")
        if not os.path.exists(b) or time.time() - json.load(open(b))["t"] > 15:
            raise Stop(f"the guard of the {g} does not answer")


# --- readings ------------------------------------------------------------

def coll7(kind, gid, what=""):
    return f"{lab.coll(kind)}/{gid}{what}"


def ident(c, h, kind, gid):
    """What must not change when a guest is not touched: the jail's JID, or
    the runner's PID of the VM."""
    if kind == "jail":
        return c.sh(h, f"jls -j skep-{gid} jid 2>/dev/null || echo none").strip()
    return c.sh(h, f"ps -ax -o pid= -o comm= -o command= | awk '$2 == \"bhyve\" && index($0, \"{gid}\") {{print $1}}' | tr '\\n' ' '").strip() or "none"


def ha(c, kind, gid, h=L, quiet=True):
    st, b = c.api(h, "GET", coll7(kind, gid, "/ha"), quiet=quiet)
    return b if st == 200 else {"status": st, "body": b}


def mark(c, h, gid):
    """The guest's line of skep-agent ha show: pending, on, or None."""
    o = c.sh(h, "sudo skep-agent ha show")
    m = re.search(rf"highly available: \S+ {gid} state (\w+)", o)
    return m and m.group(1)


def finding(c, h, gid):
    return re.search(rf"given to another node: \S+ {gid} owner (\S+)", c.sh(h, "sudo skep-agent ha show"))


def agree(c, S, kind, gid, on, h=L, timeout=20):
    """The setting, the API's view of the mark and ha show say the same."""
    def f():
        v = ha(c, kind, gid, h)
        host = (v.get("host") or {}).get("state")
        return v.get("on") is on and host == ("on" if on else None) and mark(c, h, gid) == ("on" if on else None)
    t = time.time()
    wait_or_stop(c, S, f"{kind}: HA {'on' if on else 'off'} in the state, the API and ha show", f, timeout, every=1)
    return round(time.time() - t, 1)


def checks(c, h):
    _, b = c.api(h, "GET", "/health", quiet=True)
    return b.get("status"), sorted(k for k, v in (b.get("checks") or {}).items() if v.get("status") != "ok")


def well7(c, S, on=True, timeout=180):
    """Three voters, skep-cluster's health ok, and nothing degraded but the exception."""
    want = ["ha_watchdog"] if on else []
    def f():
        return all(voters_ok(c, h) for h in IP) and all(checks(c, h) == ("degraded" if on else "ok", want) for h in IP)
    wait_or_stop(c, S, f"three voters; not ok: {want or 'nothing'}", f, timeout, every=3)


def ready7(c, S, kind, gid, target=ST, own=L):
    ids = node_ids(c)
    wait_or_stop(c, S, f"{target}'s replica of the {kind} is ready",
                 lambda: (lambda y: y and (y.get("setting") or {}).get("target") == ids[NAME[target]] and (y.get("replica_ready") or {}).get("ready")
                          and (y.get("replica") or {}).get("state") == "ready")(repl(c, kind, gid, own)), 120, every=3)


def put_ha(c, kind, gid, on, h=L, want=200):
    st, b = c.api(h, "PUT", coll7(kind, gid, "/ha"), {"on": on})
    c.expect(st == want, f"PUT ha {on} answered {st}")
    return b


def turn(c, S, kind, name, on):
    c.ctl(L, kind, "ha", "on" if on else "off", name)
    return agree(c, S, kind, S["ids"][name], on)


def refused7(c, st, b, code, reason=None, status=None):
    e = (b or {}).get("error") or {}
    c.expect(e.get("code") == code and (reason is None or (e.get("details") or {}).get("reason") == reason) and (status is None or st == status),
             f"refused {st} {e.get('code')} {(e.get('details') or {}).get('reason', '')}: {e.get('message')}")


def ended(c, h, t, timeout=120):
    """A task's end: (status, code)."""
    r = {}
    def f():
        r["t"] = task(c, h, t)
        return r["t"].get("status") not in ("pending", "running", None)
    if not c.wait(f"task {t}", f, timeout, every=1):
        raise Stop(f"task {t} did not end")
    e = r["t"].get("error") or {}
    return r["t"]["status"], e.get("code"), r["t"]


def act(c, h, kind, gid, action, **kw):
    """An action through the API: (status, code) of the refusal or of its task."""
    st, b = c.api(h, "POST", coll7(kind, gid, "/actions"), {"action": action, **kw}, quiet=True)
    if st >= 300:
        e = b["error"]
        c.log(f"{action}: {st} {e['code']}: {e['message']}")
        return "refused", e["code"]
    s, code, t = ended(c, h, (b.get("task") or b)["id"])
    c.log(f"{action}: task {s} {code or ''}: {(t.get('error') or {}).get('message', '')}")
    return s, code


def st7(c, h, kind, gid):
    x = one(c, h, kind, gid) or {}
    return state_of(kind, x), x.get("desired_state")


def running7(c, S, kind, gid, h=L):
    wait_or_stop(c, S, f"the {kind} runs on {h}", lambda: st7(c, h, kind, gid)[0] == "running", 90)


def started(c, S, kind, gid, h=L, timeout=60):
    """Starts it, asking again while the refusal is one that passes; the seconds it took."""
    t = time.time()
    while True:
        s, code = act(c, h, kind, gid, "start")
        if s == "succeeded":
            running7(c, S, kind, gid, h)
            return round(time.time() - t, 1)
        if code not in ("ha_no_lease", "cluster_state_unknown") or time.time() - t > timeout:
            raise Stop(f"start: {s} {code}")
        time.sleep(1)


def stopped7(c, S, kind, gid, h=L):
    s, code = act(c, h, kind, gid, "stop" if kind == "jail" else "force_stop")
    c.expect(s == "succeeded", f"the {kind} stopped: {s} {code}")
    wait_or_stop(c, S, f"the {kind} is down", lambda: st7(c, h, kind, gid)[0] == "stopped", 60)


def conf(c, h, on):
    """The one key, and the agent's restart."""
    if on:
        c.sh(h, f"""set -e
[ ! -e {BAK} ] && [ "$(sudo grep -c '"ha"' {CONF})" = 0 ]
sudo cp -p {CONF} {BAK}
sudo sh -c 'awk "NR==1 {{print; print \\"  \\\\\\"ha\\\\\\": {{\\\\\\"allow_without_watchdog\\\\\\": true}},\\"; next}} {{print}}" {BAK} > {CONF}'
""")
        new, old = (json.loads(c.sh(h, f"sudo cat {f}")) for f in (CONF, BAK))
        c.expect(new.pop("ha") == {"allow_without_watchdog": True} and new == old, f"{h}: agent.json has the one key more")
    else:
        c.sh(h, f"sudo sh -c 'cat {BAK} > {CONF}'")
        c.expect(c.sh(h, f"sudo sha256 -q {CONF}").strip() == lab.CONF_SHA[h], f"{h}: agent.json as at job 0")
    c.log(f"{h}: " + c.sh(h, f"sudo stat -f '%Sp %Su:%Sg %N' {CONF} {BAK}"))
    o = c.sh(h, 'sudo timeout -f 180 service skep_agent restart 2>&1; echo "exit $?"', check=False)
    c.expect("exit 0" in o, f"{h}: skep_agent restarted once")
    if not on:
        c.sh(h, f"sudo rm {BAK}")


CONF = lab.CONF


def lease_gone(c, S, h):
    """Until the agent of h itself holds no lease."""
    t = time.time()
    def f():
        o = c.sh(h, f"sudo {TMP}/agentsock GET /ha")
        return not json.loads(o.split(None, 1)[1])["held"]
    wait_or_stop(c, S, f"the agent of {h} holds no lease", f, 60, every=1)
    return round(time.time() - t, 1)


# --- the cases --------------------------------------------------------------

def h0(c, S):
    ids = node_ids(c)
    S["interval"], S["created"], S["files"] = {J: 900, V: 900}, {}, {}
    _, b = c.api(L, "GET", "/storage/templates", want=200, quiet=True)
    tpl = [t["id"] for t in b["items"] if t["name"] == "lab-tpl"][0]
    f = os.path.join(LAB, "ha-j1.json")
    json.dump({"name": J, "template_id": tpl, "limits": {"disk_quota": "3G"}}, open(f, "w"))
    c.ctl(L, "jail", "create", "-f", f, "--node", NAME[L], "--wait", "--json")
    f = os.path.join(LAB, "ha-v1.json")
    json.dump({"name": V, "firmware": "uefi", "cpu_count": 1, "memory": "256M", "disks": [{"size": "1G", "pool": "zroot"}]}, open(f, "w"))
    c.ctl(L, "vm", "create", "-f", f, "--node", NAME[L], "--wait", "--json")
    for kind, name in KINDS:
        g = json.loads(c.ctl(L, kind, "show", name, "--json")[1])
        g = g.get("container") or g.get("vm") or g
        c.expect(UUID.match(g["id"]) is not None and not g.get("nics"), f"{name} created: {g['id']}, no NIC")
        S["ids"][name], S["created"][name] = g["id"], g["created_at"]
        save(S)
        subprocess.Popen([sys.executable, os.path.join(LAB, "guard7.py"), kind, g["id"]], stdout=open(os.path.join(LAB, f"guard-{kind}.out"), "a"),
                         stderr=subprocess.STDOUT, start_new_session=True)
        wait_or_stop(c, S, "the guard watches", lambda: os.path.exists(os.path.join(LAB, f"guard-{kind}.beat")), 40)
        c.ctl(L, kind, "start", name, "--wait")
    write(c, S, S["ids"][J], L, "f1", 64)
    for kind, name in KINDS:
        c.ctl(L, kind, "replication", "set", name, "--target", NAME[ST], "--interval", "15m", "--json")
    for kind, name in KINDS:
        ready7(c, S, kind, S["ids"][name])
    before = {k: ident(c, L, k, S["ids"][n]) for k, n in KINDS}
    for kind, name in KINDS:
        gid = S["ids"][name]
        rc, out, err = c.ctl(L, kind, "ha", "on", name, check=False)
        c.expect(rc != 0 and "watchdog" in out + err, f"skepctl {kind} ha on without the exception: refused")
        st, b = c.api(L, "PUT", coll7(kind, gid, "/ha"), {"on": True}, quiet=True)
        refused7(c, st, b, "ha_refused", "no_watchdog", 409)
        v = ha(c, kind, gid)
        c.expect(v["on"] is False and v["host"] is None and mark(c, L, gid) is None, "nothing changed: HA off, no mark")
    for h in IP:
        conf(c, h, True)
    well7(c, S)
    c.expect(before == {k: ident(c, L, k, S["ids"][n]) for k, n in KINDS} and "none" not in before.values(), f"both guests ran throughout: {before}")


def h1(c, S):
    took = {}
    for kind, name in KINDS:
        gid = S["ids"][name]
        i0 = ident(c, L, kind, gid)
        took[kind] = [turn(c, S, kind, name, True), turn(c, S, kind, name, False)]
        c.expect(ident(c, L, kind, gid) == i0 != "none" and st7(c, L, kind, gid) == ("running", "running"), f"{name}, running: untouched ({i0})")
        stopped7(c, S, kind, gid)
        took[kind] += [turn(c, S, kind, name, True), turn(c, S, kind, name, False)]
        c.expect(ident(c, L, kind, gid) == "none" and st7(c, L, kind, gid) == ("stopped", "stopped"), f"{name}, stopped: untouched")
        took[kind].append(turn(c, S, kind, name, True))
        c.log(f"{name}: started with HA on after {started(c, S, kind, gid)} s")
        c.log(json.dumps(ha(c, kind, gid)))
        c.expect(ha(c, kind, gid)["protected"], f"{name}: protected")
    c.log(f"seconds until everything agreed (on, off, stopped: on, off, on): {took}")
    well7(c, S)


def h2(c, S):
    ids = node_ids(c)
    _, b = c.api(L, "GET", f"/backups?node={NAME[L]}", want=200)
    if not b["items"]:  # one backup in the whole run
        _, out, _ = c.ctl(L, "jail", "backup", "create", J, "--wait")
        c.expect("succeeded" in out, "a backup by hand of the HA jail")
        _, b = c.api(L, "GET", f"/backups?node={NAME[L]}", want=200)
    c.expect(len(b["items"]) == 1 and b["items"][0]["guest_id"] == S["ids"][J], "one backup, of ha-j1")
    bid = b["items"][0]["backup_id"]
    S["backup"] = bid
    save(S)
    for kind, name in KINDS:
        gid = S["ids"][name]
        for what, body in (("off", {"target": None}), ("to smith", {"target": NAME[SM]})):
            st, b = c.api(L, "PUT", coll7(kind, gid, "/replication"), body, quiet=True)
            refused7(c, st, b, "ha_on", status=409)
            ready7(c, S, kind, gid)
        i0 = ident(c, L, kind, gid)
        stopped7(c, S, kind, gid)
        st, b = c.api(L, "DELETE", coll7(kind, gid), quiet=True)
        refused7(c, st, b, "ha_on", status=409)
        ready7(c, S, kind, gid)
        if kind == "jail":
            st, b = c.api(L, "POST", f"/backups/restore?node={NAME[L]}", {"backup_id": bid, "mode": "over"}, quiet=True)
            if st == 202:  # refused in its task
                s, code, _ = ended(c, L, (b.get("task") or b)["id"])
                c.expect((s, code) == ("failed", "ha_on"), f"restore over: {s} {code}")
            else:
                refused7(c, st, b, "ha_on", status=409)
            f1_ok(c, S, L, gid)
            ready7(c, S, kind, gid)
        c.log(f"{name}: started again after {started(c, S, kind, gid)} s (was {i0})")
        st, b = c.api(L, "PUT", coll7(kind, gid, "/replication"), {"target": NAME[ST], "interval_s": 1200}, quiet=True)
        c.expect(st == 200 and b["setting"]["interval_s"] == 1200, f"a new interval goes through: {st}")
        c.api(L, "PUT", coll7(kind, gid, "/replication"), {"target": NAME[ST], "interval_s": 900}, want=200, quiet=True)
        ready7(c, S, kind, gid)
        agree(c, S, kind, gid, True)
    well7(c, S)


def h3(c, S):
    j, v = S["ids"][J], S["ids"][V]
    before = {k: ident(c, L, k, S["ids"][n]) for k, n in KINDS}
    stop_cluster(c, S, L)
    c.log(f"the agent's lease was gone {lease_gone(c, S, L)} s later")
    for kind, name in KINDS:
        gid = S["ids"][name]
        s, code = act(c, L, kind, gid, "restart")
        c.expect(s in ("refused", "failed") and code == "ha_no_lease", f"restart of {name} refused: {s} {code}")
        c.expect(st7(c, L, kind, gid) == ("running", "running"), f"{name}: still running, desired running")
    c.expect(before == {k: ident(c, L, k, S["ids"][n]) for k, n in KINDS}, f"both ran on untouched {before}")
    stopped7(c, S, "jail", j)
    s, code = act(c, L, "jail", j, "start")
    c.expect(s in ("refused", "failed") and code == "ha_no_lease", f"start of the stopped jail refused: {s} {code}")
    c.expect(st7(c, L, "jail", j) == ("stopped", "stopped"), "the jail: stopped, desired stopped")
    t = time.time()
    start_cluster(c, L)
    c.log(f"the start went through {started(c, S, 'jail', j)} s after it was asked for, {round(time.time() - t, 1)} s after skep_cluster was started")
    well7(c, S)
    turn(c, S, "jail", J, False)
    stop_cluster(c, S, L)
    lease_gone(c, S, L)
    stopped7(c, S, "jail", j)
    s, code = act(c, L, "jail", j, "start")
    c.expect(s == "succeeded", f"a jail without HA starts without the cluster: {s} {code}")
    running7(c, S, "jail", j)
    start_cluster(c, L)
    well7(c, S)
    turn(c, S, "jail", J, True)


KILL = """a=$(ls -t /var/db/skep/cluster/audit/audit-*.jsonl | head -1)
p=$(pgrep -x skep-api); n=$(stat -f %z $a); t0=$(date +%s)
echo ready $p
while :; do
  if [ $(stat -f %z $a) -gt $n ] && tail -c +$((n+1)) $a | grep -q '"entry_type":"guest.ha"'; then break; fi
  [ $(($(date +%s)-t0)) -lt 40 ] || { echo none; exit 1; }
done
sleep DELAY; date -u +%H:%M:%S.%N; kill -9 $p; echo "killed $p"
"""
KILLNOW = """p=$(pgrep -x skep-api); echo ready $p; read x; sleep DELAY; date -u +%H:%M:%S.%N; kill -9 $p; echo "killed $p"
"""


def h4_kill(c, S, kind, name, on, how, delay):
    """One kill: after the entry is applied on this node (and delay), or delay after the request."""
    gid = S["ids"][name]
    S["kills"] = S.get("kills", 0) + 1
    if S["kills"] > MAX_KILLS:
        raise Stop("no more kills are allowed")
    save(S)
    i0 = ident(c, L, kind, gid)
    scr = (KILL if how == "entry" else KILLNOW).replace("DELAY", str(delay))
    c.sh(L, f"cat > {TMP}/kill.sh <<'X'\n{scr}X\n")
    p = subprocess.Popen(["ssh", "-o", "BatchMode=yes", "aba@" + IP[L], f"sudo sh {TMP}/kill.sh"], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    c.log("killer: " + p.stdout.readline().strip())
    r = {}
    def ask():
        try:
            r["a"] = c.api(L, "PUT", coll7(kind, gid, "/ha"), {"on": on}, quiet=True)
        except Exception as e:
            r["a"] = f"{type(e).__name__}: {str(e)[:80]}"
    th = threading.Thread(target=ask)
    if how != "entry":
        p.stdin.write("go\n")
        p.stdin.flush()
    th.start()
    out = p.communicate(timeout=60)[0].strip().replace("\n", " ")
    hit = c.sh(L, "date -u +%H:%M:%S.%N; sudo skep-agent ha show; sudo sh -c 'tail -n 400 $(ls -t /var/db/skep/cluster/audit/audit-*.jsonl | head -1)' | grep '\"guest.ha\"' | tail -1").strip()
    th.join(120)
    c.log(f"kill {S['kills']} ({kind}, on={on}, {how} + {delay} s): {out}; the request: {json.dumps(r.get('a'))}\nright after it:\n{hit}")
    back = time.time()
    if not c.wait("skep-api answers again", lambda: answers(c), 25, every=0.5):
        c.sh(L, s_api("start"), check=False)
        wait_or_stop(c, S, "skep-api answers after service start", lambda: answers(c), 30)
    back = time.time()
    def same():
        v, m = ha(c, kind, gid), mark(c, L, gid)
        return "on" in v and (v["on"], (v.get("host") or {}).get("state"), m) in ((True, "on", "on"), (False, None, None)) and {"on": v["on"]}
    got = wait_or_stop(c, S, "the state and the mark agree", same, 90, every=1)
    took = round(time.time() - back, 1)
    c.expect(ident(c, L, kind, gid) == i0 != "none", f"{name} runs on ({i0})")
    c.expect(on or got["on"] is False or "error" in json.dumps(r.get("a")) or isinstance(r.get("a"), str), "an answered off stands")
    rec = {"kill": S["kills"], "kind": kind, "on": on, "how": f"{how}+{delay}s", "request": str(r.get("a"))[:120], "right_after": hit.replace("\n", " | ")[:400], "ended": got, "agree_after_s": took}
    S.setdefault("h4", []).append(rec)
    save(S)
    c.log("H4 record: " + json.dumps(rec, indent=1))


def answers(c):
    try:
        return c.api(L, "GET", "/health", quiet=True)[0] == 200
    except OSError:
        return False


def h4(c, S):
    turn(c, S, "jail", J, False)
    plan = [("jail", J, True, "entry", 0), ("jail", J, False, "entry", 0), ("vm", V, False, "entry", 0),
            ("vm", V, True, "request", 0.15), ("jail", J, True, "entry", 0.05), ("vm", V, False, "request", 0.25)]
    for kind, name, on, how, delay in plan:
        if ha(c, kind, S["ids"][name])["on"] is on:
            turn(c, S, kind, name, not on)
        time.sleep(2)
        h4_kill(c, S, kind, name, on, how, delay)
        guard_ok(c)
    for kind, name in KINDS:
        if not ha(c, kind, S["ids"][name])["on"]:
            turn(c, S, kind, name, True)
        else:
            agree(c, S, kind, S["ids"][name], True)
    well7(c, S)


def h5(c, S):
    gid = S["ids"][J]
    seen, others, stop = set(), [], threading.Event()
    def poll():
        while not stop.is_set():
            for h in IP:
                try:
                    o = subprocess.run(["ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=5", "aba@" + IP[h], "sudo skep-cluster status"], capture_output=True, text=True, timeout=20).stdout
                    if "ha_unprotected" in o:
                        seen.add(h)
                    hb = c.api(h, "GET", "/health", quiet=True)[1].get("checks") or {}
                    for k, v in hb.items():
                        if v.get("status") != "ok" and k != "ha_watchdog":
                            others.append((time.strftime("%H:%M:%S", time.gmtime()), h, k, v.get("message") or json.dumps(v)))
                except Exception as e:
                    c.log(f"poll {h}: {str(e)[:60]}")
            stop.wait(0.3)
    th = threading.Thread(target=poll, daemon=True)
    th.start()
    for frm, to in ((L, ST), (ST, L)):
        ready7(c, S, "jail", gid, target=to, own=frm)
        t0, on_all = time.time(), []
        r = {}
        def watch_on():
            while not r.get("end"):
                try:
                    v = fcall(SM, "GET", coll7("jail", gid, "/ha"), None, 4)
                    if v[0] == 200:
                        on_all.append(v[1]["on"])
                except Exception:
                    pass
                time.sleep(0.3)
        w = threading.Thread(target=watch_on, daemon=True)
        w.start()
        with Watch(c, "jail", gid) as wt:
            rc, lines, _ = ctl_stream(c, frm, ["jail", "move", J, "--to", NAME[to], "--wait"])
            wt.check()
            c.expect(rc == 0, f"move {frm} to {to} ended 0 after {round(time.time() - t0, 1)} s")
            running7(c, S, "jail", gid, to)
            took = agree(c, S, "jail", gid, True, h=to)
            wait_or_stop(c, S, f"no mark on {frm}", lambda: mark(c, frm, gid) is None and not finding(c, frm, gid), 30)
            down = wt.downtime(frm, to)
            wt.check()
        r["end"] = True
        w.join(5)
        c.expect(on_all and all(on_all), f"HA was on in all {len(on_all)} readings")
        f1_ok(c, S, to, gid)
        c.log(f"H5 record: {frm} to {to}: down {down} s, the mark agreed {took} s after the end; longest gaps {wt.gaps()} {wt.api_gaps()}")
        S.setdefault("h5", []).append({"from": frm, "to": to, "down_s": down, "wait_s": lines and round(lines[-1][0] - t0, 1)})
        save(S)
    ready7(c, S, "jail", gid)
    time.sleep(5)
    stop.set()
    th.join(30)
    c.log("other checks seen not ok: " + json.dumps(others, indent=1))
    c.expect(not seen, f"ha_unprotected did not appear: {seen}")
    c.expect({x[2] for x in others} <= {"moves"}, "no check but moves was not ok for a moment")
    well7(c, S)


def h6(c, S):
    gid = S["ids"][J]
    o = c.sh(L, f"sudo skep-agent ha clear -yes {gid} 2>&1; echo \"exit $?\"", check=False)
    c.expect("exit 0" not in o and re.search("[Tt]urn(ed)? HA off|HA is on", o), "ha clear while HA is on: refused")
    agree(c, S, "jail", gid, True)


def g(c, S):
    gid = S["ids"][J]
    ids = node_ids(c)
    if ha(c, "jail", gid)["on"]:
        turn(c, S, "jail", J, False)
    if st7(c, L, "jail", gid)[0] != "stopped":
        stopped7(c, S, "jail", gid)
    any_copy(c, S, L, gid)
    ready7(c, S, "jail", gid)
    rv = repl(c, "jail", gid, L)
    base = (rv["replica"].get("base") or {}).get("snapshot")  # what star's agent holds; the state's base is older
    c.expect(rv["replica"]["state"] == "ready" and base, f"star's replica is at {base}")
    snaps = c.sh(L, f"zfs list -H -t snapshot -o name -s creation {ds_of('jail', L, gid)} | grep skep-repl | tail -1").strip()
    c.expect(snaps.endswith("@" + base), f"and that is the newest base here: {snaps}")
    wait_or_stop(c, S, "no copy or other task of the jail", lambda: not [t for t in gtasks(c, L, gid) if t.get("status") in ("pending", "running")], 60)
    c.expect(mark(c, L, gid) is None and st7(c, L, "jail", gid) == ("stopped", "stopped"), "no mark, stopped")
    move = str(__import__("uuid").uuid4())
    S["G"] = {"move": move, "base": base}
    save(S)
    for h in (ST, L):
        c.expect("api-exit 0" in c.sh(h, s_api("stop"), check=False), f"{h}: skep_api stopped")
        c.expect(c.sh(h, "pgrep -x skep-api || echo none").strip() == "none", f"{h}: no skep-api runs")
    S["api_down"] = True
    save(S)
    for typ in ("moving", "owner"):
        o = c.sh(L, f"sudo -u skep {TMP}/hagap {typ} {gid} {move} {ids[NAME[ST]]} {base}", check=False)
        c.expect('"outcome":"applied"' in o, f"guest.{typ} applied: {o.strip()}")
    t = time.time()
    wait_or_stop(c, S, "langrishe's agent has the finding", lambda: finding(c, L, gid), 20, every=1)
    c.log(f"the finding after {round(time.time() - t, 1)} s")
    c.expect(time.time() - t < 16, "within 15 s")

    def refused_start(when):
        o = c.sh(L, f"sudo {TMP}/agentsock POST /containers/{gid}/actions '{{\"action\":\"start\"}}'", check=False)
        c.expect("guest_elsewhere" in o and o.startswith("409"), f"{when}: the start as root is refused: {o.strip()[:300]}")
        c.expect(c.sh(L, f"jls -j skep-{gid} jid 2>/dev/null || echo none").strip() == "none", "the jail does not run")
    refused_start("the cluster answers")
    stop_cluster(c, S, L)
    refused_start("skep_cluster stopped")
    lease_gone(c, S, L)
    refused_start("skep_cluster stopped, the lease run out")
    start_cluster(c, L)
    wait_or_stop(c, S, "three voters", lambda: voters_ok(c, L), 60)
    refused_start("skep_cluster started again")
    guard_ok(c)
    o = c.sh(L, f"sudo {TMP}/agentsock DELETE /containers/{gid}", check=False)
    c.expect(o[:3] in ("200", "202"), f"the delete is accepted: {o.strip()[:200]}")
    tid = json.loads(o.split(None, 1)[1])
    tid = (tid.get("task") or tid)["id"]
    def done():
        x = json.loads(c.sh(L, f"sudo {TMP}/agentsock GET /tasks/{tid}").split(None, 1)[1])
        return (x.get("task") or x).get("status") not in ("pending", "running") and x
    x = wait_or_stop(c, S, "the delete's task", done, 120)
    c.expect((x.get("task") or x)["status"] == "succeeded", f"the delete succeeded: {json.dumps(x)[:300]}")
    def gone():
        lst = json.loads(c.sh(L, f"sudo {TMP}/agentsock GET /containers").split(None, 1)[1])
        return (gid not in json.dumps(lst) and not finding(c, L, gid) and mark(c, L, gid) is None
                and c.sh(L, f"jls -j skep-{gid} jid 2>/dev/null || echo none").strip() == "none"
                and c.sh(L, f"zfs list -H -o name -r zroot/skep | grep {gid} || echo none").strip() == "none")
    wait_or_stop(c, S, "langrishe has no copy: ha show, jls, the guest list, zfs", gone, 60)
    for h in (L, ST):
        c.expect("api-exit 0" in c.sh(h, s_api("start"), check=False), f"{h}: skep_api started")
    S["api_down"] = False
    save(S)
    x = wait_or_stop(c, S, "star has the jail, stopped", lambda: (lambda y: y if y and y.get("state") == "stopped" and not y.get("moving") else None)(item(c, ST, "jail", gid)), 180)
    c.expect(x.get("desired_state") == "stopped", f"desired {x.get('desired_state')}")
    wait_or_stop(c, S, "star owns it on every node, and nobody else lists it", lambda: set(owners(c, gid).values()) == {NAME[ST]} and all(item(c, h, "jail", gid) is None for h in (L, SM)), 90)
    f1_ok(c, S, ST, gid)
    c.expect(not any(finding(c, h, gid) for h in IP), "no finding is left")
    wait_or_stop(c, S, "the move has ended", lambda: (lambda v: v[0] == 200 and not v[1].get("moving") and not v[1].get("activation_pending") and (v[1].get("last_move") or {}).get("result") == "completed")(mview(c, "jail", gid)), 60)
    c.log("star only: " + c.sh(ST, f"zfs list -H -o name -r zroot/skep | grep {gid}"))
    well7(c, S)


def z(c, S):
    for kind, name in KINDS:
        gid = S["ids"].get(name)
        if not gid:
            continue
        own = where_is(c, gid)
        if ha(c, kind, gid, own).get("on"):
            c.ctl(own, kind, "ha", "off", name)
            agree(c, S, kind, gid, False, h=own)
        c.ctl(own, kind, "replication", "off", name, "--json")
        if st7(c, own, kind, gid)[0] == "running":
            stopped7(c, S, kind, gid, own)
        time.sleep(3)
        c.ctl(own, kind, "delete", name, "--wait")
        wait_or_stop(c, S, f"{name} gone from every list", lambda: all(item(c, h, kind, gid) is None for h in IP) and not any(owners(c, gid).values()), 180)
        time.sleep(5)
        for h in IP:
            if [r for r in replicas(c, h) if r["guest_id"] == gid]:
                c.ctl(h, "replica", "discard", gid, "--node", NAME[h], "--guest-id", gid, "--json")
                wait_or_stop(c, S, f"{h}: its replica is gone", lambda: not [r for r in replicas(c, h) if r["guest_id"] == gid], 120)
    for h in IP:
        _, b = c.api(h, "GET", f"/backups?node={NAME[h]}", want=200, quiet=True)
        # Skep has no command that deletes a backup file, and the approval is
        # for "through Skep" only: the one file stays and is reported.
        c.expect([x["backup_id"] for x in b["items"]] == ([S["backup"]] if h == L and S.get("backup") else []), f"{h}: no backup but this run's: {json.dumps(b['items'])[:600]}")
        _, b = c.api(h, "GET", f"/ha/set-aside?node={NAME[h]}", want=200, quiet=True)
        for x in b.get("items", []):
            c.ctl(h, "ha", "set-aside", "discard", x["id"], "--node", NAME[h], "--guest-id", x["guest_id"])
        o = c.sh(h, f"zfs list -H -t all -o name -r {POOL[h]}/skep | grep -E 'skep-repl|skep-backup|/replica/.|setaside/.|{'|'.join(S['ids'].values())}' || echo none")
        c.expect(o.strip() == "none", f"{h}: nothing of the guests is left")
    open(os.path.join(LAB, "guard.stop"), "w").close()
    time.sleep(3)
    for k in ("jail", "vm"):
        c.expect(not os.path.exists(os.path.join(LAB, f"guard-{k}.VIOLATION")), f"the guard of the {k} saw no violation")
        c.log(open(os.path.join(LAB, f"guard-{k}.out")).read().splitlines()[-1][:500])
    for h in IP:
        conf(c, h, False)
        c.sh(h, f"rm -rf {TMP}")
    well7(c, S, on=False)


def run7(c, S, case):
    if case == "tools":
        for h in (L, ST):
            c.sh(h, f"mkdir -p {TMP}")
            for b in ("agentsock", "hagap"):
                c.scp(h, os.path.join(LAB, "bin", b), f"{TMP}/{b}")
            c.sh(h, f"chmod 755 {TMP} {TMP}/*; ls -l {TMP}; sudo {TMP}/agentsock GET /ha")
        return
    if case == "end":
        run6(c, S, "end")
        for h in IP:
            o = c.sh(h, "sudo skep-agent ha show; ls /usr/local/etc/skep; pgrep -fl 'skep9c1b1|kill.sh' || echo no-program")
            c.expect("No guest of this host is marked" in o and "given to" not in o and "pre-9c1b1" not in o and "no-program" in o, f"{h}: no mark, no finding, no copy of agent.json, no program")
        return
    login(c)
    {"H0": h0, "H1": h1, "H2": h2, "H3": h3, "H4": h4, "H5": h5, "H6": h6, "G": g, "Z": z}[case](c, S)
    if case != "Z":
        guard_ok(c)


if __name__ == "__main__":
    case = sys.argv[1]
    if case not in ("tools", "H0", "H1", "H2", "H3", "H4", "H5", "H6", "G", "Z", "end"):
        sys.exit("no such case; nothing was done")
    c = Case("lab-" + case)
    S = load()
    for k in ("files", "ids"):
        S.setdefault(k, {})
    try:
        run7(c, S, case)
        save(S)
        c.log(f"=== case {case}: as expected ===")
    except Exception as e:
        import traceback
        c.log(traceback.format_exc())
        c.log(f"=== case {case}: STOPPED: {type(e).__name__}: {e} ===")
        save(S)
        # In case G star's skep-api starts only once langrishe's copy is gone: by hand.
        if "two copies" not in str(e) and not (case == "G" and S.get("api_down")):
            for h in IP:
                for s in ("cluster", "agent", "api"):
                    c.sh(h, f"sudo service skep_{s} status || sudo timeout -f 120 service skep_{s} start", check=False)
        stop_dump(c, S)
        sys.exit(2)
