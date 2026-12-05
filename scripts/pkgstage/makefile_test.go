package main

import (
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

// gnuMake returns a GNU make, or skips the test outside Linux when there
// is none (FreeBSD's make is bmake; GNU make is gmake there).
func gnuMake(t *testing.T) string {
	t.Helper()
	for _, name := range []string{"make", "gmake"} {
		path, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		out, err := exec.Command(path, "--version").Output()
		if err == nil && strings.HasPrefix(string(out), "GNU Make") {
			return path
		}
	}
	if runtime.GOOS == "linux" {
		t.Fatal("no GNU make on PATH")
	}
	t.Skip("no GNU make on PATH")
	return ""
}

// makeVars evaluates VERSION and PKG_VERSION with the repository's own
// Makefile, so the test follows its default and its rule rather than a copy.
func makeVars(t *testing.T, args ...string) (version, pkgVersion string) {
	t.Helper()
	argv := append([]string{"-s", "--no-print-directory", "-C", "../..",
		"--eval", "skep-print-versions: ; @printf '%s\\n%s\\n' '$(VERSION)' '$(PKG_VERSION)'"}, args...)
	argv = append(argv, "skep-print-versions")
	out, err := exec.Command(gnuMake(t), argv...).CombinedOutput()
	if err != nil {
		t.Fatalf("make %v: %v\n%s", args, err, out)
	}
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("make %v printed %q, want two lines", args, out)
	}
	return lines[0], lines[1]
}

// TestMakefilePackageVersion: the Makefile's default VERSION, put through
// its PKG_VERSION rule, is a version pkgstage accepts, and the rule only
// turns hyphens into dots (pkg's version syntax has no hyphen).
func TestMakefilePackageVersion(t *testing.T) {
	v, pv := makeVars(t)
	if v == "" {
		t.Fatal("the Makefile has no default VERSION")
	}
	if !versionRE.MatchString(pv) {
		t.Errorf("the default VERSION %q gives the package version %q, which pkgstage refuses", v, pv)
	}
	if want := strings.ReplaceAll(v, "-", "."); pv != want {
		t.Errorf("PKG_VERSION = %q for VERSION %q, want %q", pv, v, want)
	}

	for _, c := range []struct{ arg, version, pkg string }{
		{"VERSION=0.3.0", "0.3.0", "0.3.0"},
		{"VERSION=0.3.0-rc.1", "0.3.0-rc.1", "0.3.0.rc.1"},
	} {
		v, pv := makeVars(t, c.arg)
		if v != c.version || pv != c.pkg {
			t.Errorf("make %s: VERSION %q PKG_VERSION %q, want %q %q", c.arg, v, pv, c.version, c.pkg)
		}
		if !versionRE.MatchString(pv) {
			t.Errorf("make %s: pkgstage refuses %q", c.arg, pv)
		}
	}

	// PKG_VERSION can be overridden like VERSION.
	if _, pv := makeVars(t, "PKG_VERSION=9.9.9"); pv != "9.9.9" {
		t.Errorf("make PKG_VERSION=9.9.9: PKG_VERSION %q", pv)
	}
}
