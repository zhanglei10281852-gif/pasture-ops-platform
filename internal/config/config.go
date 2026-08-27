package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	HTTPAddr            string
	DatabasePath        string
	SessionTTL          time.Duration
	WorkerPoll          time.Duration
	WorkerLease         time.Duration
	WorkerMaxAttempts   int
	SeedAdminPassword   string
	ShutdownTimeout     time.Duration
	DatabaseBusyTimeout time.Duration
}

func Load() (Config, error) {
	config := Config{
		HTTPAddr:            envOr("PASTURE_HTTP_ADDR", ":8080"),
		DatabasePath:        envOr("PASTURE_DB_PATH", "./pasture.db"),
		SeedAdminPassword:   envOr("PASTURE_SEED_ADMIN_PASSWORD", "change-me-now"),
		WorkerMaxAttempts:   5,
		ShutdownTimeout:     10 * time.Second,
		DatabaseBusyTimeout: 5 * time.Second,
	}
	var err error
	if config.SessionTTL, err = durationEnv("PASTURE_SESSION_TTL", 12*time.Hour); err != nil {
		return Config{}, err
	}
	if config.WorkerPoll, err = durationEnv("PASTURE_WORKER_POLL", time.Second); err != nil {
		return Config{}, err
	}
	if config.WorkerLease, err = durationEnv("PASTURE_WORKER_LEASE", 30*time.Second); err != nil {
		return Config{}, err
	}
	if value := strings.TrimSpace(os.Getenv("PASTURE_WORKER_MAX_ATTEMPTS")); value != "" {
		config.WorkerMaxAttempts, err = strconv.Atoi(value)
		if err != nil || config.WorkerMaxAttempts < 1 || config.WorkerMaxAttempts > 20 {
			return Config{}, fmt.Errorf("PASTURE_WORKER_MAX_ATTEMPTS must be between 1 and 20")
		}
	}
	if err := config.Validate(); err != nil {
		return Config{}, err
	}
	return config, nil
}

func (c Config) Validate() error {
	if strings.TrimSpace(c.HTTPAddr) == "" {
		return errors.New("HTTP address is required")
	}
	if strings.TrimSpace(c.DatabasePath) == "" {
		return errors.New("database path is required")
	}
	if c.SessionTTL < time.Minute {
		return errors.New("session TTL must be at least one minute")
	}
	if c.WorkerPoll <= 0 || c.WorkerLease <= c.WorkerPoll {
		return errors.New("worker lease must be longer than poll interval")
	}
	if len(c.SeedAdminPassword) < 12 {
		return errors.New("seed admin password must have at least 12 characters")
	}
	return nil
}

func envOr(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

func durationEnv(name string, fallback time.Duration) (time.Duration, error) {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback, nil
	}
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration", name)
	}
	return duration, nil
}
