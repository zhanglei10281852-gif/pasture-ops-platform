package healthcheck

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCheckerRejectsInvalidConfiguration(t *testing.T) {
	for _, timeout := range []time.Duration{0, -time.Second} {
		if _, err := New(timeout); err == nil {
			t.Fatalf("New(%s) accepted invalid timeout", timeout)
		}
	}
	checker, err := New(time.Second)
	if err != nil {
		t.Fatalf("New checker: %v", err)
	}
	if err := checker.Register("", ProbeFunc(func(context.Context) error { return nil })); err == nil {
		t.Fatal("Register accepted empty name")
	}
	if err := checker.Register("nil", nil); err == nil {
		t.Fatal("Register accepted nil probe")
	}
}

func TestCheckerRunsProbesConcurrentlyAndSortsResults(t *testing.T) {
	checker, err := New(time.Second)
	if err != nil {
		t.Fatalf("New checker: %v", err)
	}
	started := make(chan string, 2)
	release := make(chan struct{})
	for _, name := range []string{"z-database", "a-worker"} {
		name := name
		if err := checker.Register(name, ProbeFunc(func(ctx context.Context) error {
			started <- name
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-release:
				return nil
			}
		})); err != nil {
			t.Fatalf("Register(%s): %v", name, err)
		}
	}
	done := make(chan []Result, 1)
	go func() { done <- checker.Check(context.Background()) }()
	seen := map[string]bool{}
	for range 2 {
		select {
		case name := <-started:
			seen[name] = true
		case <-time.After(time.Second):
			t.Fatal("probes did not start concurrently")
		}
	}
	if len(seen) != 2 {
		t.Fatalf("started probes = %v", seen)
	}
	close(release)
	results := <-done
	if len(results) != 2 || results[0].Name != "a-worker" || results[1].Name != "z-database" {
		t.Fatalf("sorted results = %+v", results)
	}
	for _, result := range results {
		if result.Error != nil {
			t.Fatalf("successful result = %+v", result)
		}
	}
}

func TestCheckerAggregatesNamedProbeErrors(t *testing.T) {
	checker, _ := New(time.Second)
	databaseErr := errors.New("database unavailable")
	workerErr := errors.New("worker stopped")
	_ = checker.Register("database", ProbeFunc(func(context.Context) error { return databaseErr }))
	_ = checker.Register("worker", ProbeFunc(func(context.Context) error { return workerErr }))
	err := checker.Ping(context.Background())
	if !errors.Is(err, databaseErr) || !errors.Is(err, workerErr) {
		t.Fatalf("Ping error = %v, want both probe causes", err)
	}
	if !strings.Contains(err.Error(), "database:") || !strings.Contains(err.Error(), "worker:") {
		t.Fatalf("Ping error does not name probes: %v", err)
	}
}

func TestCheckerEnforcesPerProbeTimeout(t *testing.T) {
	checker, _ := New(20 * time.Millisecond)
	_ = checker.Register("blocked", ProbeFunc(func(ctx context.Context) error {
		<-ctx.Done()
		return nil
	}))
	started := time.Now()
	results := checker.Check(context.Background())
	if elapsed := time.Since(started); elapsed > 500*time.Millisecond {
		t.Fatalf("timeout took too long: %s", elapsed)
	}
	if len(results) != 1 || !errors.Is(results[0].Error, context.DeadlineExceeded) {
		t.Fatalf("timeout results = %+v", results)
	}
}

func TestCheckerPropagatesParentCancellation(t *testing.T) {
	checker, _ := New(time.Second)
	_ = checker.Register("blocked", ProbeFunc(func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := checker.Ping(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Ping cancelled error = %v, want context canceled", err)
	}
}

func TestCheckerRejectsDuplicateProbeNames(t *testing.T) {
	checker, _ := New(time.Second)
	var calls atomic.Int64
	probe := ProbeFunc(func(context.Context) error { calls.Add(1); return nil })
	if err := checker.Register("database", probe); err != nil {
		t.Fatalf("first Register: %v", err)
	}
	if err := checker.Register("database", probe); err == nil {
		t.Fatal("duplicate Register succeeded")
	}
	if err := checker.Ping(context.Background()); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("probe calls = %d, want 1", calls.Load())
	}
}

func TestCheckerReportsMissingProbes(t *testing.T) {
	checker, _ := New(time.Second)
	results := checker.Check(context.Background())
	if len(results) != 1 || results[0].Name != "configuration" || results[0].Error == nil {
		t.Fatalf("empty checker results = %+v", results)
	}
	if err := checker.Ping(context.Background()); err == nil {
		t.Fatal("empty checker Ping succeeded")
	}
}
