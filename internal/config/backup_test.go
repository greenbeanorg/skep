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

// backup.daily_hour (step 9a-3c, D6): 0 to 23, default 2; any other value
// refused at load with the key's name.
func TestBackupDailyHour(t *testing.T) {
	load := func(body string) (Config, error) {
		return Load(LoadOptions{Path: writeFile(t, body), LookupEnv: noEnv})
	}
	for body, want := range map[string]int{`{}`: 2, `{"backup": {"daily_hour": 0}}`: 0, `{"backup": {"daily_hour": 23}}`: 23,
		`{"backup": {"directory": "/var/bk", "daily_hour": 5}}`: 5} {
		cfg, err := load(body)
		if err != nil || cfg.Backup.DailyHourOrDefault() != want {
			t.Fatalf("%s: %d %v, want %d", body, cfg.Backup.DailyHourOrDefault(), err, want)
		}
	}
	for _, body := range []string{`{"backup": {"daily_hour": 24}}`, `{"backup": {"daily_hour": -1}}`, `{"backup": {"daily_hour": 2.5}}`,
		`{"backup": {"daily_hour": "2"}}`} {
		if _, err := load(body); err == nil || !strings.Contains(err.Error(), "daily_hour") {
			t.Errorf("%s: %v, want a refusal naming daily_hour", body, err)
		}
	}
}
