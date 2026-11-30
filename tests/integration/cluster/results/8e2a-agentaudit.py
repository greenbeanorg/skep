#!/usr/bin/env python3
"""8e-2a lab: reads "skep-agent audit export --unsealed" lines on stdin and
prints, for each requested entry from id ARGV[1] on, the action, outcome,
request ID, origin node and whether an envelope is stored."""
import json, sys
lo = int(sys.argv[1])
for line in sys.stdin:
    try:
        e = json.loads(line)
    except ValueError:
        continue
    if not isinstance(e, dict) or e.get("phase") != "requested" or e.get("id", 0) < lo:
        continue
    d = e.get("details") or {}
    print(f"agent audit {e['id']} {e['action']} {e['outcome']} rid={e['request_id']} origin_node={d.get('origin_node')} "
          f"envelope={'yes (' + str(len(d['envelope'])) + ')' if d.get('envelope') else 'NO'} {d.get('error_code', '')}")
