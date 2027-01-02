"""guard.py GID: the safety condition for the whole check, beside the cases' own
watchers: reads the hosts and the three nodes' lists until guard.stop exists,
two hours at most. A violation is written to guard.VIOLATION."""
import sys
gid = sys.argv.pop(); kind = sys.argv.pop()
import lab7
from lab7 import *
c = Case("lab-guard-" + kind)
for f in ("guard.stop", f"guard-{kind}.VIOLATION", f"guard-{kind}.beat"):
    if os.path.exists(os.path.join(LAB, f)):
        os.remove(os.path.join(LAB, f))
with Watch(c, kind, gid) as w:
    end = time.time() + 14400
    while time.time() < end and not os.path.exists(os.path.join(LAB, "guard.stop")):
        if w.bad:
            open(os.path.join(LAB, f"guard-{kind}.VIOLATION"), "w").write(str(w.bad))
            break
        open(os.path.join(LAB, f"guard-{kind}.beat"), "w").write(json.dumps({"t": time.time(), "host_gaps": w.gaps(), "api_gaps": w.api_gaps()}))
        time.sleep(1)
    print("guard ended; bad:", w.bad, "host gaps", w.gaps(), "api gaps", w.api_gaps(), {h: len(v) for h, v in w.host.items()})
