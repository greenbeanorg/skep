# main-c6032aa

Written by the build of main c6032aa (step 8f-2 merged, before step 8g-1)
with `golden_gen_test.go.txt`, copied into that tree's
`internal/cluster/clusterstate/` as `golden_gen_test.go` and run with
`GOLDEN_OUT=<dir> go test -run TestWriteGoldenSession ./internal/cluster/clusterstate/`:

- `log.jsonl`: a short session: `cluster.init`, an admission
  (`pending.create`), a join (`member.join`, `member.promoted`), a user
  (`user.create`), a guest (`guest.reserve`, `guest.add`), maintenance on
  and off (`member.maintenance`), an API key (`member.api_key`);
- `state.json`: main's snapshot after applying them;
- `audit-00000001.jsonl`: the cluster audit main wrote while applying them.

Step 8g-1's test `TestMainSessionAppliesAsBefore` (V4) applies the log with
this build and compares the state and the audit records, and builds the
same session with this build's constructors (each entry passing
`Machine.MayWrite` at level 1) and compares the log bytes.
