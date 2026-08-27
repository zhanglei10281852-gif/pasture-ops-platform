package domain

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
)

func TestFeedPlanLifecycleAllocatesOnlyViablePlans(t *testing.T) {
	t.Parallel()
	now := domainTime()
	plan, err := NewFeedPlan(3, now.AddDate(0, 0, 1), "balanced lactation ration", 120, 9, now)
	if err != nil {
		t.Fatalf("NewFeedPlan returned error: %v", err)
	}
	if plan.Status != FeedDraft || plan.Version != 1 {
		t.Fatalf("unexpected new plan: %+v", plan)
	}
	if err := plan.Publish(0, now); !errors.Is(err, apperr.ErrConflict) {
		t.Fatalf("publish empty herd error = %v, want conflict", err)
	}
	if err := plan.Publish(300, now); !errors.Is(err, apperr.ErrConflict) {
		t.Fatalf("publish unsafe allocation error = %v, want conflict", err)
	}
	if plan.Status != FeedDraft || plan.Version != 1 {
		t.Fatalf("failed publish mutated plan: %+v", plan)
	}
	if err := plan.Publish(80, now.Add(time.Minute)); err != nil {
		t.Fatalf("publish viable plan: %v", err)
	}
	if plan.Status != FeedPublished || plan.Version != 2 {
		t.Fatalf("published plan has wrong state: %+v", plan)
	}
	if err := plan.Publish(80, now); !errors.Is(err, apperr.ErrIllegalState) {
		t.Fatalf("republish error = %v, want illegal state", err)
	}
	if err := plan.Complete(79, 80, now); !errors.Is(err, apperr.ErrConflict) {
		t.Fatalf("incomplete delivery error = %v, want conflict", err)
	}
	if err := plan.Complete(80, 80, now.Add(time.Hour)); err != nil {
		t.Fatalf("complete delivered plan: %v", err)
	}
	if plan.Status != FeedCompleted || plan.Version != 3 {
		t.Fatalf("completed plan has wrong state: %+v", plan)
	}
}

func TestFeedPlanCancellationRules(t *testing.T) {
	t.Parallel()
	now := domainTime()
	draft, _ := NewFeedPlan(1, now, "maintenance ration", 20, 2, now)
	if err := draft.Cancel(now); err != nil {
		t.Fatalf("cancel draft: %v", err)
	}
	if draft.Status != FeedCancelled {
		t.Fatalf("draft status = %s, want cancelled", draft.Status)
	}
	published, _ := NewFeedPlan(1, now, "maintenance ration", 20, 2, now)
	if err := published.Publish(10, now); err != nil {
		t.Fatalf("publish plan: %v", err)
	}
	if err := published.Cancel(now); err != nil {
		t.Fatalf("cancel published plan: %v", err)
	}
	completed, _ := NewFeedPlan(1, now, "maintenance ration", 20, 2, now)
	_ = completed.Publish(10, now)
	_ = completed.Complete(10, 10, now)
	if err := completed.Cancel(now); !errors.Is(err, apperr.ErrIllegalState) {
		t.Fatalf("cancel completed error = %v, want illegal state", err)
	}
}

func TestNewFeedPlanValidation(t *testing.T) {
	t.Parallel()
	now := domainTime()
	cases := []struct {
		herd    int64
		actor   int64
		date    time.Time
		formula string
		total   float64
	}{
		{herd: 0, actor: 1, date: now, formula: "valid", total: 1},
		{herd: 1, actor: 0, date: now, formula: "valid", total: 1},
		{herd: 1, actor: 1, date: time.Time{}, formula: "valid", total: 1},
		{herd: 1, actor: 1, date: now, formula: "x", total: 1},
		{herd: 1, actor: 1, date: now, formula: "valid", total: 0},
		{herd: 1, actor: 1, date: now, formula: "valid", total: 500001},
	}
	for _, test := range cases {
		if _, err := NewFeedPlan(test.herd, test.date, test.formula, test.total, test.actor, now); !errors.Is(err, apperr.ErrInvalid) {
			t.Fatalf("NewFeedPlan(%+v) error = %v, want invalid", test, err)
		}
	}
}

func TestMilkingBatchLifecycleRequiresCompleteRecords(t *testing.T) {
	t.Parallel()
	now := domainTime()
	batch, err := NewMilkingBatch(2, "2026-08-27-AM", 2, 7, now)
	if err != nil {
		t.Fatalf("NewMilkingBatch returned error: %v", err)
	}
	if err := batch.Register(12.5, now); !errors.Is(err, apperr.ErrIllegalState) {
		t.Fatalf("record before start error = %v, want illegal state", err)
	}
	if err := batch.Start(now); err != nil {
		t.Fatalf("start batch: %v", err)
	}
	if batch.StartedAt == nil || batch.Status != MilkingRunning {
		t.Fatalf("start state missing: %+v", batch)
	}
	if err := batch.Complete(now); !errors.Is(err, apperr.ErrConflict) {
		t.Fatalf("complete empty batch error = %v, want conflict", err)
	}
	if err := batch.Register(12.3456, now); err != nil {
		t.Fatalf("register first record: %v", err)
	}
	if batch.RecordedAnimals != 1 || math.Abs(batch.TotalLiters-12.346) > 0.0001 {
		t.Fatalf("first aggregate = %+v", batch)
	}
	if err := batch.Register(10.1114, now); err != nil {
		t.Fatalf("register second record: %v", err)
	}
	if batch.RecordedAnimals != 2 || math.Abs(batch.TotalLiters-22.457) > 0.0001 {
		t.Fatalf("second aggregate = %+v", batch)
	}
	if err := batch.Register(1, now); !errors.Is(err, apperr.ErrConflict) {
		t.Fatalf("extra record error = %v, want conflict", err)
	}
	if err := batch.Complete(now.Add(time.Hour)); err != nil {
		t.Fatalf("complete full batch: %v", err)
	}
	if batch.Status != MilkingCompleted || batch.CompletedAt == nil {
		t.Fatalf("completion state missing: %+v", batch)
	}
}

func TestMilkingBatchCancellationAndValidation(t *testing.T) {
	t.Parallel()
	now := domainTime()
	if _, err := NewMilkingBatch(0, "shift", 1, 1, now); !errors.Is(err, apperr.ErrInvalid) {
		t.Fatalf("missing herd error = %v, want invalid", err)
	}
	if _, err := NewMilkingBatch(1, "x", 1, 1, now); !errors.Is(err, apperr.ErrInvalid) {
		t.Fatalf("short shift error = %v, want invalid", err)
	}
	if _, err := NewMilkingBatch(1, "shift", 0, 1, now); !errors.Is(err, apperr.ErrConflict) {
		t.Fatalf("empty eligible set error = %v, want conflict", err)
	}
	batch, _ := NewMilkingBatch(1, "shift", 1, 1, now)
	if err := batch.Cancel(now); err != nil {
		t.Fatalf("cancel planned batch: %v", err)
	}
	if batch.Status != MilkingCancelled {
		t.Fatalf("cancelled status = %s", batch.Status)
	}
	running, _ := NewMilkingBatch(1, "shift-2", 1, 1, now)
	_ = running.Start(now)
	if err := running.Cancel(now); !errors.Is(err, apperr.ErrConflict) {
		t.Fatalf("cancel running error = %v, want conflict", err)
	}
	for _, liters := range []float64{0, -1, 101, math.NaN(), math.Inf(1)} {
		copy := running
		if err := copy.Register(liters, now); !errors.Is(err, apperr.ErrInvalid) {
			t.Fatalf("Register(%v) error = %v, want invalid", liters, err)
		}
	}
}

func TestHealthCaseLifecycleRequiresVeterinaryOwnershipAndCompletedTreatments(t *testing.T) {
	t.Parallel()
	now := domainTime()
	item, err := NewHealthCase(3, "elevated temperature after milking", SeverityModerate, 9, now)
	if err != nil {
		t.Fatalf("NewHealthCase returned error: %v", err)
	}
	if item.Status != HealthOpen || item.Version != 1 {
		t.Fatalf("unexpected case: %+v", item)
	}
	if err := item.BeginTreatment(now); !errors.Is(err, apperr.ErrIllegalState) {
		t.Fatalf("begin before triage error = %v, want illegal state", err)
	}
	if err := item.Triage(17, SeverityHigh, now); err != nil {
		t.Fatalf("triage case: %v", err)
	}
	if item.AssignedVet == nil || *item.AssignedVet != 17 || item.Status != HealthTriaged {
		t.Fatalf("triage state missing: %+v", item)
	}
	if err := item.BeginTreatment(now.Add(time.Minute)); err != nil {
		t.Fatalf("begin treatment: %v", err)
	}
	if err := item.Resolve(1, now); !errors.Is(err, apperr.ErrConflict) {
		t.Fatalf("resolve incomplete case error = %v, want conflict", err)
	}
	if err := item.Resolve(0, now.Add(time.Hour)); err != nil {
		t.Fatalf("resolve completed case: %v", err)
	}
	if item.Status != HealthResolved || item.ResolvedAt == nil {
		t.Fatalf("resolved state missing: %+v", item)
	}
	if err := item.Triage(17, SeverityLow, now); !errors.Is(err, apperr.ErrIllegalState) {
		t.Fatalf("retriage resolved error = %v, want illegal state", err)
	}
}

func TestHealthCaseValidationRejectsUnsupportedInputs(t *testing.T) {
	t.Parallel()
	now := domainTime()
	cases := []struct {
		animal  int64
		actor   int64
		summary string
		level   HealthSeverity
	}{
		{animal: 0, actor: 1, summary: "valid summary", level: SeverityLow},
		{animal: 1, actor: 0, summary: "valid summary", level: SeverityLow},
		{animal: 1, actor: 1, summary: "tiny", level: SeverityLow},
		{animal: 1, actor: 1, summary: "valid summary", level: "unknown"},
	}
	for _, test := range cases {
		if _, err := NewHealthCase(test.animal, test.summary, test.level, test.actor, now); !errors.Is(err, apperr.ErrInvalid) {
			t.Fatalf("NewHealthCase(%+v) error = %v, want invalid", test, err)
		}
	}
}

func TestTreatmentLifecycleCapturesOutcomeOnce(t *testing.T) {
	t.Parallel()
	now := domainTime()
	treatment, err := NewTreatment(4, "administer anti-inflammatory dose", now.Add(time.Hour), now)
	if err != nil {
		t.Fatalf("NewTreatment returned error: %v", err)
	}
	if err := treatment.Complete(12, "temperature returned to normal", now.Add(2*time.Hour)); err != nil {
		t.Fatalf("complete treatment: %v", err)
	}
	if treatment.CompletedAt == nil || treatment.CompletedBy == nil || *treatment.CompletedBy != 12 || treatment.Version != 2 {
		t.Fatalf("completion fields missing: %+v", treatment)
	}
	if err := treatment.Complete(12, "again", now); !errors.Is(err, apperr.ErrConflict) {
		t.Fatalf("second completion error = %v, want conflict", err)
	}
	if _, err := NewTreatment(0, "valid instruction", now, now); !errors.Is(err, apperr.ErrInvalid) {
		t.Fatalf("zero case error = %v, want invalid", err)
	}
	if _, err := NewTreatment(1, "tiny", now, now); !errors.Is(err, apperr.ErrInvalid) {
		t.Fatalf("short instruction error = %v, want invalid", err)
	}
	if _, err := NewTreatment(1, "valid instruction", now.Add(-time.Hour), now); !errors.Is(err, apperr.ErrInvalid) {
		t.Fatalf("past schedule error = %v, want invalid", err)
	}
}
