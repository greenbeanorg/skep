package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cluster_socket is optional, absolute, and not in the sample.
func TestClusterSocket(t *testing.T) {
	load := func(s string) (Config, error) {
		p := filepath.Join(t.TempDir(), "agent.json")
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		return Load(LoadOptions{Path: p, LookupEnv: func(string) (string, bool) { return "", false }})
	}
	if cfg, err := load(`{}`); err != nil || cfg.ClusterSocketPath() != DefaultClusterSocket {
		t.Errorf("without the key: %s %v", cfg.ClusterSocketPath(), err)
	}
	if cfg, err := load(`{"cluster_socket": "/var/run/other/c.sock"}`); err != nil || cfg.ClusterSocketPath() != "/var/run/other/c.sock" {
		t.Errorf("with it: %s %v", cfg.ClusterSocketPath(), err)
	}
	for _, bad := range []string{"run/c.sock", "/" + strings.Repeat("a", MaxSocketPath)} {
		if _, err := load(`{"cluster_socket": "` + bad + `"}`); err == nil || !strings.Contains(err.Error(), "cluster_socket") {
			t.Errorf("%.20s: %v", bad, err)
		}
	}
	sample, err := os.ReadFile("../../packaging/etc/agent.json.sample")
	if err != nil || strings.Contains(string(sample), "cluster_socket") {
		t.Errorf("the sample names cluster_socket (%v)", err)
	}
}
