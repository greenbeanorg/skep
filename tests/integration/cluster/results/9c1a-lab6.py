"""lab6.py CASE: step 9c-1a's lab check on the helpers of lab.py, lab2.py and
lab4.py. Cases: check, rec, unrec, L0a, L0b, L1, L2, L3, C, M, N1, N2, N3, Z,
end. A single pass each; stops at the first unexpected answer. During every
case with a jail the watcher reads the hosts (jls) four times a second and
the three nodes' lists twice a second."""
import math
import lab, lab2, lab4
from lab4 import *

lab.J = lab2.J = lab4.J = J = "ls-j1"
TMP = "/tmp/skep9c1a-tools"
LEN = 35.0
MAX_STOPS = 12


def tools(c):
    for h in IP:
        c.sh(h, f"mkdir -p {TMP}")
        for b in ("lease-rec", "agentsock"):
            c.scp(h, os.path.join(LAB, "bin", b), f"{TMP}/{b}")
        c.sh(h, f"""chmod 755 {TMP}/lease-rec {TMP}/agentsock; touch {TMP}/rec.jsonl; chmod 644 {TMP}/rec.jsonl
sudo daemon -f -p {TMP}/rec.pid -o {TMP}/rec.jsonl {TMP}/lease-rec -for 9h -each {TMP}/each
sleep 2; tail -1 {TMP}/rec.jsonl; ps -o pid,command -p $(sudo cat {TMP}/rec.pid)""")


def each(c, on):
    for h in IP:
        c.sh(h, f"touch {TMP}/each" if on else f"rm -f {TMP}/each")


def rec(c, h, t0, t1=None):
    """The recorder's lines of h between two of merrick's times."""
    n = int(time.time() - t0) + 20
    p = subprocess.run(["ssh", "-o", "BatchMode=yes", "aba@" + IP[h], f"tail -n {n} {TMP}/rec.jsonl"], capture_output=True, text=True, timeout=60, check=True)
    out = []
    for x in p.stdout.splitlines():
        try:
            r = json.loads(x)
        except ValueError:
            continue
        if t0 <= r["wall"] <= (t1 or 1e12):
            out.append(r)
    if not out:
        raise Stop(f"{h}: the recorder has no line of this time")
    gaps = max([b["mono"] - a["mono"] for a, b in zip(out, out[1:])] or [0]) / 1000
    if gaps > 5:
        c.log(f"{h}: the recorder's longest gap is {gaps:.1f} s")
    return out


def left(r, who):
    """Seconds left as who (lease or agent) said; None without an answer."""
    v = r[who]
    if v.get("remaining_ms") is None:
        return None
    return v["remaining_ms"] / 1000 if v.get("held") else 0.0


def at(r, who):
    return r["wall"] + (r[who]["from"] - r["mono"]) / 1000


def ends(r, who):
    """When the lease ends as who said, by the host's wall clock, to the reading's error."""
    x = left(r, who)
    return at(r, who) + x if x else None


def smallest(rs, who):
    v = [(left(r, who), utc(r["wall"])) for r in rs if left(r, who) is not None]
    return min(v) if v else None


def unanswered(rs, who):
    return sum(1 for r in rs if left(r, who) is None)


def utc(t):
    return datetime.datetime.fromtimestamp(t, datetime.timezone.utc).strftime("%H:%M:%S.%f")[:-3]


def never_above(c, h, rs):
    """The agent's remaining time is never above skep-cluster's at one moment."""
    worst = None
    for r in rs:
        a, l = r["agent"], r["lease"]
        if not a.get("held") or l.get("remaining_ms") is None:
            continue
        # the agent said a at some moment of its call; at the end of the
        # lease's call at least this much of it is left:
        low = a["remaining_ms"] - (l["to"] - a["from"])
        d = low - (l["remaining_ms"] if l.get("held") else 0)
        if worst is None or d > worst[0]:
            worst = (d, utc(r["wall"]))
    c.log(f"{h}: the agent's time against skep-cluster's, at most: {worst and round(worst[0], 1)} ms over at {worst and worst[1]} ({len(rs)} lines)")
    if worst and worst[0] > 2:
        raise Stop(f"{h}: the agent's lease is longer than skep-cluster's by {worst[0]} ms at {worst[1]}")
    return worst and round(worst[0], 1)


def leader(c):
    for h in IP:
        o = c.sh(h, "sudo skep-cluster status 2>&1 | grep '^Raft:'", check=False)
        if "leader," in o and "leader," == o.split(":", 1)[1].split()[0]:
            return h, o.strip()
    return None, ""


def the_leader(c, S):
    r = {}

    def f():
        h, o = leader(c)
        r["h"] = h
        return h
    wait_or_stop(c, S, "a leader", f, 30, every=1)
    return r["h"]


def stop_cluster(c, S, h):
    S["stops"] = S.get("stops", 0) + 1
    if S["stops"] > MAX_STOPS:
        raise Stop("no more stops of skep_cluster are allowed")
    save(S)
    t = time.time()
    o = c.sh(h, 'date +%s.%N; sudo timeout -f 120 service skep_cluster stop; echo "exit $?"; date +%s.%N')
    c.expect("exit 0" in o, f"{h}: skep_cluster stopped (stop {S['stops']} of {MAX_STOPS})")
    return t, float(o.split()[0])


def start_cluster(c, h):
    o = c.sh(h, 'date +%s.%N; sudo timeout -f 120 service skep_cluster start; echo "exit $?"; date +%s.%N', check=False)
    c.expect("exit 0" in o, f"{h}: skep_cluster started")
    return float(o.split()[0])


def well(c, S, what="three voters, health ok"):
    t = time.time()
    wait_or_stop(c, S, what, lambda: all_well(c), 180)
    return round(time.time() - t, 1)


def grants(rs, who="lease"):
    """[(asked at, ends)] of each new grant seen: the end moved forward by more than 0.5 s."""
    out, last = [], None
    for r in rs:
        e = ends(r, who)
        if e and (last is None or e > last + 0.5):
            out.append((e - LEN, e))
        if e:
            last = max(e, last or 0)
    return out


def held_all(c, S):
    """Every node holds a lease now, and its agent says so."""
    def f():
        for h in IP:
            r = json.loads(c.sh(h, f"sudo {TMP}/lease-rec -one"))
            if not (r["lease"].get("held") and r["agent"].get("held") and r["read"].get("confirmed")):
                return False
        return True
    wait_or_stop(c, S, "a lease on every node and agent, ha-read confirmed", f, 60)


def cpu(c):
    out = {}
    for h in IP:
        o = c.sh(h, "sudo ps -axo time,command | grep -E 'skep-(cluster|agent|api) ' | grep -v -E 'grep|daemon'")
        d = {"wall": time.time()}
        for x in o.splitlines():
            f = x.split()
            m = re.search(r"skep-(cluster|agent|api)", x)
            p = [float(q) for q in f[0].split(":")]
            d[m.group(1)] = sum(v * 60 ** i for i, v in enumerate(reversed(p)))
        out[h] = d
    return out


def table(c, S, key, rows):
    S.setdefault("tables", {})[key] = rows
    save(S)
    c.log(f"TABLE {key}: {json.dumps(rows, indent=1)}")


def l0b(c, S):
    a, b = S["cpu0"], cpu(c)
    t0 = S["L0"]
    c.expect(time.time() - t0 >= 600, f"{time.time() - t0:.0f} s at rest")
    rows = {}
    for h in IP:
        rs = rec(c, h, t0)
        never_above(c, h, rs)
        dt = b[h]["wall"] - a[h]["wall"]
        rows[h] = {"lines": len(rs), "smallest_lease_s": smallest(rs, "lease"), "smallest_agent_s": smallest(rs, "agent"),
                   "not_held": sum(1 for r in rs if not r["lease"].get("held") or not r["agent"].get("held")),
                   "not_confirmed": sum(1 for r in rs if "read" in r and not r["read"].get("confirmed")),
                   "cpu_percent": {k: round(100 * (b[h][k] - a[h][k]) / dt, 2) for k in ("cluster", "agent", "api")}}
    table(c, S, "L0", rows)
    for h, r in rows.items():
        c.expect(r["not_held"] == 0 and r["not_confirmed"] == 0, f"{h}: a lease throughout, ha-read confirmed throughout")
        c.expect(r["smallest_lease_s"][0] >= 28.9, f"{h}: smallest lease {r['smallest_lease_s']}")


def l1(c, S, n):
    held_all(c, S)
    ld = the_leader(c, S)
    t0 = time.time()
    time.sleep(3)
    _, t_stop = stop_cluster(c, S, ld)
    time.sleep(60)
    nl = the_leader(c, S)
    t_start = start_cluster(c, ld)
    w = well(c, S)
    time.sleep(8)
    row = {"stopped": ld, "at": utc(t_stop), "new_leader": nl, "well_after_start_s": w}
    for h in IP:
        rs = rec(c, h, t0)
        never_above(c, h, rs)
        if h != ld:
            g = [x for x in grants(rs) if x[0] >= t_stop]
            row[h] = {"smallest_lease_s": smallest(rs, "lease"), "smallest_agent_s": smallest(rs, "agent"),
                      "first_grant_asked_s_after_stop": g and round(g[0][0] - t_stop, 2)}
        else:
            down = [r for r in rs if t_stop + 1.5 < at(r, "agent") < t_start]
            e = [ends(r, "agent") for r in down if ends(r, "agent")]
            out = [r for r in down if not r["agent"].get("held")]
            up = [r for r in rs if r["wall"] > t_start and r["agent"].get("held")]
            row[h] = {"deadline_moved_forward_s": round(max(e) - e[0], 3) if e else None, "agent_ran_out_s_after_stop": out and round(out[0]["wall"] - t_stop, 1),
                      "reasons_while_down": sorted({r["agent"].get("reason") for r in down if r["agent"].get("reason")}),
                      "agent_holds_again_s_after_start": up and round(up[0]["wall"] - t_start, 1)}
    S.setdefault("L1", []).append(row)
    save(S)
    c.log("L1 row: " + json.dumps(row, indent=1))
    for h in IP:
        if h != ld:
            c.expect(row[h]["smallest_lease_s"][0] > 15 and row[h]["smallest_agent_s"][0] > 15, f"{h}: never down to 15 s: {row[h]['smallest_agent_s']}")
    r = row[ld]
    c.expect(r["agent_ran_out_s_after_stop"] and r["agent_ran_out_s_after_stop"] <= 36 and (r["deadline_moved_forward_s"] or 0) < 0.1, f"{ld}: the deadline ran out within 35 s, not extended")
    c.expect(r["agent_holds_again_s_after_start"] and r["agent_holds_again_s_after_start"] <= 20, f"{ld}: holds again within 20 s")


def cut(c, S, h, key):
    """pf on h for 90 s; h leads or not. The rows of L2 and L3."""
    held_all(c, S)
    ld = the_leader(c, S)
    each(c, True)
    time.sleep(6)
    t0 = time.time()
    try:
        o = pf(c, "block", h)
        t_cut = time.time()
        c.expect("Status: Enabled" in o and o.count("block drop") >= 8, "pf enabled with the four rules")
        time.sleep(90 - 3)
        others = [x for x in IP if x != h]
        nl = [x for x in others if "leader," == c.sh(x, "sudo skep-cluster status 2>&1 | grep '^Raft:'").split(":", 1)[1].split()[0]]
    finally:
        pf_clean(c, h)
    t_open = time.time()
    w = well(c, S)
    time.sleep(35)
    each(c, False)
    row = {"cut": h, "leader_before": ld, "leader_during": nl, "cut_between": [utc(t0), utc(t_cut)], "opened_before": utc(t_open), "well_after_s": w}
    for x in IP:
        rs = rec(c, x, t0 - 2)
        never_above(c, x, rs)
        if x != h:
            g = [q for q in grants(rs) if q[0] >= t_cut]
            row[x] = {"smallest_lease_s": smallest(rs, "lease"), "smallest_agent_s": smallest(rs, "agent"), "first_grant_asked": g and utc(g[0][0]), "first_grant_t": g and g[0][0],
                      "ends_of_leases_from_before_the_cut": utc(max([e for a, e in grants(rs) if a < t_cut] or [0]))}
        else:
            dark = [r for r in rs if t_cut < r["wall"] < t_open - 4]
            out = [r for r in dark if not r["lease"].get("held")]
            aout = [r for r in dark if not r["agent"].get("held")]
            last = max([e for a, e in grants([r for r in rs if r["wall"] < t_open - 4])] or [0])
            after = [r for r in dark if out and r["wall"] >= out[0]["wall"]]
            back = [r for r in rs if r["wall"] > t_open - 4 and r["lease"].get("held")]
            g = [q for q in grants(dark) if q[0] > t_cut + 0.5]
            row[x] = {"lease_ended_s_after_cut": out and round(out[0]["wall"] - t_cut, 1), "agent_ended_s_after_cut": aout and round(aout[0]["wall"] - t_cut, 1),
                      "last_end": utc(last), "last_end_t": last, "granted_during_the_cut": len(g), "held_again_after_it_ended": sum(1 for r in after if r["lease"].get("held")),
                      "confirmed_after_it_ended": sum(1 for r in after if (r.get("read") or {}).get("confirmed")),
                      "current_after_it_ended": f"{sum(1 for r in after if (r.get('read') or {}).get('current'))} of {sum(1 for r in after if 'read' in r)}",
                      "reasons": sorted({r["lease"].get("reason") for r in after}), "holds_again_s_after_open": back and round(back[0]["wall"] - t_open, 1)}
    table(c, S, key, row)
    r = row[h]
    c.expect(r["lease_ended_s_after_cut"] is not None and r["lease_ended_s_after_cut"] <= 36.5 and r["granted_during_the_cut"] == 0 and r["held_again_after_it_ended"] == 0,
             f"{h}: its lease ended {r['lease_ended_s_after_cut']} s after the cut, and no new one")
    c.expect(r["confirmed_after_it_ended"] == 0, f"{h}: ha-read was not confirmed from then on (current {r['current_after_it_ended']})")
    for x in others:
        c.expect(row[x]["smallest_lease_s"][0] > 15 and row[x]["smallest_agent_s"][0] > 15, f"{x}: never down to 15 s: {row[x]['smallest_agent_s']}")
    c.expect(r["holds_again_s_after_open"] and r["holds_again_s_after_open"] <= 30, f"{h}: a lease again {r['holds_again_s_after_open']} s after the rules went")
    return row


def agent_task(c, h, path, req):
    """The request to the agent's own socket; its task, once it has ended."""
    t0 = time.time()
    o = c.sh(h, f"sudo {TMP}/agentsock -actor lab-helper POST {path} '{json.dumps(req)}'", check=False)
    st, body = o.split(None, 1)
    b = json.loads(body)
    t = b.get("task") or b
    c.expect(st in ("200", "202") and t.get("id"), f"{h}: {path} answered {st}")
    while t.get("status") in ("pending", "running", None):
        if time.time() - t0 > 60:
            raise Stop(f"{h}: the task {t.get('id')} did not end")
        time.sleep(0.5)
        t = json.loads(c.sh(h, f"sudo {TMP}/agentsock GET /tasks/{t['id']}").split(None, 1)[1])
        t = t.get("task") or t
    c.log(f"task: {json.dumps(tline(t))}")
    return t, round((iso(t["finished_at"]) - iso(t["created_at"])).total_seconds(), 1)


def why(c, h, t):
    """The task's real refusal, from the agent's log: the API shows task_failed (a fault of the product, N1)."""
    o = c.sh(h, f"sudo grep -a {t['id']} /var/log/daemon.log | grep '\"msg\":\"task failed\"' | tail -1", check=False)
    if not o.strip():
        return None, None
    e = json.loads(o[o.index("{"):])["error"]
    return e.split(":", 1)[0], e.split(":", 1)[1].strip()


NOT_PENDING = "no activation of this move pending on this node"
MOVE_OPEN = "shows this move under way"


def refused(t):
    e = t.get("error") or {}
    if isinstance(e, str):
        e = json.loads(e)
    return e.get("code"), (e.get("details") or {}).get("reason"), e.get("message")


def no_trace(c, S, gid, h):
    """h has no row and no guest, and its replica is ready."""
    o = c.sh(h, f"sudo {TMP}/agentsock GET /moves")
    c.expect(gid not in o, f"{h}: no move row")
    c.expect(item(c, h, "jail", gid) is None, f"{h}: does not list the guest")
    r = [x for x in replicas(c, h) if x["guest_id"] == gid]
    c.expect(len(r) == 1 and r[0]["state"] == "ready" and r[0]["role"] == "target", f"{h}: the replica is still ready")


def ready(c, S, ids, own):
    gid = S["ids"][J]
    wait_or_stop(c, S, f"{J} runs on {own}, replica ready on {OTHER[own]}, health ok",
                 lambda: (lambda x: x and x.get("state") == "running" and not x.get("moving"))(item(c, own, "jail", gid))
                 and settings_ok(repl(c, "jail", gid), ids, OTHER[own]) and all(health_ok(c, h) for h in IP), 180)


def back(c, S, ids):
    """Brings the jail back to langrishe."""
    gid = S["ids"][J]
    if where_is(c, gid) != L:
        ready(c, S, ids, ST)
        plain_move(c, S, "jail", J, ST, L)
    ready(c, S, ids, L)


def abort_at(c, S, ids, step):
    gid = S["ids"][J]
    ready(c, S, ids, L)
    rec_ = {"step": step}
    with Watch(c, "jail", gid) as w:
        r = start_move(c, S, "jail", J, ST, L)
        end = time.time() + 180
        while True:
            st, v = mview(c, "jail", gid, h=L)
            if st == 200 and v.get("step") in ((step,) if step == "copying" else ("stopping", "last_copy", "confirming")):
                break
            if time.time() > end or (v.get("last_move") or {}).get("move_id") == r["move_id"]:
                raise Stop(f"step {step} not seen: {v}")
            time.sleep(0.03)
        t1 = time.time()
        rc, out, err = c.ctl(L, "jail", "move", "abort", J, "--json", check=False)
        rec_.update(seen=v.get("step"), exit=rc, answer=(out + err).strip()[:300], move_id=r["move_id"])
        v = wait_ended(c, S, "jail", gid, r["move_id"])
        rec_["last_move"] = v.get("last_move")
        c.expect(rc == 0 and v["last_move"]["result"] == "aborted", f"aborted at {rec_['seen']}: {v['last_move']}")
        stays(c, S, gid, "N2")
        time.sleep(2)
        w.check()
        w.alive()
        c.expect(not entries_check(c, w, gid), "no owner entry")
        down = [t for t, a, _ in w.host[L] if not a]
        rec_["not_seen_running_s"] = round(max(down) - min(down), 2) if down else 0
        if down:
            rec_["runs_again_s_after_abort"] = round(min(t for t, a, _ in w.host[L] if a and t > max(down)) - t1, 2)
    c.expect(gid not in c.sh(L, f"sudo {TMP}/agentsock GET /moves"), "no move row left on langrishe")
    f1_ok(c, S, L, gid)
    c.log("N2 abort: " + json.dumps(rec_))
    S.setdefault("N2", []).append(rec_)
    save(S)


def n3(c, S, ids, n):
    gid = S["ids"][J]
    back(c, S, ids)
    row = {"try": n}
    waiting = []
    with Watch(c, "jail", gid) as w:
        # The stopper waits on star with its connection open; one line lets it go.
        S["stops"] = S.get("stops", 0) + 1
        if S["stops"] > MAX_STOPS:
            raise Stop("no more stops of skep_cluster are allowed")
        save(S)
        p = subprocess.Popen(["ssh", "-o", "BatchMode=yes", "aba@" + IP[ST], "sudo sh -c 'read go && [ \"$go\" = go ] && { date +%s.%N; timeout -f 120 service skep_cluster stop; echo exit $?; date +%s.%N; }'"],
                             stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
        time.sleep(2)
        t0 = time.time()
        r = start_move(c, S, "jail", J, ST, L)
        while True:
            _, b = lab.fcall(SM, "GET", "/cluster/guests", None, 4)
            o = [x["owner"]["node_name"] for x in b["items"] if x["id"] == gid]
            if o == [NAME[ST]]:
                break
            if time.time() - t0 > 180:
                p.stdin.close()
                raise Stop("the owner did not change")
            time.sleep(0.02)
        t_seen = time.time()
        out, _ = p.communicate("go\n", timeout=130)
        c.log(f"the new owner seen {utc(t_seen)}; star's stop:\n{out}")
        c.expect("exit 0" in out, f"star's skep_cluster stopped (stop {S['stops']} of {MAX_STOPS})")
        stopped = time.time()
        while time.time() - stopped < 40:
            w.check()
            try:
                st, v = lab.fcall(ST, "GET", f"/containers/{gid}/move", None, 4)
                x = (st, v.get("step"), v.get("message")) if st == 200 else (st, (v.get("error") or {}).get("code"), None)
            except Exception as e:
                x = ("no answer", str(e)[:60], None)
            if not waiting or waiting[-1][1] != x:
                waiting.append((utc(time.time()), x))
            time.sleep(1)
        ran = any(a for t, a, _ in w.host[ST])
        acts = [tline(t) for t in json.loads(c.sh(ST, f"sudo {TMP}/agentsock GET '/tasks?limit=50'").split(None, 1)[1])["items"]
                if t["type"] == "guest.activate" and t["resource_id"] == gid and (iso(t["created_at"]).timestamp() > t0)]
        logs = [why(c, ST, t) for t in acts if t["status"] == "failed"]
        on_l = [a for t, a, _ in w.host[L]][-1]
        t_start = start_cluster(c, ST)
        wait_or_stop(c, S, "the jail runs on star", lambda: any(a for t, a, _ in w.host[ST]), 120, every=0.5)
        first = min(t for t, a, _ in w.host[ST] if a)
        row.update(move_id=r["move_id"], stop=out.split()[0], ran_before_the_start=ran, runs_on_langrishe_meanwhile=on_l, shown=waiting,
                   activations=[(t["status"], (t.get("error") or {}).get("code") if isinstance(t.get("error"), dict) else t.get("error")) for t in acts],
                   activation_logs=logs, runs_s_after_start=round(first - t_start, 1), jail_down_s=round(first - max(t for t, a, _ in w.host[L] if a), 1))
        arrived2(c, S, "jail", J, gid, L, ST, True, row)
        time.sleep(2)
        w.check()
        w.alive()
        c.expect(len(entries_check(c, w, gid)) == 1, "one owner entry")
    row["well_s"] = well(c, S)
    row["waited"] = not ran and any(x[0] == "cluster_state_unknown" for x in logs)
    S.setdefault("N3", []).append(row)
    save(S)
    c.log("N3 row: " + json.dumps(row, indent=1))
    if not ran:
        c.expect(not on_l, "it ran nowhere while it waited")
        c.log(f"star activated and started it by itself {row['runs_s_after_start']} s after the start; within 30 s: {row['runs_s_after_start'] <= 30}")
    return row["waited"]


def run6(c, S, case):
    if case == "rec":
        tools(c)
        return
    if case == "unrec":
        for h in IP:
            p = subprocess.run(["scp", "-q", f"aba@{IP[h]}:{TMP}/rec.jsonl", os.path.join(LAB, f"rec-{h}.jsonl")])
            c.expect(p.returncode == 0, f"{h}: the recorder's file fetched")
            c.sh(h, f"sudo kill $(sudo cat {TMP}/rec.pid); sleep 1; ps -ax -o pid,command | grep '[l]ease-rec' ; ls {TMP}; sudo rm -rf {TMP}; ls -d /tmp/skep* 2>/dev/null || echo clean", check=False)
        return
    if case in ("L0a", "L0b", "L1", "L2", "L3"):
        ids = begin(c, S)
        if case == "L0a":
            well(c, S)
            held_all(c, S)
            S["L0"], S["cpu0"] = time.time(), cpu(c)
        elif case == "L0b":
            l0b(c, S)
        elif case == "L1":
            for n in range(3):
                l1(c, S, n)
        elif case == "L2":
            if the_leader(c, S) == L:
                stop_cluster(c, S, L)
                time.sleep(5)
                start_cluster(c, L)
                well(c, S)
                c.expect(the_leader(c, S) != L, "langrishe does not lead")
            cut(c, S, L, "L2")
        else:
            for _ in range(2):
                if the_leader(c, S) == SM:
                    stop_cluster(c, S, SM)
                    time.sleep(5)
                    start_cluster(c, SM)
                    well(c, S)
            ld = the_leader(c, S)
            c.expect(ld in (L, ST), f"{ld} leads: langrishe or star")
            row = cut(c, S, ld, "L3")
            first = min(row[x]["first_grant_t"] for x in IP if x != ld)
            c.expect(len(row["leader_during"]) == 1, f"a new leader during the cut: {row['leader_during']}")
            old = row[ld]["last_end_t"]
            c.log(f"the last moment a lease of the old leader was held on {ld}: {utc(old)}; the new leader's first grant was asked for at {utc(first)}; "
                  f"on the others the leases from before the cut would have ended {[row[x]['ends_of_leases_from_before_the_cut'] for x in IP if x != ld]}")
            c.expect(old - first <= LEN, f"no lease of the old leader ends later than 35 s after the new leader's first grant ({old - first:.1f} s)")
        return
    ids = begin(c, S)
    if case == "C":
        pre(c, S)
        S["interval"], S["created"], S["files"] = {}, {}, {}
        _, b = c.api(L, "GET", "/storage/templates", want=200, quiet=True)
        tpl = [t["id"] for t in b["items"] if t["name"] == "lab-tpl"][0]
        f = os.path.join(LAB, "ls-j1.json")
        json.dump({"name": J, "template_id": tpl, "limits": {"disk_quota": "3G"}}, open(f, "w"))
        c.ctl(L, "jail", "create", "-f", f, "--node", NAME[L], "--wait", "--json")
        g = json.loads(c.ctl(L, "jail", "show", J, "--json")[1])
        g = g.get("container") or g
        c.expect(UUID.match(g["id"]) is not None and not g.get("nics"), f"{J} created: {g['id']}, no NIC")
        S["ids"][J], S["created"][J] = g["id"], g["created_at"]
        save(S)
        c.ctl(L, "jail", "start", J, "--wait")
        write(c, S, g["id"], L, "f1", 200)
        first_copy(c, S, "jail", J, g["id"], L, ST)
        ready(c, S, ids, L)
        return
    gid = S["ids"][J]
    if case == "M":
        for frm, to in ((L, ST), (ST, L)):
            ready(c, S, ids, frm)
            _, r = lab2.moved(c, S, "M", "jail", J, frm, to, True)
            c.log(f"M {frm} -> {to}: downtime {r['downtime_s']} s, steps {r['steps']}, next copy {r.get('next_copy')}")
    elif case == "N1":
        ready(c, S, ids, L)
        with Watch(c, "jail", gid) as w:
            import uuid
            t = json.loads(c.sh(ST, f"sudo {TMP}/agentsock GET /tasks/2703a480-1140-4e7b-bfb8-9355dd2cffc5").split(None, 1)[1])
            t = t.get("task") or t
            S["N1a"] = {"api": refused(t), "log": why(c, ST, t)}
            c.expect(t["status"] == "failed" and S["N1a"]["log"][0] == "activation_refused" and NOT_PENDING in S["N1a"]["log"][1], f"the first request was refused; the API says {S['N1a']['api'][0]}, the agent's log {S['N1a']['log']}")
            req = {"kind": "container", "guest_id": gid}
            no_trace(c, S, gid, ST)
            copy_by_run(c, S, "jail", J, gid, L, S["N1a"])
            snaps = c.sh(ST, f"zfs list -H -t snapshot -s creation -o name {POOL[ST]}/skep/replica/{gid}").split()
            req.update(move_id=str(uuid.uuid4()), base=snaps[-1].split("@")[1])
            stop_cluster(c, S, ST)
            time.sleep(2)
            t, secs = agent_task(c, ST, "/moves/activate", req)  # a Stop other than "two copies" starts the services again
            if t["status"] != "failed":
                raise Stop("two copies: the activation was accepted: " + json.dumps(tline(t)))
            code, msg = why(c, ST, t)
            start_cluster(c, ST)
            S["N1b"] = {"api": refused(t), "log": (code, msg), "s": secs, "well_s": well(c, S)}
            c.expect(code == "cluster_state_unknown" and 9 <= secs <= 14, f"the API says {S['N1b']['api'][0]}, the agent's log {code}, after {secs} s: {msg}")
            no_trace(c, S, gid, ST)
            copy_by_run(c, S, "jail", J, gid, L, S["N1b"])
            w.check()
            w.alive()
            c.expect(not entries_check(c, w, gid), "no owner entry")
            c.expect(all(a for _, a, _ in w.host[L]), "the jail ran on langrishe in every sample")
        save(S)
    elif case == "N2":
        ready(c, S, ids, L)
        write(c, S, gid, L, "f2", 300)
        rec_ = {"case": "N2 cancel"}
        with Watch(c, "jail", gid) as w:
            r = start_move(c, S, "jail", J, ST, L)
            v = wait_step(c, "jail", gid, "copying", 120)
            c.expect(v is not None, "step copying seen")
            t, secs = agent_task(c, L, "/moves/leave-cancel", {"kind": "container", "guest_id": gid, "move_id": r["move_id"]})
            _, after = mview(c, "jail", gid)
            code, msg = why(c, L, t)
            rec_["cancel"] = {"api": refused(t), "log": (code, msg), "s": secs, "step_after": after.get("step")}
            c.expect(t["status"] == "failed" and code == "move_refused" and MOVE_OPEN in msg, f"the cancel was refused: the API says {refused(t)[0]}, the agent's log {code}: {msg}; the step after it {after.get('step')}")
            v = wait_ended(c, S, "jail", gid, r["move_id"])
            c.expect(v["last_move"]["result"] == "completed", "the move completed")
            arrived2(c, S, "jail", J, gid, L, ST, True, rec_)
            time.sleep(2)
            w.check()
            w.alive()
            c.expect(len(entries_check(c, w, gid)) == 1, "one owner entry")
        S.setdefault("N2", []).append(rec_)
        save(S)
        back(c, S, ids)
        write(c, S, gid, L, "f3", 300)
        abort_at(c, S, ids, "copying")
        copy_by_run(c, S, "jail", J, gid, L, {})
        abort_at(c, S, ids, "stopping")
    elif case == "N3":
        for n in range(len(S.get("N3", [])) + 1, 4):
            relogin(c, S)
            if n3(c, S, ids, n):
                break
        back(c, S, ids)
        c.expect(any(r["waited"] for r in S["N3"]), "one of the tries waited")
    elif case == "Z":
        own = where_is(c, gid)
        c.ctl(own, "jail", "replication", "off", J, "--json")
        c.ctl(own, "jail", "stop", J, "--wait")
        c.ctl(own, "jail", "delete", J, "--wait")
        wait_or_stop(c, S, f"{J} gone from every list", lambda: all(item(c, h, "jail", gid) is None for h in IP) and not any(owners(c, gid).values()), 180)
        time.sleep(5)
        for h in IP:
            if [r for r in replicas(c, h) if r["guest_id"] == gid]:
                c.ctl(h, "replica", "discard", gid, "--node", NAME[h], "--guest-id", gid, "--json")
                wait_or_stop(c, S, f"{h}: its replica is gone", lambda: not [r for r in replicas(c, h) if r["guest_id"] == gid], 120)
        for h in IP:
            o = c.sh(h, f"zfs list -H -t all -o name -r {POOL[h]}/skep | grep -E 'skep-repl|/replica/.|{gid}' || echo none")
            c.expect(o.strip() == "none", f"{h}: nothing of the jail is left")
    elif case == "end":
        held_all_status = {}
        well(c, S)
        for h in IP:
            o = re.sub(r" +", " ", c.sh(h, s_end(h), check=False))
            c.expect(S["head"] in o, f"{h}: on {S['head']}")
            c.expect("voters: 3" in o and "tunable: 0" in o and "no guest, replica, copy or scratch dataset" in o and "holds: \n" in o + "\n", f"{h}: voters, tunable, no dataset, no hold")
            c.expect(f"conf {lab.CONF_SHA[h]} pre {lab.CONF_SHA[h]}" in o, f"{h}: agent.json and .pre-9a3c as at job 0")
            c.expect("audit verify exits agent=0 api=0 cluster=0" in o and "root-owned: 0" in o and "no copies under /tmp" in o, f"{h}: audit ok, nothing root-owned, no /tmp copy")
            held_all_status[h] = c.sh(h, "sudo skep-cluster status | grep '^Lease'").strip()
            c.expect("held," in held_all_status[h] and "not held" not in held_all_status[h], f"{h}: {held_all_status[h]}")
            for p in ("/replicas", "/ha/set-aside", "/containers", "/vms", "/backups", "/cluster/guests"):
                _, b = c.api(h, "GET", p, quiet=True)
                c.expect(isinstance(b, dict) and not b.get("items"), f"{h} {p}: empty")
            _, b = c.api(h, "GET", "/storage/templates", quiet=True)
            c.log(f"{h} templates: {[t.get('name') for t in b.get('items', [])]}")
            c.log(h + ": " + c.sh(h, "sudo ls -A /var/skep-backup; ps -ax -o pid,command | grep -E 'lease-rec|agentsock|9c1a|jls -j skep|pfctl' | grep -v grep || echo no-driver", check=False))
            if h != SM:
                i = pf(c, "info", h)
                c.expect("Status: Disabled" in i and "block" not in i, f"{h}: pf disabled, anchor empty")
        c.sh(SM, "sudo pfctl -s info 2>&1 | head -1; kldstat | grep -c pf.ko", check=False)
    else:
        raise Stop("no such case")


if __name__ == "__main__":
    case = sys.argv[1]
    if case == "check":
        lab.check_scripts()
        lab4.main4()
        sys.exit(0)
    c = Case("lab-" + case)
    S = load()
    for k in ("files", "ids"):
        S.setdefault(k, {})
    try:
        run6(c, S, case)
        save(S)
        c.log(f"=== case {case}: as expected ===")
    except Exception as e:
        import traceback
        c.log(traceback.format_exc())
        c.log(f"=== case {case}: STOPPED: {type(e).__name__}: {e} ===")
        save(S)
        if "two copies" not in str(e) and case != "end":
            for h in IP:
                for s in ("cluster", "agent", "api"):
                    c.sh(h, f"sudo service skep_{s} status || sudo timeout -f 120 service skep_{s} start", check=False)
        if case in ("C", "M", "N1", "N2", "N3", "Z") or "two copies" in str(e):
            stop_dump(c, S)
        sys.exit(2)
