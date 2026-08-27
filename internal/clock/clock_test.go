package clock

import (
	"sync"
	"testing"
	"time"
)

func TestFixedClockAdvancesAndSetsUTC(t *testing.T) {
	start := time.Date(2026, 8, 27, 8, 0, 0, 0, time.FixedZone("CST", 8*60*60))
	clock := NewFixed(start)
	if got := clock.Now(); got.Location() != time.UTC || !got.Equal(start) {
		t.Fatalf("initial Now = %v", got)
	}
	clock.Advance(90 * time.Minute)
	if got := clock.Now(); !got.Equal(start.Add(90 * time.Minute)) {
		t.Fatalf("advanced Now = %v", got)
	}
	replacement := start.AddDate(0, 1, 0)
	clock.Set(replacement)
	if got := clock.Now(); got.Location() != time.UTC || !got.Equal(replacement) {
		t.Fatalf("set Now = %v", got)
	}
}

func TestFixedClockSupportsConcurrentReadersAndWriters(t *testing.T) {
	start := time.Date(2026, 8, 27, 0, 0, 0, 0, time.UTC)
	clock := NewFixed(start)
	var group sync.WaitGroup
	for range 8 {
		group.Add(1)
		go func() {
			defer group.Done()
			for range 100 {
				_ = clock.Now()
			}
		}()
	}
	group.Add(1)
	go func() {
		defer group.Done()
		for range 100 {
			clock.Advance(time.Second)
		}
	}()
	group.Wait()
	if got := clock.Now(); !got.Equal(start.Add(100 * time.Second)) {
		t.Fatalf("concurrent final Now = %v", got)
	}
}

func TestSystemClockReturnsUTCNearCurrentTime(t *testing.T) {
	before := time.Now().UTC()
	got := (System{}).Now()
	after := time.Now().UTC()
	if got.Location() != time.UTC {
		t.Fatalf("System clock location = %v, want UTC", got.Location())
	}
	if got.Before(before) || got.After(after) {
		t.Fatalf("System clock time %v outside [%v,%v]", got, before, after)
	}
}
