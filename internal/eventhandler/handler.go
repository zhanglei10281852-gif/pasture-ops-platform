package eventhandler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
)

type Message struct {
	Topic      string
	Subject    string
	Attributes map[string]string
}

type Sink interface {
	Publish(context.Context, Message) error
}

type LogSink struct {
	logger *slog.Logger
}

func NewLogSink(logger *slog.Logger) *LogSink {
	if logger == nil {
		logger = slog.Default()
	}
	return &LogSink{logger: logger}
}

func (s *LogSink) Publish(ctx context.Context, message Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.logger.InfoContext(ctx, "durable event delivered", "topic", message.Topic, "subject", message.Subject, "attributes", message.Attributes)
	return nil
}

type Handler struct {
	sink   Sink
	logger *slog.Logger
}

func New(sink Sink, logger *slog.Logger) (*Handler, error) {
	if sink == nil {
		return nil, errors.New("event sink is required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Handler{sink: sink, logger: logger}, nil
}

func (h *Handler) Handle(ctx context.Context, kind string, payload json.RawMessage) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(payload) == 0 || !json.Valid(payload) {
		return apperr.Invalid("eventhandler.Handle", "event payload is not valid JSON")
	}
	switch kind {
	case "health-alert":
		return h.healthAlert(ctx, payload)
	case "treatment-completed":
		return h.treatmentCompleted(ctx, payload)
	case "milking-completed":
		return h.milkingCompleted(ctx, payload)
	case "feed-plan-completed":
		return h.feedCompleted(ctx, payload)
	case "animal-sold":
		return h.animalSold(ctx, payload)
	default:
		return apperr.Wrap(apperr.ErrInvalid, "eventhandler.Handle", fmt.Sprintf("unsupported event kind %q", kind), nil)
	}
}

func (h *Handler) healthAlert(ctx context.Context, payload json.RawMessage) error {
	var event struct {
		AnimalID int64  `json:"animal_id"`
		Severity string `json:"severity"`
	}
	if err := decode(payload, &event); err != nil {
		return err
	}
	if event.AnimalID <= 0 {
		return apperr.Invalid("eventhandler.healthAlert", "animal_id is required")
	}
	switch event.Severity {
	case "high", "critical":
	default:
		return apperr.Invalid("eventhandler.healthAlert", "health alert severity must be high or critical")
	}
	return h.sink.Publish(ctx, Message{Topic: "veterinary-alerts", Subject: fmt.Sprintf("animal:%d", event.AnimalID), Attributes: map[string]string{"severity": event.Severity}})
}

func (h *Handler) treatmentCompleted(ctx context.Context, payload json.RawMessage) error {
	var event struct {
		HealthCaseID int64  `json:"health_case_id"`
		Outcome      string `json:"outcome"`
	}
	if err := decode(payload, &event); err != nil {
		return err
	}
	if event.HealthCaseID <= 0 || strings.TrimSpace(event.Outcome) == "" {
		return apperr.Invalid("eventhandler.treatmentCompleted", "health_case_id and outcome are required")
	}
	return h.sink.Publish(ctx, Message{Topic: "treatment-events", Subject: fmt.Sprintf("health-case:%d", event.HealthCaseID), Attributes: map[string]string{"outcome": strings.TrimSpace(event.Outcome)}})
}

func (h *Handler) milkingCompleted(ctx context.Context, payload json.RawMessage) error {
	var event struct {
		Liters  float64 `json:"liters"`
		Records int     `json:"records"`
	}
	if err := decode(payload, &event); err != nil {
		return err
	}
	if event.Liters <= 0 || event.Records <= 0 {
		return apperr.Invalid("eventhandler.milkingCompleted", "positive liters and records are required")
	}
	return h.sink.Publish(ctx, Message{Topic: "production-events", Subject: "milking-completed", Attributes: map[string]string{"liters": fmt.Sprintf("%.3f", event.Liters), "records": fmt.Sprintf("%d", event.Records)}})
}

func (h *Handler) feedCompleted(ctx context.Context, payload json.RawMessage) error {
	var event struct {
		HerdID      int64  `json:"herd_id"`
		ServiceDate string `json:"service_date"`
	}
	if err := decode(payload, &event); err != nil {
		return err
	}
	if event.HerdID <= 0 || strings.TrimSpace(event.ServiceDate) == "" {
		return apperr.Invalid("eventhandler.feedCompleted", "herd_id and service_date are required")
	}
	return h.sink.Publish(ctx, Message{Topic: "production-events", Subject: fmt.Sprintf("herd:%d", event.HerdID), Attributes: map[string]string{"service_date": event.ServiceDate, "operation": "feed-completed"}})
}

func (h *Handler) animalSold(ctx context.Context, payload json.RawMessage) error {
	var event struct {
		Tag    string `json:"tag"`
		HerdID int64  `json:"herd_id"`
	}
	if err := decode(payload, &event); err != nil {
		return err
	}
	if strings.TrimSpace(event.Tag) == "" || event.HerdID <= 0 {
		return apperr.Invalid("eventhandler.animalSold", "tag and herd_id are required")
	}
	return h.sink.Publish(ctx, Message{Topic: "animal-lifecycle", Subject: strings.ToUpper(strings.TrimSpace(event.Tag)), Attributes: map[string]string{"herd_id": fmt.Sprintf("%d", event.HerdID), "status": "sold"}})
}

func decode(payload json.RawMessage, target any) error {
	decoder := json.NewDecoder(strings.NewReader(string(payload)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return apperr.Wrap(apperr.ErrInvalid, "eventhandler.decode", "event payload does not match its contract", err)
	}
	return nil
}
