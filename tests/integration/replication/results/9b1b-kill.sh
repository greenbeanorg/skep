#!/bin/sh
# 9b1b-kill.sh: kill -9 of the running skep-agent or skep-api process (the
# child, never its supervisor) of THIS host, once, as soon as a step of a
# guest's move shows here. Run as root on the host.
# usage: 9b1b-kill.sh agent|api GUEST-ID POINT SECONDS [SIGNAL]
# SIGNAL is 9; 0 is the rehearsal: everything but the kill.
# POINT is what is waited for on this host:
#   started     "move: started" in skep-api's log                (marking)
#   leave       the task guest.leave is accepted                 (marking)
#   copy        the first guest.replicate of the move            (copying)
#   stop        container.stop or vm.stop is accepted            (stopping)
#   lastcopy    the first guest.replicate after that stop        (last_copy)
#   owner       guest.owner, applied, in the cluster's audit log
#   convert     guest.to_replica is accepted                     (converting)
#   receive     a zfs receive into the guest's replica runs
#   activate    guest.activate is accepted                       (activating)
#   start       container.start or vm.start is accepted          (starting)
set -u
svc=$1; gid=$2; point=$3; max=$4; sig=${5:-9}
case $sig in 0|9) ;; *) echo "signal 0 or 9"; exit 2 ;; esac
case $svc in agent|api) ;; *) echo "agent or api"; exit 2 ;; esac
run=/var/run/skep
pid=$(cat $run/$svc.pid) || exit 2
sup=$(cat $run/$svc-supervisor.pid) || exit 2
[ "$pid" != "$sup" ] || { echo "the PID is the supervisor's"; exit 2; }
ps -o ppid= -o comm= -p "$pid" | awk -v s="$sup" -v n="skep-$svc" '$1 == s && $2 == n { f = 1 } END { exit !f }' ||
	{ echo "PID $pid is not the supervisor's skep-$svc"; exit 2; }
fire() {
	kill "-$sig" "$pid"; r=$?
	w=KILLED; [ "$sig" = 9 ] || w=REHEARSED
	echo "$w $svc $pid exit $r at $(date -u +%s.%N) $(date -u +%H:%M:%S.%N | cut -c1-12) point $point"
	[ -z "${1:-}" ] || echo "TRIGGER $1"
}
echo "ARMED $svc $pid point $point"
if [ "$point" = receive ]; then
	end=$(( $(date +%s) + max ))
	while [ "$(date +%s)" -lt "$end" ]; do
		p=$(pgrep -f "^zfs receive .*replica/$gid|^/sbin/zfs receive .*replica/$gid" | head -1)
		if [ -n "$p" ]; then fire "zfs receive $p"; exit 0; fi
		sleep 0.02
	done
	echo "NO TRIGGER"; exit 3
fi
if [ "$point" = owner ]; then
	f=$(ls -t /var/db/skep/cluster/audit/audit-*.jsonl | head -1)
else
	f=/var/log/daemon.log
fi
timeout "$max" tail -n 0 -F "$f" | {
	stopped=no
	while IFS= read -r l; do
		hit=no
		case $l in *"$gid"*) ;; *) continue ;; esac
		case $point in
		started) case $l in *'"move: started"'*) hit=yes ;; esac ;;
		leave) case $l in *'"task accepted"'*'"guest.leave"'*) hit=yes ;; esac ;;
		copy) case $l in *'"task accepted"'*'"guest.replicate"'*) hit=yes ;; esac ;;
		stop) case $l in *'"task accepted"'*'"container.stop"'* | *'"task accepted"'*'"vm.stop"'*) hit=yes ;; esac ;;
		lastcopy)
			case $l in
			*'"task accepted"'*'"container.stop"'* | *'"task accepted"'*'"vm.stop"'*) stopped=yes ;;
			*'"task accepted"'*'"guest.replicate"'*) [ $stopped = yes ] && hit=yes ;;
			esac ;;
		owner) case $l in *'"entry_type":"guest.owner"'*'"applied"'*) hit=yes ;; esac ;;
		convert) case $l in *'"task accepted"'*'"guest.to_replica"'*) hit=yes ;; esac ;;
		activate) case $l in *'"task accepted"'*'"guest.activate"'*) hit=yes ;; esac ;;
		start) case $l in *'"task accepted"'*'"container.start"'* | *'"task accepted"'*'"vm.start"'*) hit=yes ;; esac ;;
		*) echo "unknown point $point"; exit 2 ;;
		esac
		if [ $hit = yes ]; then
			case $point in copy | lastcopy | stop) sleep 0.4 ;; esac
			fire "$(printf '%s' "$l" | cut -c1-400)"
			exit 0
		fi
	done
	echo "NO TRIGGER"
	exit 3
}
