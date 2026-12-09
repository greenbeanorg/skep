package config

import (
	"strings"
	"testing"
)

// backup.directory (step 9a-3a, D2).
func TestBackupDirectory(t *testing.T) {
	load := func(body string) (Config, error) {
		return Load(LoadOptions{Path: writeFile(t, body), LookupEnv: noEnv})
	}
	cfg, err := load(`{}`)
	if err != nil || cfg.Backup.Directory != "" {
		t.Fatalf("unset: %q, %v", cfg.Backup.Directory, err)
	}
	cfg, err = load(`{"backup": {"directory": "/var/skep-backup"}}`)
	if err != nil || cfg.Backup.Directory != "/var/skep-backup" {
		t.Fatalf("set: %q, %v", cfg.Backup.Directory, err)
	}
	for body, want := range map[string]string{
		`{"backup": {"directory": "var/bk"}}`:                                                                      "must be an absolute, clean path",
		`{"backup": {"directory": "/var/bk/"}}`:                                                                    "must be an absolute, clean path",
		`{"backup": {"directory": "/var/../bk"}}`:                                                                  "must be an absolute, clean path",
		`{"backup": {"directory": "/"}}`:                                                                           "must not be /",
		`{"data_dir": "/var/db/skep", "backup": {"directory": "/var/db/skep/backup"}}`:                             "must not be the data directory",
		`{"data_dir": "/var/db/skep", "backup": {"directory": "/var/db"}}`:                                         "must not be the data directory",
		`{"storage": {"directories": [{"name": "d1", "path": "/var/d1"}]}, "backup": {"directory": "/var/d1/bk"}}`: "directory pool d1",
		`{"backup": {"directory": "/var/bk", "extra": 1}}`:                                                         `unknown field "extra"`,
	} {
		if _, err := load(body); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", body, err, want)
		}
	}
}
