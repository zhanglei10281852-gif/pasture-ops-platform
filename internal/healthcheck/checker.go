package healthcheck

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

type Probe interface {
	Ping(context.Context) error
}

type ProbeFunc func(context.Context) error

func (f ProbeFunc) Ping(ctx context.Context) error {
	return f(ctx)
}

type Result struct {
	Name     string        `json:"name"`
	Duration time.Duration `json:"duration"`
	Error    error         `json:"-"`
}

type Checker struct {
	mu      sync.RWMutex
	timeout time.Duration
	probes  map[string]Probe
}

func New(timeout time.Duration) (*Checker, error) {
	if timeout <= 0 {
		return nil, fmt.Errorf("health check timeout must be positive")
	}
	return &Checker{timeout: timeout, probes: make(map[string]Probe)}, nil
}

func (c *Checker) Register(name string, probe Probe) error {
	if name == "" || probe == nil {
		return fmt.Errorf("health check name and probe are required")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.probes[name]; exists {
		return fmt.Errorf("health check %q is already registered", name)
	}
	c.probes[name] = probe
	return nil
}

func (c *Checker) Ping(ctx context.Context) error {
	results := c.Check(ctx)
	problems := make([]error, 0, len(results))
	for _, result := range results {
		if result.Error != nil {
			problems = append(problems, fmt.Errorf("%s: %w", result.Name, result.Error))
		}
	}
	return errors.Join(problems...)
}

func (c *Checker) Check(ctx context.Context) []Result {
	c.mu.RLock()
	names := make([]string, 0, len(c.probes))
	probes := make(map[string]Probe, len(c.probes))
	for name, probe := range c.probes {
		names = append(names, name)
		probes[name] = probe
	}
	c.mu.RUnlock()
	sort.Strings(names)
	if len(names) == 0 {
		return []Result{{Name: "configuration", Error: errors.New("no readiness probes registered")}}
	}
	results := make(chan Result, len(names))
	var group sync.WaitGroup
	for _, name := range names {
		name := name
		probe := probes[name]
		group.Add(1)
		go func() {
			defer group.Done()
			started := time.Now()
			probeCtx, cancel := context.WithTimeout(ctx, c.timeout)
			defer cancel()
			err := probe.Ping(probeCtx)
			if err == nil && probeCtx.Err() != nil {
				err = probeCtx.Err()
			}
			results <- Result{Name: name, Duration: time.Since(started), Error: err}
		}()
	}
	group.Wait()
	close(results)
	collected := make([]Result, 0, len(names))
	for result := range results {
		collected = append(collected, result)
	}
	sort.Slice(collected, func(i, j int) bool { return collected[i].Name < collected[j].Name })
	return collected
}
