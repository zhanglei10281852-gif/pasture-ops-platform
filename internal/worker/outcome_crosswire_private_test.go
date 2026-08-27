package worker_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
)

func TestLateHandlerOutcomeCannotCompleteAnotherJob(t *testing.T) {
	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	firstReturned := make(chan struct{})
	secondStarted := make(chan struct{})
	releaseSecond := make(chan struct{})
	secondReturned := make(chan struct{})
	var calls atomic.Int32

	fx := newFixture(t, 3, func(context.Context, string, json.RawMessage) error {
		switch calls.Add(1) {
		case 1:
			close(firstStarted)
			<-releaseFirst
			close(firstReturned)
			return nil
		case 2:
			close(secondStarted)
			<-releaseSecond
			close(secondReturned)
			return nil
		default:
			return errors.New("unexpected handler invocation")
		}
	})
	first := fx.enqueue(t)
	second := fx.enqueue(t)

	firstCtx, cancelFirst := context.WithCancel(fx.ctx)
	firstDone := make(chan error, 1)
	go func() { firstDone <- fx.worker.ProcessOne(firstCtx) }()
	<-firstStarted
	cancelFirst()

	asyncCancellation := false
	select {
	case err := <-firstDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled ProcessOne error = %v, want context.Canceled", err)
		}
		asyncCancellation = true
	case <-time.After(250 * time.Millisecond):
	}

	close(releaseFirst)
	<-firstReturned
	if !asyncCancellation {
		select {
		case err := <-firstDone:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("synchronous canceled ProcessOne error = %v, want context.Canceled", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("canceled ProcessOne did not finish after its handler returned")
		}
	}

	secondDone := make(chan error, 1)
	go func() { secondDone <- fx.worker.ProcessOne(fx.ctx) }()
	<-secondStarted
	if asyncCancellation {
		select {
		case err := <-secondDone:
			stored, loadErr := fx.store.Repositories().Jobs().ByID(fx.ctx, second.ID)
			close(releaseSecond)
			<-secondReturned
			if err != nil {
				t.Fatalf("second ProcessOne returned early with error: %v", err)
			}
			if loadErr != nil {
				t.Fatalf("load second job: %v", loadErr)
			}
			if stored.Status == domain.JobSucceeded {
				t.Fatalf("job %d became succeeded from job %d's late handler outcome before its own handler returned", second.ID, first.ID)
			}
		case <-time.After(250 * time.Millisecond):
			close(releaseSecond)
		}
	} else {
		close(releaseSecond)
	}

	select {
	case err := <-secondDone:
		if err != nil {
			t.Fatalf("second ProcessOne: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("second ProcessOne did not finish after its handler returned")
	}
	stored, err := fx.store.Repositories().Jobs().ByID(fx.ctx, second.ID)
	if err != nil {
		t.Fatalf("load completed second job: %v", err)
	}
	if stored.Status != domain.JobSucceeded {
		t.Fatalf("second job status = %s, want %s", stored.Status, domain.JobSucceeded)
	}
}
