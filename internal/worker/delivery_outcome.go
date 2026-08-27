package worker

import (
	"context"
	"encoding/json"
)

type deliveryOutcome struct {
	err error
}

func (w *Worker) dispatch(ctx context.Context, kind string, payload json.RawMessage) {
	payload = append(json.RawMessage(nil), payload...)
	go func() {
		w.outcomes <- deliveryOutcome{err: w.handler.Handle(ctx, kind, payload)}
	}()
}
