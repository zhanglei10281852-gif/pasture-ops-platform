package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/ports"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/service"
)

type delayedHealthResolutionTx struct {
	delegate ports.Transactor
	started  chan struct{}
	proceed  chan struct{}
}

func (tx *delayedHealthResolutionTx) WithinTx(ctx context.Context, operation func(ports.Tx) error) error {
	close(tx.started)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-tx.proceed:
	}
	return tx.delegate.WithinTx(ctx, operation)
}

func TestConcurrentTreatmentSchedulingCannotLeaveResolvedCaseWithIncompleteTreatment(t *testing.T) {
	fixture := newServiceFixture(t)
	herd, err := fixture.herds.CreateHerd(fixture.ctx, fixture.manager, "Concurrent Care Herd", 8)
	if err != nil {
		t.Fatalf("create herd: %v", err)
	}
	animal, err := fixture.herds.RegisterAnimal(fixture.ctx, fixture.manager, service.RegisterAnimalCommand{
		Tag: "CARE-008", Name: "Clover", HerdID: herd.ID,
		BirthDate: fixture.clock.Now().AddDate(-3, 0, 0),
	}, "health-resolution-animal")
	if err != nil {
		t.Fatalf("register animal: %v", err)
	}
	healthCase, err := fixture.health.Report(fixture.ctx, fixture.manager, animal.ID, "lameness after pasture rotation", domain.SeverityModerate)
	if err != nil {
		t.Fatalf("report health case: %v", err)
	}
	if _, err := fixture.health.Triage(fixture.ctx, fixture.vet, healthCase.ID, domain.SeverityModerate); err != nil {
		t.Fatalf("triage health case: %v", err)
	}

	barrier := &delayedHealthResolutionTx{
		delegate: fixture.store,
		started:  make(chan struct{}),
		proceed:  make(chan struct{}),
	}
	resolving := service.NewHealth(service.Dependencies{
		Tx: barrier, Repos: fixture.store.Repositories(), Clock: fixture.clock,
	})
	resolveResult := make(chan error, 1)
	go func() {
		_, resolveErr := resolving.Resolve(fixture.ctx, fixture.vet, healthCase.ID)
		resolveResult <- resolveErr
	}()
	<-barrier.started
	treatment, err := fixture.health.AddTreatment(
		fixture.ctx, fixture.vet, healthCase.ID, "rest and anti-inflammatory therapy", fixture.clock.Now().Add(time.Hour),
	)
	if err != nil {
		t.Fatalf("schedule treatment while resolution waits: %v", err)
	}
	close(barrier.proceed)
	resolveErr := <-resolveResult
	if !errors.Is(resolveErr, apperr.ErrConflict) {
		t.Errorf("resolution after committed treatment error = %v, want conflict", resolveErr)
	}

	storedCase, err := fixture.store.Repositories().Health().CaseByID(fixture.ctx, healthCase.ID)
	if err != nil {
		t.Fatalf("load health case: %v", err)
	}
	incomplete, err := fixture.store.Repositories().Health().IncompleteTreatmentCount(fixture.ctx, healthCase.ID)
	if err != nil {
		t.Fatalf("count incomplete treatments: %v", err)
	}
	storedTreatment, err := fixture.store.Repositories().Health().TreatmentByID(fixture.ctx, treatment.ID)
	if err != nil {
		t.Fatalf("load scheduled treatment: %v", err)
	}
	if storedCase.Status != domain.HealthTreating || incomplete != 1 || storedTreatment.CompletedAt != nil {
		t.Fatalf("concurrent care state = case:%+v incomplete:%d treatment:%+v, want treating case with one incomplete treatment", storedCase, incomplete, storedTreatment)
	}

	if _, err := fixture.health.CompleteTreatment(fixture.ctx, fixture.vet, treatment.ID, "mobility restored"); err != nil {
		t.Fatalf("complete scheduled treatment: %v", err)
	}
	resolved, err := fixture.health.Resolve(fixture.ctx, fixture.vet, healthCase.ID)
	if err != nil {
		t.Fatalf("resolve after completing treatment: %v", err)
	}
	if resolved.Status != domain.HealthResolved {
		t.Fatalf("resolved case status = %s, want resolved", resolved.Status)
	}
}
