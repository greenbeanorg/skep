# main-4dcaeed

Written by the build of main 4dcaeed (step 8f-1) with
`golden_gen_test.go.txt`, copied into that tree's
`internal/cluster/clusterstate/` and run with
`GOLDEN_OUT=<dir> go test -run TestWriteGoldenLog ./internal/cluster/clusterstate/`:

- `log.jsonl`: main-c60571a's 18 entries and a `member.api_key`, so that the
  snapshot is format 7;
- `state.json`: main's snapshot after applying them;
- `audit-00000001.jsonl`: the cluster audit main wrote while applying them.

Step 8f-2's test `TestMainLogWithAnAPIKeyAppliesAsBefore` applies the log
with this build and compares (D25).
