#!/bin/bash
# 8e-2b lab: run tests/integration/consoleprobe on merrick. The pin is what
# "sudo skep-api tls fingerprint" prints on the host over ssh.
# Usage: 8e2b-cons.sh HOST USER PWFILE VMID [probe flags...]
set -u
case $1 in smith) ip=10.79.20.81;; langrishe) ip=10.79.20.82;; star) ip=10.79.20.83;; *) exit 2;; esac
pin=$(ssh -n -o BatchMode=yes aba@$ip "sudo skep-api tls fingerprint" | awk '/^public key:/{print $NF}')
user=$2; pw=$3; vm=$4; shift 4
exec timeout 900 "${CONSOLEPROBE:?}" -host $ip:8443 -pin "$pin" -user "$user" -pwfile "$pw" -vm "$vm" "$@"
