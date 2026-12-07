package config

import (
	"strings"
	"testing"
)

// replication.pool (ADR 0014 amendment 2, D17).
func TestReplicationPool(t *testing.T) {
	load := func(body string) (Config, error) {
		return Load(LoadOptions{Path: writeFile(t, body), LookupEnv: noEnv})
	}
	cfg, err := Load(LoadOptions{LookupEnv: noEnv, DefaultPath: noDefault})
	if err != nil || cfg.Replication.Pool != "" {
		t.Fatalf("no pool at all: %q, %v (the agent starts; receives are refused)", cfg.Replication.Pool, err)
	}
	cfg, err = load(`{"storage": {"pools": ["tank", "zroot"]}}`)
	if err != nil || cfg.Replication.Pool != "tank" {
		t.Fatalf("default: %q, %v", cfg.Replication.Pool, err)
	}
	cfg, err = load(`{"storage": {"pools": ["tank", "zroot"]}, "replication": {"pool": "zroot"}}`)
	if err != nil || cfg.Replication.Pool != "zroot" {
		t.Fatalf("named: %q, %v", cfg.Replication.Pool, err)
	}
	for body, want := range map[string]string{
		`{"storage": {"pools": ["tank"]}, "replication": {"pool": "other"}}`:                                                      `replication.pool: "other" is not one of storage.pools`,
		`{"storage": {"pools": ["tank"], "directories": [{"name": "d1", "path": "/var/tmp/d1"}]}, "replication": {"pool": "d1"}}`: `replication.pool: "d1" is a directory pool`,
		`{"replication": {"pool": "tank"}}`:                `replication.pool: "tank" is not one of storage.pools`,
		`{"replication": {"pool": "tank", "extra": true}}`: `unknown field "extra"`,
	} {
		if _, err := load(body); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", body, err, want)
		}
	}
}
