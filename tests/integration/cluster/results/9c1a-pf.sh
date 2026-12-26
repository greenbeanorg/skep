#!/bin/bash
# Step 9c-1a (from 9b1b-pf.sh): block TCP whose source or destination port is 8444 between ONE VM
# (langrishe or star) and the other two of 10.79.20.81-83, in the anchor skep9c. Before any rule is loaded a
# detached timer (daemon -f, survives the ssh session) disables pf and flushes the anchor and the
# main ruleset after 600 s. The main ruleset holds exactly one line, the reference to the anchor,
# never a default block. Nothing is written to rc.conf, loader.conf or pf.conf; port 22 and 8443 are
# never matched. unblock flushes the rules, disables pf, and stops the timer's sh and its sleep.
# arm does all of that but leaves pf disabled: the rules are loaded, the timer runs, and
# "pfctl -e" alone (fire) makes them count.
# check loads pf.ko if needed and only parses the rules (pfctl -n): no rule, no timer, pf stays disabled.
# Usage: 9c1a-pf.sh info HOST | check HOST | block HOST | arm HOST | fire HOST | unblock HOST
set -u
on() { ssh -o BatchMode=yes -o ConnectTimeout=10 aba@$1 "$2"; }
A=skep9c
act=${1:-}; x=${2:-}
case "$x" in 10.79.20.82|10.79.20.83) ;; *) echo "pf only on langrishe (.82) or star (.83)"; exit 2;; esac
case $act in
info)
	on $x "kldstat | grep -w pf || echo 'pf module not loaded'; sudo pfctl -s info 2>&1 | head -1; echo 'main rules:'; sudo pfctl -s rules 2>&1; echo 'anchor $A:'; sudo pfctl -a $A -s rules 2>&1; echo 'timer:'; sudo cat /var/run/$A-pf.pid 2>&1; echo 'timer sleeps (pid ppid):'; ps -ax -o pid,ppid,args | awk '\$3==\"sleep\" && \$4==\"600\"'" ;;
block|arm|check)
	[ $# = 2 ] || { echo "$act HOST"; exit 2; }
	p=8444
	peers=$(for a in 10.79.20.81 10.79.20.82 10.79.20.83; do [ "$a" != "$x" ] && printf '%s ' "$a"; done)
	if [ "$act" = arm ]; then on="echo armed, pf disabled"; else on="sudo pfctl -e"; fi
	for a in $peers; do case "$a" in 10.79.20.8[1-3]) [ "$a" != "$x" ] || { echo "peer is the host"; exit 2; } ;; *) echo "peer $a is not a lab address"; exit 2;; esac; done
	pl=$(echo $peers | sed 's/ /, /g')
	rules="block drop quick proto tcp from $x to { $pl } port $p
block drop quick proto tcp from $x port $p to { $pl }
block drop quick proto tcp from { $pl } to $x port $p
block drop quick proto tcp from { $pl } port $p to $x"
	echo "rules for $x:"; echo "$rules"
	on $x "kldstat -q -m pf || sudo kldload pf; [ -z \"\$(sudo pfctl -s rules 2>/dev/null)\" ] || { echo 'pf already has a ruleset: stop'; exit 3; }; sudo pfctl -s info | head -1 | grep -q Disabled || { echo 'pf enabled: stop'; exit 3; }"
	[ $? = 0 ] || exit 3
	printf '%s\n' "$rules" | on $x "cat > /tmp/$A.rules && sudo pfctl -n -a $A -f /tmp/$A.rules && echo 'anchor \"$A\"' | sudo pfctl -n -f - && echo syntax-ok" || exit 4
	if [ "$act" = check ]; then on $x "rm -f /tmp/$A.rules; sudo pfctl -s info | head -1; echo 'main:'; sudo pfctl -s rules; echo 'anchor:'; sudo pfctl -a $A -s rules"; exit 0; fi
	# The timer first: it survives the ssh session (daemon -f detaches).
	on $x "sudo daemon -f -p /var/run/$A-pf.pid sh -c 'sleep 600; pfctl -d; pfctl -a $A -F rules; pfctl -F rules'; sleep 1; t=\$(sudo cat /var/run/$A-pf.pid); echo \"timer sh pid \$t, sleep pid \$(pgrep -P \$t sleep), started \$(date -u +%H:%M:%SZ)\"" || exit 5
	on $x "echo 'anchor \"$A\"' | sudo pfctl -f - && sudo pfctl -a $A -f /tmp/$A.rules && $on 2>&1; echo \"rules loaded at \$(date -u +%H:%M:%S.%NZ | cut -c1-12)Z\"; rm -f /tmp/$A.rules; sudo pfctl -s info | head -1; echo 'main:'; sudo pfctl -s rules; echo 'anchor:'; sudo pfctl -a $A -s rules" ;;
fire)
	on $x "sudo pfctl -e 2>&1; echo \"enabled at \$(date -u +%H:%M:%SZ)\"; sudo pfctl -s info | head -1" ;;
unblock)
	on $x "sudo pfctl -a $A -F rules 2>&1 | grep -v ALTQ; sudo pfctl -F rules 2>&1 | grep -v ALTQ; sudo pfctl -d 2>&1; echo \"rules removed at \$(date -u +%H:%M:%SZ)\"
		if t=\$(sudo cat /var/run/$A-pf.pid 2>/dev/null); then s=\$(pgrep -P \$t sleep); sudo kill \$t; [ -n \"\$s\" ] && sudo kill \$s; sudo rm -f /var/run/$A-pf.pid; echo \"timer sh \$t and sleep \$s stopped\"; else echo 'no timer pid file'; fi
		sleep 1; echo 'timer sleeps left (pid ppid):'; ps -ax -o pid,ppid,args | awk '\$3==\"sleep\" && \$4==\"600\"'; ps -ax -o pid,command | grep '[p]fctl -d; pfctl -a' || echo 'no timer sh left'
		sudo pfctl -s info | head -1; echo 'main:'; sudo pfctl -s rules; echo 'anchor:'; sudo pfctl -a $A -s rules" ;;
*) sed -n 2,15p "$0"; exit 2 ;;
esac
