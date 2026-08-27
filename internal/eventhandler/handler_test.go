package eventhandler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"testing"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
)

type captureSink struct {
	messages []Message
	err      error
}

func (s *captureSink) Publish(ctx context.Context, message Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.err != nil {
		return s.err
	}
	copy := Message{Topic: message.Topic, Subject: message.Subject, Attributes: map[string]string{}}
	for key, value := range message.Attributes {
		copy.Attributes[key] = value
	}
	s.messages = append(s.messages, copy)
	return nil
}

func testHandler(t *testing.T) (*Handler, *captureSink) {
	t.Helper()
	sink := &captureSink{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler, err := New(sink, logger)
	if err != nil {
		t.Fatalf("New handler: %v", err)
	}
	return handler, sink
}

func TestHandlerMapsEveryBusinessEventToStableMessage(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		kind    string
		payload string
		want    Message
	}{
		{name: "critical health alert", kind: "health-alert", payload: `{"animal_id":42,"severity":"critical"}`, want: Message{Topic: "veterinary-alerts", Subject: "animal:42", Attributes: map[string]string{"severity": "critical"}}},
		{name: "treatment completion", kind: "treatment-completed", payload: `{"health_case_id":12,"outcome":"temperature normal"}`, want: Message{Topic: "treatment-events", Subject: "health-case:12", Attributes: map[string]string{"outcome": "temperature normal"}}},
		{name: "milking completion", kind: "milking-completed", payload: `{"liters":82.125,"records":6}`, want: Message{Topic: "production-events", Subject: "milking-completed", Attributes: map[string]string{"liters": "82.125", "records": "6"}}},
		{name: "feed completion", kind: "feed-plan-completed", payload: `{"herd_id":3,"service_date":"2026-08-27T00:00:00Z"}`, want: Message{Topic: "production-events", Subject: "herd:3", Attributes: map[string]string{"service_date": "2026-08-27T00:00:00Z", "operation": "feed-completed"}}},
		{name: "animal sale", kind: "animal-sold", payload: `{"tag":" cow-21 ","herd_id":9}`, want: Message{Topic: "animal-lifecycle", Subject: "COW-21", Attributes: map[string]string{"herd_id": "9", "status": "sold"}}},
	}
	for _, test := range cases {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			handler, sink := testHandler(t)
			if err := handler.Handle(context.Background(), test.kind, json.RawMessage(test.payload)); err != nil {
				t.Fatalf("Handle returned error: %v", err)
			}
			if len(sink.messages) != 1 {
				t.Fatalf("published %d messages, want 1", len(sink.messages))
			}
			if !reflect.DeepEqual(sink.messages[0], test.want) {
				t.Fatalf("message = %#v, want %#v", sink.messages[0], test.want)
			}
		})
	}
}

func TestHandlerRejectsMalformedAndUnknownEvents(t *testing.T) {
	t.Parallel()
	handler, sink := testHandler(t)
	cases := []struct {
		kind    string
		payload string
	}{
		{kind: "health-alert", payload: ""},
		{kind: "health-alert", payload: `{not-json}`},
		{kind: "unknown", payload: `{}`},
		{kind: "health-alert", payload: `{"animal_id":0,"severity":"high"}`},
		{kind: "health-alert", payload: `{"animal_id":2,"severity":"low"}`},
		{kind: "health-alert", payload: `{"animal_id":2,"severity":"high","extra":true}`},
		{kind: "treatment-completed", payload: `{"health_case_id":0,"outcome":"ok"}`},
		{kind: "treatment-completed", payload: `{"health_case_id":1,"outcome":""}`},
		{kind: "milking-completed", payload: `{"liters":0,"records":1}`},
		{kind: "milking-completed", payload: `{"liters":1,"records":0}`},
		{kind: "feed-plan-completed", payload: `{"herd_id":0,"service_date":"2026-08-27"}`},
		{kind: "animal-sold", payload: `{"tag":"","herd_id":1}`},
	}
	for _, test := range cases {
		err := handler.Handle(context.Background(), test.kind, json.RawMessage(test.payload))
		if !errors.Is(err, apperr.ErrInvalid) {
			t.Fatalf("Handle(%q,%q) error = %v, want invalid", test.kind, test.payload, err)
		}
	}
	if len(sink.messages) != 0 {
		t.Fatalf("invalid events published %d messages", len(sink.messages))
	}
}

func TestHandlerPropagatesCancellationAndSinkFailure(t *testing.T) {
	t.Parallel()
	handler, sink := testHandler(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := handler.Handle(ctx, "animal-sold", json.RawMessage(`{"tag":"COW-1","herd_id":1}`)); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled handle error = %v, want context canceled", err)
	}
	sink.err = errors.New("notification transport unavailable")
	err := handler.Handle(context.Background(), "animal-sold", json.RawMessage(`{"tag":"COW-1","herd_id":1}`))
	if !errors.Is(err, sink.err) {
		t.Fatalf("sink failure error = %v, want %v", err, sink.err)
	}
}

func TestNewHandlerRequiresSink(t *testing.T) {
	t.Parallel()
	if _, err := New(nil, nil); err == nil {
		t.Fatal("New accepted nil sink")
	}
}
