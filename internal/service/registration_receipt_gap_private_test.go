package service_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"testing"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/ports"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/service"
)

type cancelAfterCommitTransactor struct {
	inner  ports.Transactor
	cancel context.CancelFunc
}

func (t cancelAfterCommitTransactor) WithinTx(ctx context.Context, operation func(ports.Tx) error) error {
	if err := t.inner.WithinTx(ctx, operation); err != nil {
		return err
	}
	t.cancel()
	return context.Canceled
}

func TestCanceledRegistrationCommitStillReplaysOriginalAnimal(t *testing.T) {
	fixture := newServiceFixture(t)
	herd, err := fixture.herds.CreateHerd(fixture.ctx, fixture.manager, "Receipt Gap Herd", 2)
	if err != nil {
		t.Fatalf("create herd: %v", err)
	}
	command := service.RegisterAnimalCommand{
		Tag:       "IDEM-901",
		Name:      "Juniper",
		HerdID:    herd.ID,
		BirthDate: fixture.clock.Now().AddDate(-2, 0, 0),
	}
	const key = "registration-response-lost-901"

	requestCtx, cancel := context.WithCancel(context.Background())
	serviceWithLostResponse := service.NewHerd(service.Dependencies{
		Tx:    cancelAfterCommitTransactor{inner: fixture.store, cancel: cancel},
		Repos: fixture.store.Repositories(),
		Clock: fixture.clock,
	})
	first, err := serviceWithLostResponse.RegisterAnimal(requestCtx, fixture.manager, command, key)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("first registration error = %v, want context canceled after commit", err)
	}
	if first.ID == 0 {
		t.Fatal("first registration did not expose the committed animal identity")
	}

	payload, err := json.Marshal(command)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	digest := sha256.Sum256(payload)
	receipt, receiptErr := fixture.store.Repositories().Idempotency().Find(fixture.ctx, "animals.register", fixture.manager.UserID, key)
	replay, retryErr := fixture.herds.RegisterAnimal(fixture.ctx, fixture.manager, command, key)

	storedHerd, herdErr := fixture.store.Repositories().Herds().ByID(fixture.ctx, herd.ID)
	animals, total, animalsErr := fixture.store.Repositories().Animals().List(fixture.ctx, ports.AnimalFilter{
		HerdID: herd.ID,
		Page:   ports.Page{Limit: 10},
	})
	audits, auditTotal, auditErr := fixture.store.Repositories().Audits().List(fixture.ctx, ports.AuditFilter{
		Action:     "animal.registered",
		ObjectType: "animal",
		ObjectID:   strconv.FormatInt(first.ID, 10),
		Page:       ports.Page{Limit: 10},
	})
	if receiptErr != nil || retryErr != nil || herdErr != nil || animalsErr != nil || auditErr != nil {
		t.Fatalf("committed registration replay state: receipt=%v retry=%v herd=%v animals=%v audit=%v", receiptErr, retryErr, herdErr, animalsErr, auditErr)
	}
	if receipt.RequestHash != hex.EncodeToString(digest[:]) || receipt.Scope != "animals.register" || receipt.ActorID != fixture.manager.UserID {
		t.Fatalf("idempotency receipt = %+v, want matching scope, actor, and request digest", receipt)
	}
	var receiptAnimal domain.Animal
	if err := json.Unmarshal(receipt.Response, &receiptAnimal); err != nil {
		t.Fatalf("decode idempotency response: %v", err)
	}
	if replay.ID != first.ID || receiptAnimal.ID != first.ID {
		t.Fatalf("replayed animals = service:%+v receipt:%+v, want original id %d", replay, receiptAnimal, first.ID)
	}
	if storedHerd.Occupancy != 1 || total != 1 || len(animals) != 1 || animals[0].ID != first.ID {
		t.Fatalf("durable registration = occupancy:%d total:%d animals:%+v, want exactly one committed animal", storedHerd.Occupancy, total, animals)
	}
	if auditTotal != 1 || len(audits) != 1 {
		t.Fatalf("registration audits = total:%d events:%+v, want exactly one", auditTotal, audits)
	}
}
