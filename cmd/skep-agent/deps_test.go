package main

import (
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// The root agent reads its node's lease and the cluster's state over
// skep-cluster's socket (ADR 0014 amendment 12, D9) and links nothing of
// Raft, the store, the service or a listener for it: of internal/cluster
// only the messages, the state machine's types, the lease's clock and the
// client.
func TestAgentLinksNoRaft(t *testing.T) {
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Fatal("no go command to list the dependencies with")
	}
	allowed := regexp.MustCompile(`^github\.com/greenbeanorg/skep/internal/cluster/(clusterstate|haapi|lease|rootapi)$`)
	for _, goos := range []string{runtime.GOOS, "freebsd"} {
		c := exec.Command(gobin, "list", "-deps", ".")
		c.Env = append(os.Environ(), "GOOS="+goos, "GOARCH=amd64")
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("go list -deps (GOOS=%s): %v\n%s", goos, err, out)
		}
		for _, dep := range strings.Fields(string(out)) {
			if strings.HasPrefix(dep, "github.com/hashicorp/") || (strings.Contains(dep, "/internal/cluster/") && !allowed.MatchString(dep)) {
				t.Errorf("skep-agent (GOOS=%s) links %s", goos, dep)
			}
		}
	}
}
