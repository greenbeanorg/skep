#!/bin/sh
# Builds the Skep package on FreeBSD 15.1, installs it, runs the tests that
# exist only on FreeBSD, starts the three services on a throwaway single
# host, checks that they answer, and removes the package again.
#
# CI only (.github/workflows/ci.yml, job "freebsd"): it installs packages,
# edits rc.conf and starts services, so it refuses to run anywhere but in a
# virtual machine of a GitHub Actions run that has never had Skep on it.
# The runner has already run "make stage" and "make freebsd-tests".
#
# It writes the package and its SHA-256 to dist/ci-smoke/.
#
# What it does not show: no VM or jail is started, there is one node and no
# cluster of several, no upgrade, and no bhyve. The lab stays the
# validation of runtime behaviour (docs/installation/packaging.md).
set -eu

# A fixed PATH and the real root. (The test replaces these two lines, and
# nothing else, to find its fakes.)
PATH=/sbin:/bin:/usr/sbin:/usr/bin
root=""
export PATH

refuse() {
	echo "ci-freebsd-smoke: refused, nothing was changed: $*" >&2
	exit 3
}

# Every refusal comes before the first change.
[ "${GITHUB_ACTIONS:-}" = "true" ] || refuse "GITHUB_ACTIONS is not true: this script is for CI's throwaway machine only"
[ "$(uname -s)" = "FreeBSD" ] || refuse "this is not FreeBSD"
[ "$(id -u)" = "0" ] || refuse "not root"
guest="$(sysctl -n kern.vm_guest 2>/dev/null)" || guest=""
case "${guest}" in
"" | none) refuse "kern.vm_guest is \"${guest}\": not a virtual machine" ;;
esac
for d in /usr/local/etc/skep /var/db/skep; do
	if [ -e "${root}${d}" ] || [ -L "${root}${d}" ]; then
		refuse "${d} exists: this host has, or had, Skep"
	fi
done
if pw usershow skep >/dev/null 2>&1; then
	refuse "the skep account exists: this host has, or had, Skep"
fi

current="before the first step"
failure=""

step() {
	current="$*"
	echo "== step: $*"
}

fail() {
	failure="$*"
	exit 1
}

services="skep_agent skep_cluster skep_api"

# On a failure: the step, the services, and the end of each Skep log. The
# output of the command that failed is above. Never the environment.
at_exit() {
	status=$?
	trap - EXIT
	[ "${status}" -ne 0 ] || exit 0
	set +e
	echo "== FAILED in step: ${current}"
	[ -z "${failure}" ] || echo "${failure}"
	for s in ${services}; do
		echo "-- service ${s} status"
		service "${s}" status 2>&1
	done
	for t in skep-agent skep-cluster skep-api; do
		echo "-- the last 60 lines of ${t} (daemon.log, messages)"
		grep -h -F " ${t}[" "${root}/var/log/messages" "${root}/var/log/daemon.log" 2>/dev/null | tail -n 60
	done
	exit "${status}"
}
trap at_exit EXIT

cd "$(dirname "$0")/.."
top="$(pwd)"
out="${top}/dist/ci-smoke"
work="$(mktemp -d /tmp/skep-smoke.XXXXXX)"

# ---------------------------------------------------------------------------
step "1 the machine"

freebsd-version -ku
uname -a
pkg -v
sysctl kern.vm_guest
zpool list
ifconfig -a

# ---------------------------------------------------------------------------
step "2 pkg create from the staged tree"

# check_sums DIR: every file of SHA256SUMS.stage under DIR has its sum.
check_sums() {
	_n=0
	while read -r _sum _path; do
		_got="$(sha256 -q "$1${_path}")"
		[ "${_got}" = "${_sum}" ] || fail "$1${_path} has SHA-256 ${_got}, SHA256SUMS.stage says ${_sum}"
		_n=$((_n + 1))
	done <dist/pkg/SHA256SUMS.stage
	[ "${_n}" -gt 0 ] || fail "SHA256SUMS.stage is empty"
	echo "${_n} files match SHA256SUMS.stage"
}
check_sums dist/pkg/stage

version="$(sed -nE 's/^[[:space:]]*"version": "([0-9][^"]*)",$/\1/p' dist/pkg/+MANIFEST | head -n 1)"
[ -n "${version}" ] || fail "no version in dist/pkg/+MANIFEST"
rm -rf "${out}"
mkdir -p "${out}"
(cd dist/pkg && pkg create -M +MANIFEST -p plist -r stage -o "${out}")
file="${out}/skep-${version}.pkg"
[ -f "${file}" ] || fail "pkg create did not make skep-${version}.pkg: $(ls "${out}")"
pkg info -F "${file}"
got="$(pkg query -F "${file}" '%n %v %q')"
[ "${got}" = "skep ${version} FreeBSD:15:amd64" ] ||
	fail "the package says \"${got}\", want \"skep ${version} FreeBSD:15:amd64\""
(cd "${out}" && echo "$(sha256 -q "skep-${version}.pkg")  skep-${version}.pkg" >"skep-${version}.pkg.sha256")
cat "${file}.sha256"

# ---------------------------------------------------------------------------
step "3 the tests that exist only on FreeBSD"

# may_skip NAME: the tests that may skip themselves here, each with its
# reason. Any other skipped test fails this step, so that a test cannot
# stop running without anybody noticing.
may_skip() {
	case "$1" in
	# Needs SKEP_GUARD_TEMPLATE, a finished jail template in a pool.
	TestNativeDevGuardRefusesLeakyRuleset) return 0 ;;
	# Need SKEP_IT_TEMPLATE_POOL and SKEP_IT_TEMPLATE_ROOT, and build a
	# whole jail template from downloads.
	TestIntegrationBuild | TestIntegrationRefusal) return 0 ;;
	esac
	return 1
}

# judge_tests LOG NAME...: counts the results in the -test.v output LOG
# into passed, failed and skipped, and what is wrong into bad: a failed
# test, a test without a result, and a skipped test (a subtest too) that
# may not skip.
judge_tests() {
	_log="$1"
	shift
	for _t in "$@"; do
		if grep -q "^--- PASS: ${_t} " "${_log}"; then
			passed=$((passed + 1))
			if grep -q "^ .*--- SKIP: ${_t}/" "${_log}"; then
				bad="${bad} ${_t}(a subtest was skipped)"
			fi
		elif grep -q "^--- SKIP: ${_t} " "${_log}"; then
			skipped=$((skipped + 1))
			echo "skipped: ${_t}"
			may_skip "${_t}" || bad="${bad} ${_t}(skipped, and not on the list)"
		elif grep -q "^--- FAIL: ${_t} " "${_log}"; then
			failed=$((failed + 1))
			bad="${bad} ${_t}(failed)"
		else
			failed=$((failed + 1))
			bad="${bad} ${_t}(no result)"
		fi
	done
}

passed=0
failed=0
skipped=0
bad=""
grep -rlx --include='*_test.go' '//go:build freebsd' cmd internal pkg scripts tests | sort >"${work}/files"
sed 's,/[^/]*$,,' "${work}/files" | sort -u >"${work}/packages"
[ -s "${work}/packages" ] || fail "no test file with //go:build freebsd was found"
# needs_ufs NAME: tests whose temporary directory must be on UFS. This
# machine's /tmp is ZFS with compression, where the zeros of a
# preallocated disk file take no space: a known limit of directory pools
# (ADR 0010, step 4, "Preallocation and its limits"), and that is what
# TestDirPoolNative measures.
needs_ufs() {
	[ "$1" = "TestDirPoolNative" ]
}
mkdir "${work}/ufs"
mdmfs -s 128m md "${work}/ufs"

# run_tests DIR TMPDIR NAME...: runs these tests of the package DIR.
run_tests() {
	_dir="$1"
	_tmp="$2"
	shift 2
	_bin="${top}/bin/freebsd-amd64-test/native/$(echo "${_dir}" | tr / _).test"
	[ -x "${_bin}" ] || fail "${_bin} is missing: the runner did not compile the tests of ${_dir}"
	echo "-- ${_dir} (temporary files on $(df -T "${_tmp}" | awk 'NR == 2 { print $2 }')): $*"
	_status=0
	(cd "${_dir}" && TMPDIR="${_tmp}" "${_bin}" -test.v -test.count=1 -test.timeout=10m \
		-test.run "^($(echo "$*" | tr ' ' '|'))\$") >"${work}/tests.log" 2>&1 </dev/null || _status=$?
	cat "${work}/tests.log"
	_before="${failed}"
	judge_tests "${work}/tests.log" "$@"
	if [ "${_status}" -ne 0 ] && [ "${failed}" = "${_before}" ]; then
		bad="${bad} ${_dir}(the test program ended with status ${_status})"
	fi
}

while read -r dir; do
	names="$(grep "^${dir}/[^/]*\$" "${work}/files" | xargs sed -nE 's/^func (Test[A-Za-z0-9_]*)\(.*/\1/p')"
	[ -n "${names}" ] || fail "no test in the FreeBSD-only files of ${dir}"
	plain=""
	ufs=""
	for t in ${names}; do
		if needs_ufs "${t}"; then ufs="${ufs} ${t}"; else plain="${plain} ${t}"; fi
	done
	[ -z "${plain}" ] || run_tests "${dir}" /tmp ${plain}
	[ -z "${ufs}" ] || run_tests "${dir}" "${work}/ufs" ${ufs}
done <"${work}/packages"
umount "${work}/ufs"
echo "FreeBSD-only tests: ${passed} passed, ${failed} failed, ${skipped} skipped"
[ -z "${bad}" ] || fail "FreeBSD-only tests:${bad}"

# ---------------------------------------------------------------------------
step "4 pkg install"

# The one download: the catalogue and the dependency. Only this is tried
# again. The install below then uses what was fetched (-U: no new
# catalogue), so a failure there is the package's own.
try=1
until pkg fetch -y -d edk2-bhyve; do
	[ "${try}" -lt 3 ] || fail "download failed: edk2-bhyve, the package's one dependency, three times (not Skep's fault)"
	try=$((try + 1))
	sleep 20
done

rcconf="$(sha256 -q /etc/rc.conf)"
pkg install -y -U "${file}"

for a in skep:409 skep-cluster:410; do
	name="${a%:*}"
	ids="$(id -u "${name}"):$(pw groupshow "${name}" | cut -d: -f3)"
	[ "${ids}" = "${a#*:}:${a#*:}" ] || fail "the ${name} account has UID:GID ${ids}, want ${a#*:}:${a#*:}"
	echo "account ${name}: UID and GID ${a#*:}"
done
n=0
while read -r meta path; do
	want="$(echo "${meta}" | tr -d '@()')"
	got="$(stat -f '%Su,%Sg,%Mp%03Lp' "/usr/local/${path}")"
	[ "${got}" = "${want}" ] || fail "/usr/local/${path} is ${got}, the plist says ${want}"
	n=$((n + 1))
done <dist/pkg/plist
[ "${n}" -gt 0 ] || fail "the plist is empty"
echo "${n} files have the owner and mode of the plist"
check_sums ""
pkg info -e edk2-bhyve || fail "edk2-bhyve, the package's dependency, is not installed"
[ "$(sha256 -q /etc/rc.conf)" = "${rcconf}" ] || fail "the install changed /etc/rc.conf"
echo "/etc/rc.conf is unchanged: ${rcconf}"

# no_skep_process: no Skep program, and no supervisor of one, runs.
no_skep_process() {
	if pgrep -fl '/usr/local/s?bin/skep'; then
		fail "a Skep process runs $1"
	fi
	echo "no Skep process runs $1"
}
no_skep_process "after the install"

# The runner built what GITHUB_SHA names (for a pull request, its merge
# commit); each program carries the short form.
for p in "sbin/skep-agent -version" "sbin/skep-api -version" "sbin/skep-cluster version" "bin/skepctl version" "sbin/skep-setup version"; do
	said="$(/usr/local/${p})"
	echo "${said}"
	commit="$(echo "${said}" | sed -nE 's/^[a-z-]+ [^ ]+ \((commit )?([0-9a-f]{7,40}),.*/\2/p')"
	[ -n "${commit}" ] || fail "${p} names no commit"
	case "${GITHUB_SHA:-}" in
	"${commit}"*) ;;
	*) fail "${p} carries commit ${commit}, this run is for ${GITHUB_SHA:-}" ;;
	esac
	built="$(echo "${said}" | awk '{ print $2 }' | tr - .)"
	[ "${built}" = "${version}" ] || fail "${p} is version ${built}, the package is ${version}"
done

# ---------------------------------------------------------------------------
step "5 skep-setup check and plan"

setup=/usr/local/sbin/skep-setup
mgmt="$(route -n get -inet default | sed -nE 's/^ *interface: *//p')"
[ -n "${mgmt}" ] || fail "no default route: no management interface to name"
pool="$(zpool list -H -o name,health | awk '$2 == "ONLINE" { print $1; exit }')"
[ -n "${pool}" ] || fail "no ONLINE pool"
if sysrc -n "ifconfig_${mgmt}" >/dev/null 2>&1; then
	echo "rc.conf has a line for ${mgmt}: $(sysrc -n "ifconfig_${mgmt}")"
else
	echo "the image has no ifconfig_${mgmt} line, which skep-setup requires: adding ifconfig_${mgmt}=\"DHCP\""
	sysrc "ifconfig_${mgmt}=DHCP"
fi
echo "answers: -mgmt ${mgmt} -pool ${pool} -no-racct -start"

# expect STATUS COMMAND...: the command ends with exactly that status.
expect() {
	_want="$1"
	shift
	_got=0
	"$@" </dev/null || _got=$?
	[ "${_got}" = "${_want}" ] || fail "\"$*\" ended with status ${_got}, want ${_want}"
	echo "exit ${_got}, as documented: $*"
}
# 1: there is work for apply. 0: a plan without a refusal.
expect 1 "${setup}" check -mgmt "${mgmt}" -pool "${pool}" -no-racct -start
expect 0 "${setup}" plan -mgmt "${mgmt}" -pool "${pool}" -no-racct -start
no_skep_process "after check and plan"

# ---------------------------------------------------------------------------
step "6 skep-setup apply"

expect 0 "${setup}" apply -mgmt "${mgmt}" -pool "${pool}" -no-racct -start -yes

# ---------------------------------------------------------------------------
step "7 the services answer"

listen="$(sed -nE 's/.*"listen_address": "([^"]+)".*/\1/p' /usr/local/etc/skep/api.json)"
[ -n "${listen}" ] || fail "no listen_address in api.json"

# health_problems: reads the agent's health document and prints every
# check that is not ok, one per line: NAME: STATUS: the rest of the check.
health_problems() {
	tr -d '\r\n' | tr '}' '\n' |
		sed -nE 's/.*"([a-z_]+)"[[:space:]]*:[[:space:]]*\{[[:space:]]*"status"[[:space:]]*:[[:space:]]*"(degraded|unavailable)"(.*)/\1: \2: \3/p'
}

# accepted_cause LINE: the causes for a degraded health this host is
# expected to have. Only one: skep-setup loads no kernel module, so until
# a reboot the port filters (ADR 0011) have no netgraph. A host without
# virtualization is not degraded by it.
accepted_cause() {
	case "$1" in
	"port_filters: degraded: "*"the netgraph modules "*" are not loaded"*) return 0 ;;
	esac
	return 1
}

# get PATH: over HTTPS, trusting exactly the certificate skep-api made.
# fetch(1) fails for any answer that is not a success (503 included).
get() {
	fetch -q -T 10 --ca-cert=/var/db/skep/api/tls/cert.pem -o - "https://${listen}$1"
}

# ready: everything step 7 asks for; why says what is missing.
ready() {
	for _s in ${services}; do
		service "${_s}" status >"${work}/out" 2>&1 || {
			why="${_s} does not run: $(cat "${work}/out")"
			return 1
		}
	done
	/usr/local/sbin/skep-cluster status >"${work}/cluster" 2>&1 || {
		why="skep-cluster status failed: $(cat "${work}/cluster")"
		return 1
	}
	for _l in '^Members \(1\):$' '^Raft: +Leader,' '^Health: +ok$'; do
		grep -qiE "${_l}" "${work}/cluster" || {
			why="skep-cluster status has no line ${_l}: $(cat "${work}/cluster")"
			return 1
		}
	done
	# The agent says on its socket, to root, what is wrong; the public
	# answer without a login is one word.
	printf 'GET /internal/v1/health HTTP/1.0\r\nHost: agent\r\nSkep-Actor-Id: ci-smoke\r\nSkep-Actor-Name: ci-smoke\r\n\r\n' |
		nc -U -w 10 /var/run/skep/agent.sock >"${work}/agent" 2>&1 || true
	grep -q '"database"' "${work}/agent" || {
		why="the agent gave no health document: $(cat "${work}/agent")"
		return 1
	}
	health_problems <"${work}/agent" >"${work}/problems"
	want=ok
	while read -r _p; do
		want=degraded
		accepted_cause "${_p}" || {
			why="the agent's health has a cause that is not expected here: ${_p}"
			return 1
		}
	done <"${work}/problems"
	get /api/v1/health >"${work}/health" 2>"${work}/err" || {
		why="GET /api/v1/health failed: $(cat "${work}/err")"
		return 1
	}
	grep -qE "\"status\" *: *\"${want}\"" "${work}/health" || {
		why="GET /api/v1/health says $(cat "${work}/health"), want ${want} (the agent's own checks)"
		return 1
	}
	get / >"${work}/index" 2>"${work}/err" || {
		why="GET / failed: $(cat "${work}/err")"
		return 1
	}
	if grep -q 'skep-webui-placeholder' "${work}/index" || ! grep -q 'src="/theme.js"' "${work}/index"; then
		why="GET / does not serve the built web interface: $(head -c 2000 "${work}/index")"
		return 1
	fi
}

why=""
deadline=$(($(date +%s) + 60))
until ready; do
	[ "$(date +%s)" -lt "${deadline}" ] || fail "not ready after 60 s: ${why}"
	sleep 2
done
for s in ${services}; do service "${s}" status; done
cat "${work}/cluster"
echo "the agent's checks that are not ok (accepted):"
cat "${work}/problems"
echo "GET https://${listen}/api/v1/health: 200 $(cat "${work}/health")"
echo "GET https://${listen}/: the built web interface"

# ---------------------------------------------------------------------------
step "8 skep-setup apply again changes nothing"

# state: what apply writes, and its journals.
state() {
	sha256 -r /etc/rc.conf /boot/loader.conf /usr/local/etc/skep/*.json
	find /var/db/skep/setup | sort
	pgrep -f '/usr/local/s?bin/skep' | sort
}
state >"${work}/before"
status=0
"${setup}" apply -mgmt "${mgmt}" -pool "${pool}" -no-racct -start -yes >"${work}/again" 2>&1 </dev/null || status=$?
cat "${work}/again"
[ "${status}" -eq 0 ] || fail "the second apply ended with status ${status}, want 0"
grep -q '^nothing to do: ' "${work}/again" || fail "the second apply did not say that there is nothing to do"
state >"${work}/after"
diff "${work}/before" "${work}/after" || fail "the second apply changed something"
echo "files, journals and processes are the same"

# ---------------------------------------------------------------------------
step "9 skep-setup remove, pkg delete"

expect 0 "${setup}" remove -yes
no_skep_process "after skep-setup remove"
pkg delete -y skep
while read -r meta path; do
	[ ! -e "/usr/local/${path}" ] || fail "/usr/local/${path} is still there after pkg delete"
done <dist/pkg/plist
[ -d /var/db/skep/agent ] && [ -d /var/db/skep/api ] && [ -d /var/db/skep/cluster ] ||
	fail "pkg delete took data from /var/db/skep"
for a in skep skep-cluster; do
	pw usershow "${a}" >/dev/null || fail "the ${a} account is gone"
done
no_skep_process "after pkg delete"
echo "the programs are gone; /var/db/skep and the accounts are kept"

rm -rf "${work}"
echo "passed. This does not show: a VM or a jail starting, a cluster of several nodes, an upgrade, or bhyve; the lab validates those."
