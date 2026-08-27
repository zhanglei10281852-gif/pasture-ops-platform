package httpapi

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/ports"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/service"
)

func registerOperationsRoutes(router chi.Router, herds *service.HerdService, queries *service.QueryService) {
	router.Get("/api/v1/users", func(w http.ResponseWriter, r *http.Request) {
		principalValue, err := principal(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		items, total, err := queries.Users(r.Context(), principalValue, pageFromRequest(r))
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
	})
	router.Get("/api/v1/users/{id}", func(w http.ResponseWriter, r *http.Request) {
		principalValue, err := principal(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		id, err := pathID(r, "id")
		if err != nil {
			writeError(w, r, err)
			return
		}
		item, err := queries.User(r.Context(), principalValue, id)
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, item)
	})
	router.Post("/api/v1/lactations/{id}/close", func(w http.ResponseWriter, r *http.Request) {
		principalValue, err := principal(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		id, err := pathID(r, "id")
		if err != nil {
			writeError(w, r, err)
			return
		}
		item, err := herds.CloseLactation(r.Context(), principalValue, id)
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, item)
	})
	router.Post("/api/v1/animals/{animalID}/sell", func(w http.ResponseWriter, r *http.Request) {
		principalValue, err := principal(r.Context())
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
			Version int64 `json:"version"`
		}
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, r, err)
			return
		}
		item, err := herds.SellAnimal(r.Context(), principalValue, animalID, input.Version)
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, item)
	})
	router.Post("/api/v1/animals/batch", func(w http.ResponseWriter, r *http.Request) {
		principalValue, err := principal(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		var input struct {
			Items []service.BatchRegisterItem `json:"items"`
		}
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, r, err)
			return
		}
		result, err := herds.BatchRegister(r.Context(), principalValue, input.Items)
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusMultiStatus, result)
	})
	router.Get("/api/v1/herds", func(w http.ResponseWriter, r *http.Request) {
		principalValue, err := principal(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		items, total, err := queries.Herds(r.Context(), principalValue, pageFromRequest(r))
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
	})
	router.Get("/api/v1/isolation-slots", func(w http.ResponseWriter, r *http.Request) {
		principalValue, err := principal(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		items, total, err := queries.IsolationSlots(r.Context(), principalValue, pageFromRequest(r))
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
	})
	router.Get("/api/v1/audit-events", func(w http.ResponseWriter, r *http.Request) {
		principalValue, err := principal(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		actorID, _ := strconv.ParseInt(r.URL.Query().Get("actor_id"), 10, 64)
		items, total, err := queries.Audits(r.Context(), principalValue, ports.AuditFilter{ActorID: actorID, Action: r.URL.Query().Get("action"), ObjectType: r.URL.Query().Get("object_type"), ObjectID: r.URL.Query().Get("object_id"), Page: pageFromRequest(r)})
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
	})
	router.Get("/api/v1/health-cases/{id}", func(w http.ResponseWriter, r *http.Request) {
		principalValue, err := principal(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		id, err := pathID(r, "id")
		if err != nil {
			writeError(w, r, err)
			return
		}
		item, err := queries.HealthCase(r.Context(), principalValue, id)
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, item)
	})
}

func pageFromRequest(r *http.Request) ports.Page {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	return ports.Page{Limit: limit, Offset: offset}
}
