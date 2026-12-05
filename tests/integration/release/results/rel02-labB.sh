#!/bin/bash
# 0.2 release check (from 8gp-labB.sh): the work directory is skep-rel02 and the package skep-0.2.0.pkg; nothing else changed.
# 8g partition lab (from 8g2-labB.sh): the work directory is skep-8gp; nothing else changed.
# 8g-2 lab (from 8g1-labB.sh): the work directory is skep-8g2; adds ddir HOST (the data directory's
# files with owner, mode and size, and the sha256 of state/raft.db), epoch HOST (status's Cluster ID,
# Epoch, Raft and Health lines), health HOST (status from the Health line on), audittail HOST [N]
# (the cluster audit's last N records, shortened), svclog HOST [N] (the last N lines of
# skep_cluster's log), scq HOST ARGS (skep-cluster as root, stdin closed, prints the exit code),
# replaced HOST (the replaced.* directories), joinhost HOST MEMBER CLUSTERID (request, pin check, admit, join), sys HOST [N] (syslog lines naming skep-cluster).
# 8g-1 (from 8f2fix-labB.sh): the work directory was skep-8g1; adds fl HOST... (feature-level show),
# flcount (cluster.feature_level records in the four cluster audits), auditlast HOST (the cluster
# audit's last record: index, type, op_id).
# 8f-2 fix round (from 8f2-labB.sh): the work directory is skep-8f2fix; nothing else changed.
# 8f-2 lab (from 8f1-labB.sh; the work directory is skep-8f2; adds maint HOST
# (GET /maintenance on the agent as root), maintaudit HOST (the agent's
# node.maintenance entries), maintcluster HOST (the cluster audit's
# member.maintenance records), maintstatus (every status's members in
# maintenance), jailstart HOST ID (a start straight on the agent socket)).
# 8f-1 lab (from 8e2bfix-labB.sh; the work directory is skep-8f1): smith (S),
# langrishe (L), star (T) and blazanov (B) from merrick over ssh as aba (sudo
# on the VMs). Adds: upgradeonly HOST (skep-setup upgrade without a package
# install), backups HOST (the newest backup directory's files), check HOST
# FILE (backupcheck as root), b3pids HOST (the three services' PIDs), taken
# HOST (the cluster audit's backup.taken records), drainaudit HOST (the
# agent's node.drain entries). upgrade prints the whole output of skep-setup.
set -u
S=10.79.20.81; L=10.79.20.82; T=10.79.20.83; B=10.79.20.84
SC=/usr/local/sbin/skep-cluster
W=skep-rel02
on() { local h=$1; shift; ssh -o BatchMode=yes -o ConnectTimeout=10 aba@$h "$@"; }
h() { echo; echo "=== $(date -u +%H:%M:%SZ) $* ==="; }
name() { case $1 in $S) echo smith;; $L) echo langrishe;; $T) echo star;; $B) echo blazanov;; *) echo "$1";; esac; }
st() { on $1 "sudo $SC status"; }
healthy3() { for x in $S $L $T; do local s; s=$(st $x 2>/dev/null) || return 1
	[ "$(echo "$s" | grep -c 'member, voter')" = 3 ] && echo "$s" | grep -q '^Health: *ok' || return 1; done; }
wait3() { local i=0; while [ $i -lt 300 ]; do healthy3 && { echo "three voters, health ok on all after ${i}s"; return 0; }; sleep 3; i=$((i+3)); done; echo "TIMEOUT: not healthy"; return 1; }
pids() { for x in $S $L $T $B; do echo "$(name $x): $(on $x 'for s in skep-agent skep-cluster skep-api; do printf "%s=%s " $s "$(pgrep -x $s | tr "\n" " ")"; done')"; done; }

case ${1:-} in
deploy)
	for x in ${2:-$S $L $T $B}; do
		h "deploy to $(name $x)"
		on $x "rm -rf $W && mkdir -p $W"
		tar -C dist -cf - pkg | on $x "tar -C $W -xf -"
		scp -q bin/freebsd-amd64-lab/agentsock aba@$x:$W/agentsock && on $x "chmod 755 $W/agentsock"
		scp -q bin/freebsd-amd64-lab/backupcheck aba@$x:$W/backupcheck && on $x "chmod 755 $W/backupcheck"
		on $x "sha256 -q $W/pkg/stage/usr/local/sbin/skep-cluster"
	done ;;
upgrade)
	x=$2
	h "upgrade $(name $x) with skep-setup upgrade alone"
	echo "before: $(on $x 'printf "cluster pid %s, " "$(pgrep -x skep-cluster)"; sudo skep-api admin list --import-state')"
	on $x "cd $W/pkg && rm -rf out && mkdir out && pkg create -M +MANIFEST -p plist -r stage -o out && sudo pkg install -y -f ./out/skep-0.2.0.pkg >/dev/null; echo pkg-exit=\$?"
	on $x "sudo skep-setup upgrade -yes -keep 50; echo upgrade-exit=\$?"
	echo "after: $(on $x 'printf "cluster pid %s, " "$(pgrep -x skep-cluster)"; /usr/local/sbin/skep-cluster version; sudo skep-api admin list --import-state')" ;;
upgradeonly)
	h "skep-setup upgrade on $(name $2) without a package install"
	on $2 "sudo skep-setup upgrade -yes -keep 50; echo upgrade-exit=\$?" ;;
b3pids) on $2 'for s in skep-agent skep-cluster skep-api; do printf "%s=%s " $s "$(pgrep -x $s | tr "\n" " ")"; done; echo' ;;
backups) on $2 'sudo sh -c '"'"'d=$(ls -dt /var/db/skep/backup/*/ | head -1); echo "$d"; ls -laA "$d"'"'"'' ;;
check) on $2 "sudo ./$W/backupcheck $3; echo check-exit=\$?" ;;
taken) on $2 "sudo sh -c 'cat /var/db/skep/cluster/audit/audit-*.jsonl'" | grep '"backup.taken"' | cut -c1-400 ;;
drainaudit) on $2 "sudo skep-agent audit export --unsealed 2>/dev/null" | grep -E 'node\.drain\.' | tail -${3:-6} | cut -c1-420 ;;
wait3) wait3 ;;
until3)	# bounded to 120 s
	for i in $(seq 1 120); do healthy3 && { echo "three voters, health ok on the three $(( $(date +%s%3N) - $2 )) ms after the start command"; exit 0; }; sleep 1; done
	echo "TIMEOUT: not three voters with health ok"; exit 1 ;;
waitv)	# waitv N HOST...: N voters in state member and health ok on each HOST
	n=$2; shift 2; i=0
	while [ $i -lt 300 ]; do ok=1
		for x in "$@"; do s=$(st $x 2>/dev/null) || { ok=0; break; }
			[ "$(echo "$s" | grep -c 'member, voter')" = "$n" ] && echo "$s" | grep -q '^Health: *ok' || { ok=0; break; }; done
		[ $ok = 1 ] && { echo "$n voters, health ok on $* after ${i}s"; exit 0; }
		sleep 3; i=$((i+3)); done
	echo "TIMEOUT: not $n voters with health ok"; exit 1 ;;
roles)
	for x in $S $L $T; do echo "$(name $x) $x $(st $x | sed -n 's/^Raft: *\([a-z]*\).*/\1/p')"; done ;;
st) st "$2" ;;
pids) pids ;;
vid) for x in $S $L $T $B; do echo "$(name $x): vid=$(on $x 'sysctl -n hw.vmm.vmx.cap.virtual_interrupt_delivery')"; done ;;
rootcheck) for x in $S $L $T $B; do echo "$(name $x): root-owned [$(on $x 'sudo find /var/db/skep/cluster -user root | tr "\n" " "')]"; done ;;
audit) on $2 "sudo $SC audit verify; echo exit=\$?" ;;
auditgrep) on $2 "sudo sh -c 'cat /var/db/skep/cluster/audit/audit-*.jsonl' | grep -c -- '$3'; true" ;;
sc) x=$2; shift 2; h "$(name $x): skep-cluster $*"; on $x "sudo $SC $*"; echo "exit=$?" ;;
svc) h "$(name $2): service $3 $4"; on $2 "sudo service $3 $4"; echo "exit=$?" ;;
importstate) for x in $S $L $T; do echo "$(name $x): $(on $x 'sudo skep-api admin list --import-state')"; done ;;
clusterid) st $S | sed -n 's/^Cluster ID: *//p' ;;
sock) x=$2; who=$3; shift 3
	if [ "$who" = root ]; then on $x "sudo ./$W/agentsock $*"; else on $x "sudo -u skep ./$W/agentsock $*"; fi ;;
maint) for x in ${2:-$S $L $T $B}; do echo "$(name $x): $(on $x "sudo ./$W/agentsock -actor lab-8f2 GET /maintenance")"; done ;;
maintaudit) on $2 "sudo skep-agent audit export --unsealed 2>/dev/null" | grep -E 'node\.maintenance\.' | tail -${3:-6} | cut -c1-420; echo "(end)" ;;
maintcluster) for x in ${2:-$S $L $T $B}; do echo "$(name $x):"; on $x "sudo sh -c 'cat /var/db/skep/cluster/audit/audit-*.jsonl'" | grep '"member.maintenance"' | cut -c1-520; done; echo "(end)" ;;
maintstatus) for x in $S $L $T $B; do echo "$(name $x): [$(on $x "sudo $SC status" | grep -B1 'in maintenance' | tr '\n' ' ')]"; done ;;
jailstart) on $2 "sudo ./$W/agentsock -actor lab-8f2 POST /containers/$3/actions '{\"action\":\"start\"}'" ;;
drain) on $2 "sudo ./$W/agentsock -actor lab-8f2 GET /drain" ;;
agentaudit) on $2 "sudo skep-agent audit export --unsealed 2>/dev/null" | grep -c -- "$3"; true ;;
agentreq) on $2 "sudo skep-agent audit export --unsealed 2>/dev/null" | grep -- "$3" | tail -${4:-1} | cut -c1-${5:-700} ;;
clusteraudit) on $2 "sudo sh -c 'cat /var/db/skep/cluster/audit/audit-*.jsonl'" | grep -- "$3" | cut -c1-600 ;;
datasets) on $2 "zfs list -H -o name -t all -r 2>/dev/null" | grep -E '/skep/(jail|vm|templates)' ;;
jls) on $2 "sudo jls name | sort | tr '\n' ' '"; echo ;;
p8445) on $2 "sudo sockstat -46l -p 8445 | tail -n +2"; echo "(end of 8445 sockets on $(name $2))" ;;
nodekey) on $2 "sudo ls -la /var/db/skep/api/nodekey 2>&1" ;;
apikeys) on $2 "sudo sh -c 'cat /var/db/skep/cluster/audit/audit-*.jsonl' | grep -c 'member.api_key'; true" ;;
probe) x=$2; shift 2; on $x "install -m 755 $W/forwardprobe /tmp/forwardprobe-8e2bfix && cd /tmp && sudo -u skep /tmp/forwardprobe-8e2bfix $*; rm -f /tmp/forwardprobe-8e2bfix" ;;
fl) for x in ${2:-$S $L $T $B}; do h "$(name $x): skep-cluster feature-level show"; on $x "sudo $SC feature-level show; echo exit=\$?"; done ;;
flcount) for x in $S $L $T $B; do echo "$(name $x): cluster.feature_level records=$(on $x "sudo sh -c 'cat /var/db/skep/cluster/audit/audit-*.jsonl' | grep -c '\"cluster.feature_level\"'; true")"; done ;;
auditlast) on $2 "sudo sh -c 'cat /var/db/skep/cluster/audit/audit-*.jsonl' | tail -1" | python3 -c 'import json,sys; r=json.loads(sys.stdin.read()); print("last record: seq", r.get("seq"), "index", r.get("index"), r.get("kind"), r.get("entry_type", "-"), r.get("op_id", "-"), r.get("outcome", "-"))' ;;
ddir) on $2 "sudo sh -c 'cd /var/db/skep/cluster && find . -print0 | sort -z | xargs -0 stat -f \"%Su:%Sg %Sp %z %N\"; echo; echo raft.db sha256 \$(sha256 -q state/raft.db)'" ;;
epoch) on $2 "sudo $SC status" | grep -E '^(Cluster ID|Epoch|Raft|Members|Health)|member, |joining|  [a-z_]+: ' ;;
health) on $2 "sudo $SC status" | sed -n '/^Health/,$p' ;;
audittail) on $2 "sudo sh -c 'cat /var/db/skep/cluster/audit/audit-*.jsonl' | tail -${3:-6}" | cut -c1-${4:-600} ;;
svclog) on $2 "sudo grep 'skep-cluster' /var/log/daemon.log | tail -${3:-20}" | cut -c1-${4:-500} ;;
scq) x=$2; shift 2; h "$(name $x): skep-cluster $*"; on $x "sudo $SC $* </dev/null"; echo "exit=$?" ;;
replaced) on $2 "sudo sh -c 'ls -ld /var/db/skep/cluster/replaced.* 2>&1; ls -la /var/db/skep/cluster'" ;;
sys) on $2 "sudo grep skep-cluster /var/log/messages | tail -${3:-5}" ;;
joinhost)	# joinhost HOST MEMBER CLUSTERID: join-request on HOST (address without a port), the pins
	# compared, admit on MEMBER, join -cluster-id on HOST; stops at the first failure
	x=$2; m=$3; cid=$4; tmp=$(mktemp -d)
	on $x "sudo $SC join-request -address $x </dev/null" > $tmp/req 2>&1; rc=$?; h "$(name $x): skep-cluster join-request -address $x"; cat $tmp/req; echo "exit=$rc"
	r=$(grep -o 'skep-join-request:[^ ]*' $tmp/req | head -1); [ $rc = 0 ] && [ -n "$r" ] || { echo "STOP: no request"; rm -rf $tmp; exit 1; }
	p1=$(sed -n 's/^  Node key pin: *//p' $tmp/req); p2=$(st $x | sed -n 's/^Node key pin: *//p'); echo "pin in the request $p1; on the host's own status $p2"
	[ "$p1" = "$p2" ] || { echo "STOP: pins differ"; rm -rf $tmp; exit 1; }
	on $m "sudo $SC admit $r </dev/null" > $tmp/adm 2>&1; rc=$?; h "$(name $m): skep-cluster admit REQUEST"; cat $tmp/adm; echo "exit=$rc"
	a=$(grep -o 'skep-admission:[^ ]*' $tmp/adm | head -1); [ $rc = 0 ] && [ -n "$a" ] || { echo "STOP: no admission"; rm -rf $tmp; exit 1; }
	h "$(name $x): skep-cluster join -cluster-id $cid ADMISSION"; on $x "sudo $SC join -cluster-id $cid $a </dev/null"; rc=$?; echo "exit=$rc"; rm -rf $tmp; exit $rc ;;
*) sed -n '2,30p' "$0"; exit 2 ;;
esac
