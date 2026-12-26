package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// smokePATH and smokeRoot are the lines of scripts/ci-freebsd-smoke.sh the
// tests replace, so that it finds the fakes and nothing else.
const (
	smokeScript = "scripts/ci-freebsd-smoke.sh"
	smokePATH   = "\nPATH=/sbin:/bin:/usr/sbin:/usr/bin\n"
	smokeRoot   = "\nroot=\"\"\n"
)

func smokeText(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot(t), smokeScript))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// smokeHost is a fake FreeBSD CI machine: every command the script could
// run is a fake that logs its call, and nothing else is on its PATH.
type smokeHost struct {
	uname, uid, guest string
	account           bool     // the skep account exists
	exists            []string // paths that exist
	env               []string
}

func goodSmokeHost() smokeHost {
	return smokeHost{uname: "FreeBSD", uid: "0", guest: "kvm", env: []string{"GITHUB_ACTIONS=true"}}
}

// questions are the only commands the script may run before it decides.
var questions = []string{"uname", "id", "sysctl", "pw"}

// run runs a copy of the script on the fake machine and returns its exit
// status, its output, and the calls it made.
func (h smokeHost) run(t *testing.T) (code int, out string, calls []string) {
	t.Helper()
	text := smokeText(t)
	for _, line := range []string{smokePATH, smokeRoot} {
		if strings.Count(text, line) != 1 {
			t.Fatalf("%s does not have the line %q exactly once", smokeScript, line)
		}
	}
	bin, root := t.TempDir(), t.TempDir()
	log := filepath.Join(bin, "calls.log")
	fake := func(name, body string) {
		script := "#!/bin/sh\necho \"" + name + " $*\" >> '" + log + "'\n" + body + "\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Whatever else the script calls outside the shell: logged, and failed.
	for _, c := range regexp.MustCompile(`[a-z][a-z0-9-]+`).FindAllString(text, -1) {
		switch c {
		case "sh", "calls":
		default:
			fake(c, "exit 1")
		}
	}
	fake("uname", "echo "+h.uname)
	fake("id", "echo "+h.uid)
	fake("sysctl", "[ -n '"+h.guest+"' ] || exit 1\necho '"+h.guest+"'")
	fake("pw", map[bool]string{true: "exit 0", false: "exit 67"}[h.account])
	// The first two commands after the refusals.
	fake("dirname", "echo '"+bin+"/x'")
	fake("mktemp", "echo '"+bin+"'")
	for _, p := range h.exists {
		if err := os.MkdirAll(filepath.Join(root, p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	text = strings.Replace(text, smokePATH, "\nPATH='"+bin+"'\n", 1)
	text = strings.Replace(text, smokeRoot, "\nroot='"+root+"'\n", 1)
	script := filepath.Join(t.TempDir(), "smoke.sh")
	if err := os.WriteFile(script, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh", script)
	// Never nil, which would hand on this process's environment: on GitHub
	// that has GITHUB_ACTIONS=true.
	cmd.Env = append([]string{}, h.env...)
	b, err := cmd.CombinedOutput()
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatal(err)
		}
		code = ee.ExitCode()
	}
	if raw, err := os.ReadFile(log); err == nil {
		calls = strings.Split(strings.TrimSpace(string(raw)), "\n")
	}
	return code, string(b), calls
}

// TestSmokeRefusals: on anything but CI's fresh FreeBSD virtual machine
// the script refuses, and has run nothing but its questions.
func TestSmokeRefusals(t *testing.T) {
	cases := map[string]struct {
		change func(*smokeHost)
		says   string
	}{
		"not GitHub Actions":       {func(h *smokeHost) { h.env = nil }, "GITHUB_ACTIONS is not true"},
		"GITHUB_ACTIONS is false":  {func(h *smokeHost) { h.env = []string{"GITHUB_ACTIONS=false"} }, "GITHUB_ACTIONS is not true"},
		"only CI is set":           {func(h *smokeHost) { h.env = []string{"CI=true"} }, "GITHUB_ACTIONS is not true"},
		"Linux":                    {func(h *smokeHost) { h.uname = "Linux" }, "not FreeBSD"},
		"not root":                 {func(h *smokeHost) { h.uid = "1001" }, "not root"},
		"a physical host":          {func(h *smokeHost) { h.guest = "none" }, `kern.vm_guest is "none"`},
		"vm_guest cannot be read":  {func(h *smokeHost) { h.guest = "" }, `kern.vm_guest is ""`},
		"Skep's configuration":     {func(h *smokeHost) { h.exists = []string{"usr/local/etc/skep"} }, "/usr/local/etc/skep exists"},
		"Skep's data":              {func(h *smokeHost) { h.exists = []string{"var/db/skep"} }, "/var/db/skep exists"},
		"the skep account":         {func(h *smokeHost) { h.account = true }, "the skep account exists"},
		"everything wrong at once": {func(h *smokeHost) { *h = smokeHost{uname: "Linux", uid: "1", guest: "none", account: true} }, "GITHUB_ACTIONS"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h := goodSmokeHost()
			c.change(&h)
			code, out, calls := h.run(t)
			if code != 3 || !strings.Contains(out, "refused, nothing was changed") || !strings.Contains(out, c.says) {
				t.Fatalf("exit %d, output %q; want exit 3 and %q", code, out, c.says)
			}
			if strings.Contains(out, "== ") {
				t.Fatalf("a step began: %s", out)
			}
			for _, call := range calls {
				if cmd, _, _ := strings.Cut(call, " "); cmd != "" && !slices.Contains(questions, cmd) {
					t.Errorf("ran %q before or after the refusal", call)
				}
			}
		})
	}
}

// TestSmokeFailureNamesItsStep: on a machine that passes the refusals the
// first step begins; its first command fails here, which ends the script
// with that status, the step's name, and the state of the services.
func TestSmokeFailureNamesItsStep(t *testing.T) {
	h := goodSmokeHost()
	h.env = append(h.env, "SOME_VALUE=never-print-the-environment")
	code, out, calls := h.run(t)
	if code != 1 || !strings.Contains(out, "== step: 1 the machine\n") || !strings.Contains(out, "== FAILED in step: 1 the machine\n") {
		t.Fatalf("exit %d, output %q", code, out)
	}
	if strings.Contains(out, "never-print-the-environment") {
		t.Fatal("the environment was printed")
	}
	if !slices.Contains(calls, "freebsd-version -ku") || slices.Contains(calls, "zpool list") {
		t.Fatalf("calls %q: want the failed command and none after it", calls)
	}
	for _, s := range []string{"skep_agent", "skep_cluster", "skep_api"} {
		if !slices.Contains(calls, "service "+s+" status") {
			t.Errorf("no status of %s", s)
		}
	}
}

// smokeFunctions returns the named functions of the script, to be run on
// recorded output.
func smokeFunctions(t *testing.T, names ...string) string {
	t.Helper()
	text := smokeText(t)
	var out strings.Builder
	for _, n := range names {
		_, rest, ok := strings.Cut(text, "\n"+n+"() {\n")
		body, _, end := strings.Cut(rest, "\n}\n")
		if !ok || !end {
			t.Fatalf("%s has no function %s", smokeScript, n)
		}
		out.WriteString(n + "() {\n" + body + "\n}\n")
	}
	return out.String()
}

func runShell(t *testing.T, script, stdin string, args ...string) string {
	t.Helper()
	cmd := exec.Command("sh", append([]string{"-euc", script, "sh"}, args...)...)
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return string(out)
}

// TestSmokeHealthCauses: only the missing netgraph modules are accepted
// as a cause for a degraded health.
func TestSmokeHealthCauses(t *testing.T) {
	const (
		head    = "HTTP/1.0 200 OK\r\nContent-Type: application/json\r\n\r\n"
		modules = `"port_filters":{"status":"degraded","critical":false,"error":"the netgraph modules netgraph, ng_ether are not loaded, so a guest port cannot get its anti-spoofing filter"}`
		db      = `"database":{"status":"ok","critical":true}`
	)
	script := smokeFunctions(t, "health_problems", "accepted_cause") +
		`health_problems | while read -r p; do if accepted_cause "$p"; then echo "yes ${p%%:*}"; else echo "no ${p%%:*}"; fi; done`
	for name, c := range map[string]struct{ checks, want string }{
		"all ok":            {db + `,"port_filters":{"status":"ok","critical":false}`, ""},
		"modules":           {db + "," + modules, "yes port_filters\n"},
		"another check":     {modules + `,"storage_capacity":{"status":"degraded","critical":false,"error":"pool zroot is 91% full"},` + db, "yes port_filters\nno storage_capacity\n"},
		"database":          {`"database":{"status":"unavailable","critical":true,"error":"database is not reachable"}`, "no database\n"},
		"filter unreadable": {`"port_filters":{"status":"degraded","critical":false,"error":"the guest ports could not be listed"},` + db, "no port_filters\n"},
	} {
		for form, doc := range map[string]string{
			"compact":  `{"status":"degraded","version":"x","uptime_seconds":3,"checks":{` + c.checks + `}}`,
			"indented": strings.NewReplacer(`{`, "{\n  ", `":`, `": `, `},`, "},\n").Replace(`{"status":"degraded","checks":{` + c.checks + `}}`),
		} {
			if got := runShell(t, script, head+doc+"\n"); got != c.want {
				t.Errorf("%s, %s: got %q, want %q", name, form, got, c.want)
			}
		}
	}
}

// TestSmokeJudgesTests: a failed test, a test with no result, and a skip
// that is not on the script's list are all faults.
func TestSmokeJudgesTests(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	if err := os.WriteFile(log, []byte(`=== RUN   TestGood
--- PASS: TestGood (0.00s)
=== RUN   TestGoodToo
    --- PASS: TestGoodToo/sub (0.00s)
--- PASS: TestGoodToo (0.00s)
--- PASS: TestHalf (0.00s)
    --- SKIP: TestHalf/sub (0.00s)
--- FAIL: TestBad (0.00s)
--- SKIP: TestIntegrationBuild (0.00s)
--- SKIP: TestQuiet (0.00s)
FAIL
`), 0o644); err != nil {
		t.Fatal(err)
	}
	script := smokeFunctions(t, "may_skip", "judge_tests") +
		`passed=0 failed=0 skipped=0 bad=""; judge_tests "$@" >/dev/null; echo "$passed $failed $skipped$bad"`
	for _, c := range []struct{ names, want string }{
		{"TestGood TestGoodToo TestIntegrationBuild", "2 0 1\n"},
		{"TestBad", "0 1 0 TestBad(failed)\n"},
		{"TestQuiet", "0 0 1 TestQuiet(skipped, and not on the list)\n"},
		{"TestHalf", "1 0 0 TestHalf(a subtest was skipped)\n"},
		{"TestGo", "0 1 0 TestGo(no result)\n"},
	} {
		if got := runShell(t, script, "", append([]string{log}, strings.Fields(c.names)...)...); got != c.want {
			t.Errorf("%s: got %q, want %q", c.names, got, c.want)
		}
	}
}

// TestFreeBSDOnlyTestsAreFound: "make freebsd-tests" and the script find
// the FreeBSD-only tests by the line "//go:build freebsd"; a file that is
// FreeBSD-only by its name alone would be missed.
func TestFreeBSDOnlyTestsAreFound(t *testing.T) {
	n := 0
	for _, dir := range []string{"cmd", "internal", "pkg", "scripts", "tests"} {
		err := filepath.WalkDir(filepath.Join(repoRoot(t), dir), func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, "_freebsd_test.go") {
				return err
			}
			n++
			b, err := os.ReadFile(path)
			if err == nil && !strings.Contains("\n"+string(b), "\n//go:build freebsd\n") {
				t.Errorf("%s has no line \"//go:build freebsd\": CI's FreeBSD job would not run it", path)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if n == 0 {
		t.Fatal("no *_freebsd_test.go file was found")
	}
}
