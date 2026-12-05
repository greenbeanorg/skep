#!/bin/bash
# 8g P9b: sample N: every 5 s for N samples, the Raft line of skep-cluster status on smith, langrishe
# and star, and the packet counter of smith's first skep8gp anchor rule (each read bounded by 4 s).
n=${1:-19}; t0=$(date +%s)
for i in $(seq 0 $((n-1))); do
  tgt=$((t0 + i*5)); while [ $(date +%s) -lt $tgt ]; do sleep 0.2; done
  ts=$(date -u +%H:%M:%SZ); d=$(mktemp -d)
  for x in 10.79.20.81 10.79.20.82 10.79.20.83; do
    ( timeout 4 ssh -o BatchMode=yes -o ConnectTimeout=3 aba@$x "sudo /usr/local/sbin/skep-cluster status 2>&1 | sed -n 's/^Raft: *//p'" > $d/$x 2>&1 ) &
  done
  ( timeout 4 ssh -o BatchMode=yes -o ConnectTimeout=3 aba@10.79.20.81 "sudo pfctl -a skep8gp -vs rules 2>/dev/null | grep -o 'Packets: *[0-9]*' | head -1" > $d/pf 2>&1 ) &
  wait
  echo "$ts +$((i*5))s | smith $(cat $d/10.79.20.81) | langrishe $(cat $d/10.79.20.82) | star $(cat $d/10.79.20.83) | rule $(cat $d/pf)"
  rm -rf $d
done
