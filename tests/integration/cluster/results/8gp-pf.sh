#!/bin/bash
# 8g partition lab (from 8e1-pf.sh): block TCP whose source or destination port is PORT (8444 or
# 8445 only) between ONE VM (smith, langrishe or star) and the lab addresses PEERS (default: the
# other lab addresses of 10.79.20.81-84), in the anchor skep8gp. Before any rule is loaded a
# detached timer (daemon -f, survives the ssh session) disables pf and flushes the anchor and the
# main ruleset after 600 s. The main ruleset holds exactly one line, the reference to the anchor,
# never a default block. Nothing is written to rc.conf, loader.conf or pf.conf; port 22 and 8443 are
# never matched. unblock flushes the rules, disables pf, and stops the timer's sh and its sleep.
# P9 adds oneway HOST PEER: one rule only, blocking the SYN packets (flags S/SA) of new TCP
# connections HOST opens to PEER's port 8444, outbound on HOST; nothing else is matched (PEER can
# still open connections to HOST, and established connections are not touched).
# P9b adds cut HOST PEER: the oneway rule without flags, so every packet HOST sends to PEER's port
# 8444 is dropped, on connections already open too (pf was disabled, so they hold no state);
# connections PEER opens to HOST (HOST's port 8444 as the source) are not matched.
# Usage: 8gp-pf.sh info HOST | block HOST PORT [PEER...] | oneway HOST PEER | cut HOST PEER | unblock HOST
set -u
on() { ssh -o BatchMode=yes -o ConnectTimeout=10 aba@$1 "$2"; }
A=skep8gp
act=${1:-}; x=${2:-}
case "$x" in 10.79.20.81|10.79.20.82|10.79.20.83) ;; *) echo "pf only on smith (.81), langrishe (.82) or star (.83)"; exit 2;; esac
case $act in
info)
	on $x "kldstat | grep -w pf || echo 'pf module not loaded'; sudo pfctl -s info 2>&1 | head -1; echo 'main rules:'; sudo pfctl -s rules 2>&1; echo 'anchor $A:'; sudo pfctl -a $A -s rules 2>&1; echo 'timer:'; sudo cat /var/run/$A-pf.pid 2>&1; echo 'timer sleeps (pid ppid):'; ps -ax -o pid,ppid,args | awk '\$3==\"sleep\" && \$4==\"600\"'" ;;
block|oneway|cut)
	if [ "$act" != block ]; then
		peers=${3:-}; [ $# = 3 ] || { echo "$act HOST PEER"; exit 2; }
	else
		p=${3:-}
		case "$p" in 8444|8445) ;; *) echo "port 8444 or 8445 only"; exit 2;; esac
		shift 3
		if [ $# -gt 0 ]; then peers="$*"; else peers=$(for a in 10.79.20.81 10.79.20.82 10.79.20.83 10.79.20.84; do [ "$a" != "$x" ] && printf '%s ' "$a"; done); fi
	fi
	for a in $peers; do case "$a" in 10.79.20.8[1-4]) [ "$a" != "$x" ] || { echo "peer is the host"; exit 2; } ;; *) echo "peer $a is not a lab address"; exit 2;; esac; done
	pl=$(echo $peers | sed 's/ /, /g')
	if [ "$act" = oneway ]; then
		rules="block drop out quick proto tcp from $x to $peers port 8444 flags S/SA"
	elif [ "$act" = cut ]; then
		rules="block drop out quick proto tcp from $x to $peers port 8444"
	else
		rules="block drop quick proto tcp from $x to { $pl } port $p
block drop quick proto tcp from $x port $p to { $pl }
block drop quick proto tcp from { $pl } to $x port $p
block drop quick proto tcp from { $pl } port $p to $x"
	fi
	echo "rules for $x:"; echo "$rules"
	on $x "kldstat -q -m pf || sudo kldload pf; [ -z \"\$(sudo pfctl -s rules 2>/dev/null)\" ] || { echo 'pf already has a ruleset: stop'; exit 3; }; sudo pfctl -s info | head -1 | grep -q Disabled || { echo 'pf enabled: stop'; exit 3; }"
	[ $? = 0 ] || exit 3
	printf '%s\n' "$rules" | on $x "cat > /tmp/$A.rules && sudo pfctl -n -a $A -f /tmp/$A.rules && echo 'anchor \"$A\"' | sudo pfctl -n -f - && echo syntax-ok" || exit 4
	# The timer first: it survives the ssh session (daemon -f detaches).
	on $x "sudo daemon -f -p /var/run/$A-pf.pid sh -c 'sleep 600; pfctl -d; pfctl -a $A -F rules; pfctl -F rules'; sleep 1; t=\$(sudo cat /var/run/$A-pf.pid); echo \"timer sh pid \$t, sleep pid \$(pgrep -P \$t sleep), started \$(date -u +%H:%M:%SZ)\"" || exit 5
	on $x "echo 'anchor \"$A\"' | sudo pfctl -f - && sudo pfctl -a $A -f /tmp/$A.rules && sudo pfctl -e 2>&1; echo \"rules loaded at \$(date -u +%H:%M:%S.%NZ | cut -c1-12)Z\"; rm -f /tmp/$A.rules; sudo pfctl -s info | head -1; echo 'main:'; sudo pfctl -s rules; echo 'anchor:'; sudo pfctl -a $A -s rules" ;;
unblock)
	on $x "sudo pfctl -a $A -F rules 2>&1 | grep -v ALTQ; sudo pfctl -F rules 2>&1 | grep -v ALTQ; sudo pfctl -d 2>&1; echo \"rules removed at \$(date -u +%H:%M:%SZ)\"
		if t=\$(sudo cat /var/run/$A-pf.pid 2>/dev/null); then s=\$(pgrep -P \$t sleep); sudo kill \$t; [ -n \"\$s\" ] && sudo kill \$s; sudo rm -f /var/run/$A-pf.pid; echo \"timer sh \$t and sleep \$s stopped\"; else echo 'no timer pid file'; fi
		sleep 1; echo 'timer sleeps left (pid ppid):'; ps -ax -o pid,ppid,args | awk '\$3==\"sleep\" && \$4==\"600\"'; ps -ax -o pid,command | grep '[p]fctl -d; pfctl -a' || echo 'no timer sh left'
		sudo pfctl -s info | head -1; echo 'main:'; sudo pfctl -s rules; echo 'anchor:'; sudo pfctl -a $A -s rules" ;;
*) sed -n 2,13p "$0"; exit 2 ;;
esac
