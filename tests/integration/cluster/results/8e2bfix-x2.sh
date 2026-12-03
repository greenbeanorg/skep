#!/bin/bash
# 8e-2b fix run, lab case X2 (run on merrick from the repo root): an
# unfinished node.key.next on langrishe. Needs LAB8E2A_STATE with sessions
# of admin on smith, langrishe and star. Prints pins, no key and no password.
set -u
L=10.79.20.82; R=tests/integration/cluster/results
API="python3 $R/8e2b-api.py"; LAB="bash $R/8e2bfix-labB.sh"
N=/var/db/skep/api/nodekey
on() { ssh -n -o BatchMode=yes -o ConnectTimeout=10 aba@$L "$@"; }
t() { date -u +%H:%M:%S.%3N; }
pins() { for h in smith langrishe star; do $API cluster $h admin | grep 'member langrishe'; done; }
echo "### $(t) X2 before"; $LAB roles
on "date -u +%T; sudo skep-api nodekey status"
pins
echo "### $(t) create the empty file as skep"
on "sudo su -m skep -c 'umask 077; : > $N/node.key.next'; echo exit=\$?; sudo stat -f '%Su:%Sg %Sp %z bytes mtime %m' $N/node.key.next; date -u +'%T epoch %s'"
m=$(on "sudo stat -f %m $N/node.key.next")
echo "### $(t) step 1"
on "echo age \$(( \$(date +%s) - $m )) s"
$LAB sc $L key rotate --api -wait 20s
on "echo age \$(( \$(date +%s) - $m )) s; sudo stat -f '%z bytes mtime %m' $N/node.key.next"
pins
echo "### $(t) step 2"
$API fwdhealth langrishe admin
$API req langrishe admin GET '/containers?node=star'
on "echo age \$(( \$(date +%s) - $m )) s"
for i in $(seq 1 90); do a=$(on "echo \$(( \$(date +%s) - $m ))"); [ "$a" -gt 62 ] && break; sleep 1; done
echo "### $(t) step 3 (age $a s)"; $LAB roles
$LAB sc $L key rotate --api
on "sudo skep-api nodekey status; sudo ls -la $N"
pins
$API audit langrishe admin nodekey.rotate; $API audit langrishe admin nodekey.switched
$API req langrishe admin GET '/containers?node=star'
$API req star admin GET '/containers?node=langrishe.greenbean.org'
$API fwdhealth langrishe admin
$LAB wait3
for h in smith langrishe star; do $API fwdhealth $h admin; done
$LAB clusteraudit $L member.api_key | tail -1
echo "### $(t) X2 end"
