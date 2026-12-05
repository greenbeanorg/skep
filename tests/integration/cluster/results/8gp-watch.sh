#!/bin/bash
# 8g partition lab: watch SECS: every second, the Raft line of skep-cluster status on smith,
# langrishe and star (or the addresses in HOSTS) (each read bounded by a 4 s ssh timeout), printed when it changes, with the
# UTC time and the seconds since the watch began. Bounded by SECS.
secs=${1:-30}; t0=$(date +%s); declare -A last
while [ $(( $(date +%s) - t0 )) -lt $secs ]; do
	for x in ${HOSTS:-10.79.20.81 10.79.20.82 10.79.20.83}; do
		r=$(timeout 4 ssh -o BatchMode=yes -o ConnectTimeout=3 aba@$x "sudo /usr/local/sbin/skep-cluster status 2>&1 | grep -E '^(Raft|Health)' | sed 's/  */ /g' | tr '\n' ' '" 2>&1)
		[ "${last[$x]:-}" != "$r" ] && { echo "$(date -u +%H:%M:%SZ) +$(( $(date +%s) - t0 ))s $x: $r"; last[$x]=$r; }
	done
	sleep 1
done
