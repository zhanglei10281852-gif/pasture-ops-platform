package config

import (
	"strings"
	"testing"
	"time"
)

func TestLoadUsesDocumentedDefaults(t *testing.T) {
	for _, name := range []string{
		"PASTURE_HTTP_ADDR", "PASTURE_DB_PATH", "PASTURE_SESSION_TTL",
		"PASTURE_WORKER_POLL", "PASTURE_WORKER_LEASE", "PASTURE_WORKER_MAX_ATTEMPTS",
		"PASTURE_SEED_ADMIN_PASSWORD",
	} {
		t.Setenv(name, "")
	}
	config, err := Load()
	if err != nil {
		t.Fatalf("Load defaults: %v", err)
	}
	if config.HTTPAddr != ":8080" {
		t.Fatalf("HTTPAddr = %q, want :8080", config.HTTPAddr)
	}
	if config.DatabasePath != "./pasture.db" {
		t.Fatalf("DatabasePath = %q, want ./pasture.db", config.DatabasePath)
	}
	if config.SessionTTL != 12*time.Hour {
		t.Fatalf("SessionTTL = %s, want 12h", config.SessionTTL)
	}
	if config.WorkerPoll != time.Second || config.WorkerLease != 30*time.Second {
		t.Fatalf("worker timing = %s/%s, want 1s/30s", config.WorkerPoll, config.WorkerLease)
	}
	if config.WorkerMaxAttempts != 5 {
		t.Fatalf("WorkerMaxAttempts = %d, want 5", config.WorkerMaxAttempts)
	}
	if config.SeedAdminPassword != "change-me-now" {
		t.Fatalf("unexpected default seed password")
	}
}

func TestLoadReadsEveryEnvironmentOverride(t *testing.T) {
	t.Setenv("PASTURE_HTTP_ADDR", "127.0.0.1:9123")
	t.Setenv("PASTURE_DB_PATH", "./custom.db")
	t.Setenv("PASTURE_SESSION_TTL", "90m")
	t.Setenv("PASTURE_WORKER_POLL", "250ms")
	t.Setenv("PASTURE_WORKER_LEASE", "5s")
	t.Setenv("PASTURE_WORKER_MAX_ATTEMPTS", "9")
	t.Setenv("PASTURE_SEED_ADMIN_PASSWORD", "a-secure-test-password")
	config, err := Load()
	if err != nil {
		t.Fatalf("Load overrides: %v", err)
	}
	if config.HTTPAddr != "127.0.0.1:9123" || config.DatabasePath != "./custom.db" {
		t.Fatalf("address/path overrides missing: %+v", config)
	}
	if config.SessionTTL != 90*time.Minute || config.WorkerPoll != 250*time.Millisecond || config.WorkerLease != 5*time.Second {
		t.Fatalf("duration overrides missing: %+v", config)
	}
	if config.WorkerMaxAttempts != 9 || config.SeedAdminPassword != "a-secure-test-password" {
		t.Fatalf("integer/password overrides missing: %+v", config)
	}
}

func TestLoadRejectsMalformedDurations(t *testing.T) {
	cases := []struct {
		name  string
		value string
	}{
		{name: "PASTURE_SESSION_TTL", value: "later"},
		{name: "PASTURE_SESSION_TTL", value: "0s"},
		{name: "PASTURE_WORKER_POLL", value: "-1s"},
		{name: "PASTURE_WORKER_LEASE", value: "not-a-duration"},
	}
	for _, test := range cases {
		t.Run(test.name+test.value, func(t *testing.T) {
			for _, name := range []string{"PASTURE_SESSION_TTL", "PASTURE_WORKER_POLL", "PASTURE_WORKER_LEASE"} {
				t.Setenv(name, "")
			}
			t.Setenv(test.name, test.value)
			if _, err := Load(); err == nil || !strings.Contains(err.Error(), test.name) {
				t.Fatalf("Load error = %v, want error naming %s", err, test.name)
			}
		})
	}
}

func TestLoadRejectsInvalidWorkerAttempts(t *testing.T) {
	for _, value := range []string{"invalid", "0", "-1", "21", "100"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv("PASTURE_WORKER_MAX_ATTEMPTS", value)
			if _, err := Load(); err == nil || !strings.Contains(err.Error(), "PASTURE_WORKER_MAX_ATTEMPTS") {
				t.Fatalf("Load attempts %q error = %v", value, err)
			}
		})
	}
}

func TestValidateCoversCrossFieldInvariants(t *testing.T) {
	valid := Config{HTTPAddr: ":8080", DatabasePath: "test.db", SessionTTL: time.Hour, WorkerPoll: time.Second, WorkerLease: time.Minute, SeedAdminPassword: "long-enough-password"}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	cases := []struct {
		name   string
		mutate func(*Config)
	}{
		{name: "empty address", mutate: func(c *Config) { c.HTTPAddr = "" }},
		{name: "empty database", mutate: func(c *Config) { c.DatabasePath = " " }},
		{name: "short session", mutate: func(c *Config) { c.SessionTTL = 30 * time.Second }},
		{name: "zero poll", mutate: func(c *Config) { c.WorkerPoll = 0 }},
		{name: "lease equal poll", mutate: func(c *Config) { c.WorkerLease = c.WorkerPoll }},
		{name: "lease shorter poll", mutate: func(c *Config) { c.WorkerLease = c.WorkerPoll / 2 }},
		{name: "short password", mutate: func(c *Config) { c.SeedAdminPassword = "too-short" }},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			candidate := valid
			test.mutate(&candidate)
			if err := candidate.Validate(); err == nil {
				t.Fatalf("invalid config accepted: %+v", candidate)
			}
		})
	}
}

func TestDurationEnvReturnsFallbackAndTrimsValues(t *testing.T) {
	t.Setenv("TEST_DURATION", "")
	got, err := durationEnv("TEST_DURATION", 4*time.Second)
	if err != nil || got != 4*time.Second {
		t.Fatalf("empty duration = %s, %v", got, err)
	}
	t.Setenv("TEST_DURATION", " 750ms ")
	got, err = durationEnv("TEST_DURATION", time.Second)
	if err != nil || got != 750*time.Millisecond {
		t.Fatalf("trimmed duration = %s, %v", got, err)
	}
}
