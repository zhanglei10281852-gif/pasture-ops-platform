package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
	appmiddleware "github.com/zhanglei10281852-gif/pasture-ops-platform/internal/middleware"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/ports"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/service"
)

type Services struct {
	Auth    *service.AuthService
	Herd    *service.HerdService
	Feed    *service.FeedService
	Milking *service.MilkingService
	Health  *service.HealthService
	Queries *service.QueryService
}
type Readiness interface{ Ping(context.Context) error }

func Router(logger *slog.Logger, readiness Readiness, services Services) http.Handler {
	router := chi.NewRouter()
	router.Use(appmiddleware.RequestID)
	router.Use(func(next http.Handler) http.Handler { return appmiddleware.AccessLog(logger, next) })
	router.Use(func(next http.Handler) http.Handler { return appmiddleware.Recover(logger, next) })
	router.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "alive"})
	})
	router.Get("/readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		if err := readiness.Ping(ctx); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "not_ready"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
	})
	router.Post("/api/v1/auth/login", login(services.Auth))
	router.Group(func(protected chi.Router) {
		protected.Use(func(next http.Handler) http.Handler { return authentication(services.Auth, next) })
		protected.Post("/api/v1/auth/logout", logout(services.Auth))
		protected.Get("/api/v1/auth/me", me())
		registerHerdRoutes(protected, services.Herd)
		registerFeedRoutes(protected, services.Feed)
		registerMilkingRoutes(protected, services.Milking)
		registerHealthRoutes(protected, services.Health)
		registerOperationsRoutes(protected, services.Herd, services.Queries)
	})
	return router
}

func registerHerdRoutes(router chi.Router, serviceLayer *service.HerdService) {
	router.Post("/api/v1/herds", func(w http.ResponseWriter, r *http.Request) {
		p, err := principal(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		var input struct {
			Name     string `json:"name"`
			Capacity int    `json:"capacity"`
		}
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, r, err)
			return
		}
		item, err := serviceLayer.CreateHerd(r.Context(), p, input.Name, input.Capacity)
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, item)
	})
	router.Post("/api/v1/animals", func(w http.ResponseWriter, r *http.Request) {
		p, err := principal(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		var input struct {
			Tag       string `json:"tag"`
			Name      string `json:"name"`
			HerdID    int64  `json:"herd_id"`
			BirthDate string `json:"birth_date"`
		}
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, r, err)
			return
		}
		birth, err := time.Parse(time.DateOnly, input.BirthDate)
		if err != nil {
			writeError(w, r, apperr.Invalid("httpapi.animals.create", "birth_date must use YYYY-MM-DD"))
			return
		}
		item, err := serviceLayer.RegisterAnimal(r.Context(), p, service.RegisterAnimalCommand{Tag: input.Tag, Name: input.Name, HerdID: input.HerdID, BirthDate: birth}, r.Header.Get("Idempotency-Key"))
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, item)
	})
	router.Post("/api/v1/animals/{animalID}/transfer", func(w http.ResponseWriter, r *http.Request) {
		p, err := principal(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		animalID, err := pathID(r, "animalID")
		if err != nil {
			writeError(w, r, err)
			return
		}
		var input struct {
			TargetHerdID int64 `json:"target_herd_id"`
			Version      int64 `json:"version"`
		}
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, r, err)
			return
		}
		item, err := serviceLayer.TransferAnimal(r.Context(), p, service.TransferAnimalCommand{AnimalID: animalID, TargetHerdID: input.TargetHerdID, Version: input.Version})
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, item)
	})
	router.Get("/api/v1/animals", func(w http.ResponseWriter, r *http.Request) {
		p, err := principal(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		herdID, _ := strconv.ParseInt(r.URL.Query().Get("herd_id"), 10, 64)
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		items, total, err := serviceLayer.ListAnimals(r.Context(), p, ports.AnimalFilter{HerdID: herdID, Status: domain.AnimalStatus(r.URL.Query().Get("status")), Query: r.URL.Query().Get("q"), Page: ports.Page{Limit: limit, Offset: offset}})
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
	})
	router.Post("/api/v1/animals/{animalID}/lactations", func(w http.ResponseWriter, r *http.Request) {
		p, err := principal(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		animalID, err := pathID(r, "animalID")
		if err != nil {
			writeError(w, r, err)
			return
		}
		var input struct {
			CalvedAt string `json:"calved_at"`
		}
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, r, err)
			return
		}
		calved, err := time.Parse(time.DateOnly, input.CalvedAt)
		if err != nil {
			writeError(w, r, apperr.Invalid("httpapi.lactations.create", "calved_at must use YYYY-MM-DD"))
			return
		}
		item, err := serviceLayer.OpenLactation(r.Context(), p, animalID, calved)
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, item)
	})
	router.Post("/api/v1/lactations/{id}/dry", func(w http.ResponseWriter, r *http.Request) {
		p, err := principal(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		id, err := pathID(r, "id")
		if err != nil {
			writeError(w, r, err)
			return
		}
		item, err := serviceLayer.DryLactation(r.Context(), p, id)
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, item)
	})
}

func registerFeedRoutes(router chi.Router, serviceLayer *service.FeedService) {
	router.Post("/api/v1/feed-plans", func(w http.ResponseWriter, r *http.Request) {
		p, err := principal(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		var input struct {
			HerdID      int64   `json:"herd_id"`
			ServiceDate string  `json:"service_date"`
			Formula     string  `json:"formula"`
			TotalKg     float64 `json:"total_kg"`
		}
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, r, err)
			return
		}
		date, err := time.Parse(time.DateOnly, input.ServiceDate)
		if err != nil {
			writeError(w, r, apperr.Invalid("httpapi.feed.create", "service_date must use YYYY-MM-DD"))
			return
		}
		item, err := serviceLayer.CreatePlan(r.Context(), p, service.CreateFeedPlanCommand{HerdID: input.HerdID, ServiceDate: date, Formula: input.Formula, TotalKg: input.TotalKg})
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, item)
	})
	router.Post("/api/v1/feed-plans/{id}/publish", feedPlanAction(serviceLayer.Publish))
	router.Post("/api/v1/feed-plans/{id}/complete", feedPlanAction(serviceLayer.Complete))
	router.Post("/api/v1/feed-plans/{id}/deliveries", func(w http.ResponseWriter, r *http.Request) {
		p, err := principal(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		id, err := pathID(r, "id")
		if err != nil {
			writeError(w, r, err)
			return
		}
		var input struct {
			AnimalID int64   `json:"animal_id"`
			Kg       float64 `json:"kg"`
		}
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, r, err)
			return
		}
		if err := serviceLayer.Deliver(r.Context(), p, id, input.AnimalID, input.Kg); err != nil {
			writeError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
func feedPlanAction(action func(context.Context, domain.Principal, int64) (domain.FeedPlan, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, err := principal(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		id, err := pathID(r, "id")
		if err != nil {
			writeError(w, r, err)
			return
		}
		item, err := action(r.Context(), p, id)
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, item)
	}
}

func registerMilkingRoutes(router chi.Router, serviceLayer *service.MilkingService) {
	router.Post("/api/v1/milking-batches", func(w http.ResponseWriter, r *http.Request) {
		p, err := principal(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		var input struct {
			HerdID   int64  `json:"herd_id"`
			ShiftKey string `json:"shift_key"`
		}
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, r, err)
			return
		}
		item, err := serviceLayer.Plan(r.Context(), p, input.HerdID, input.ShiftKey)
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, item)
	})
	router.Post("/api/v1/milking-batches/{id}/start", milkingAction(serviceLayer.Start))
	router.Post("/api/v1/milking-batches/{id}/complete", milkingAction(serviceLayer.Complete))
	router.Post("/api/v1/milking-batches/{id}/records", func(w http.ResponseWriter, r *http.Request) {
		p, err := principal(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		id, err := pathID(r, "id")
		if err != nil {
			writeError(w, r, err)
			return
		}
		var input struct {
			AnimalID    int64   `json:"animal_id"`
			Liters      float64 `json:"liters"`
			Temperature float64 `json:"temperature"`
		}
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, r, err)
			return
		}
		item, err := serviceLayer.Record(r.Context(), p, service.RecordMilkCommand{BatchID: id, AnimalID: input.AnimalID, Liters: input.Liters, Temperature: input.Temperature})
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, item)
	})
	router.Get("/api/v1/milking-batches/{id}", func(w http.ResponseWriter, r *http.Request) {
		p, err := principal(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		id, err := pathID(r, "id")
		if err != nil {
			writeError(w, r, err)
			return
		}
		batch, records, err := serviceLayer.Batch(r.Context(), p, id)
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"batch": batch, "records": records})
	})
}
func milkingAction(action func(context.Context, domain.Principal, int64) (domain.MilkingBatch, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, err := principal(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		id, err := pathID(r, "id")
		if err != nil {
			writeError(w, r, err)
			return
		}
		item, err := action(r.Context(), p, id)
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, item)
	}
}

func registerHealthRoutes(router chi.Router, serviceLayer *service.HealthService) {
	router.Post("/api/v1/health-cases", func(w http.ResponseWriter, r *http.Request) {
		p, err := principal(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		var input struct {
			AnimalID int64                 `json:"animal_id"`
			Summary  string                `json:"summary"`
			Severity domain.HealthSeverity `json:"severity"`
		}
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, r, err)
			return
		}
		item, err := serviceLayer.Report(r.Context(), p, input.AnimalID, input.Summary, input.Severity)
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, item)
	})
	router.Post("/api/v1/health-cases/{id}/triage", func(w http.ResponseWriter, r *http.Request) {
		p, err := principal(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		id, err := pathID(r, "id")
		if err != nil {
			writeError(w, r, err)
			return
		}
		var input struct {
			Severity domain.HealthSeverity `json:"severity"`
		}
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, r, err)
			return
		}
		item, err := serviceLayer.Triage(r.Context(), p, id, input.Severity)
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, item)
	})
	router.Post("/api/v1/health-cases/{id}/treatments", func(w http.ResponseWriter, r *http.Request) {
		p, err := principal(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		id, err := pathID(r, "id")
		if err != nil {
			writeError(w, r, err)
			return
		}
		var input struct {
			Instruction string    `json:"instruction"`
			ScheduledAt time.Time `json:"scheduled_at"`
		}
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, r, err)
			return
		}
		item, err := serviceLayer.AddTreatment(r.Context(), p, id, input.Instruction, input.ScheduledAt)
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, item)
	})
	router.Post("/api/v1/treatments/{id}/complete", func(w http.ResponseWriter, r *http.Request) {
		p, err := principal(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		id, err := pathID(r, "id")
		if err != nil {
			writeError(w, r, err)
			return
		}
		var input struct {
			Outcome string `json:"outcome"`
		}
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, r, err)
			return
		}
		item, err := serviceLayer.CompleteTreatment(r.Context(), p, id, input.Outcome)
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, item)
	})
	router.Post("/api/v1/health-cases/{id}/resolve", func(w http.ResponseWriter, r *http.Request) {
		p, err := principal(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		id, err := pathID(r, "id")
		if err != nil {
			writeError(w, r, err)
			return
		}
		item, err := serviceLayer.Resolve(r.Context(), p, id)
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, item)
	})
	router.Post("/api/v1/health-cases/{id}/isolation", func(w http.ResponseWriter, r *http.Request) {
		p, err := principal(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		id, err := pathID(r, "id")
		if err != nil {
			writeError(w, r, err)
			return
		}
		item, err := serviceLayer.AssignIsolation(r.Context(), p, id)
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, item)
	})
	router.Delete("/api/v1/animals/{id}/isolation", func(w http.ResponseWriter, r *http.Request) {
		p, err := principal(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		id, err := pathID(r, "id")
		if err != nil {
			writeError(w, r, err)
			return
		}
		if err := serviceLayer.ReleaseIsolation(r.Context(), p, id); err != nil {
			writeError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func pathID(r *http.Request, name string) (int64, error) {
	id, err := strconv.ParseInt(chi.URLParam(r, name), 10, 64)
	if err != nil || id <= 0 {
		return 0, apperr.Invalid("httpapi.pathID", "path identifier must be positive")
	}
	return id, nil
}
