#!/bin/sh
# Runs the lab checks of the web interface (cluster.lab.ts, node.lab.ts,
# backup.lab.ts, fixes.lab.ts)
# from merrick against the three-node lab cluster; see README.md. Not part of
# `make web-e2e`, local CI or GitHub CI.
#
# Each node's skep-api is trusted by its key pin only: the pin is read with
# `skep-api tls fingerprint` on the host over ssh, and the certificate the
# node serves is used only if it carries that key (scripts/e2e-trust.mjs).
#
#   SKEP_LAB_OUT            where the notes, screenshots and log go
#                           (default ~/skep-test-logs/<UTC time>-web-lab)
#   SKEP_LAB_PASSWORD_FILE  the cluster administrator's password file, read
#                           by the test itself (default
#                           ~/skep-lab-creds/smith-admin)
# Extra arguments go to playwright test.
set -eu

cd "$(dirname "$0")/../.."
out="${SKEP_LAB_OUT:-${HOME}/skep-test-logs/$(date -u +%Y%m%dT%H%M%SZ)-web-lab}"
pwfile="${SKEP_LAB_PASSWORD_FILE:-${HOME}/skep-lab-creds/smith-admin}"
if [ ! -r "${pwfile}" ]; then
	echo "web-lab: the password file ${pwfile} cannot be read" >&2
	exit 1
fi
mkdir -p "${out}"
: >"${out}/certs.pem"
pins="{"
sep=""
for pair in smith=10.79.20.81 langrishe=10.79.20.82 star=10.79.20.83; do
	host="${pair%%=*}"
	ip="${pair#*=}"
	pin="$(ssh -o BatchMode=yes -o ConnectTimeout=10 "aba@${ip}" sudo skep-api tls fingerprint |
		awk '$1 == "public" && $2 == "key:" { print $3 }')"
	node scripts/e2e-trust.mjs fetch "${ip}:8443" "${pin}" "${out}/${host}.pem"
	cat "${out}/${host}.pem" >>"${out}/certs.pem"
	echo "web-lab: ${host} (${ip}) trusted by its key ${pin}"
	pins="${pins}${sep}\"${host}\":\"${pin}\""
	sep=","
done
pins="${pins}}"
echo "${pins}" >"${out}/pins.json"

cd web
# The exit status of playwright, not of tee.
{
	SKEP_LAB_OUT="${out}" SKEP_LAB_PASSWORD_FILE="${pwfile}" SKEP_LAB_PINS="${pins}" NODE_EXTRA_CA_CERTS="${out}/certs.pem" \
		npx playwright test -c lab/playwright.lab.config.ts "$@"
	echo $? >"${out}/exit"
} 2>&1 | tee "${out}/run.log"
status="$(cat "${out}/exit")"
echo "web-lab: output in ${out}"
exit "${status}"
