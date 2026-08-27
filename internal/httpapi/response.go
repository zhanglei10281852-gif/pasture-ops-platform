package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/requestmeta"
)

type errorBody struct {
	Error errorDetail `json:"error"`
}
type errorDetail struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func writeError(w http.ResponseWriter, r *http.Request, err error) {
	status, code, message := errorMapping(err)
	writeJSON(w, status, errorBody{Error: errorDetail{Code: code, Message: message, RequestID: requestmeta.RequestID(r.Context())}})
}
func errorMapping(err error) (int, string, string) {
	switch {
	case errors.Is(err, apperr.ErrUnauthorized), errors.Is(err, apperr.ErrExpired):
		return http.StatusUnauthorized, "unauthorized", "authentication is required or expired"
	case errors.Is(err, apperr.ErrForbidden):
		return http.StatusForbidden, "forbidden", "the authenticated role cannot perform this operation"
	case errors.Is(err, apperr.ErrNotFound):
		return http.StatusNotFound, "not_found", "the requested resource was not found"
	case errors.Is(err, apperr.ErrVersionConflict):
		return http.StatusConflict, "version_conflict", "the resource changed; reload and retry"
	case errors.Is(err, apperr.ErrCapacity):
		return http.StatusConflict, "capacity_exceeded", "the requested resource has no remaining capacity"
	case errors.Is(err, apperr.ErrConflict), errors.Is(err, apperr.ErrIllegalState), errors.Is(err, apperr.ErrIdempotency):
		return http.StatusConflict, "conflict", "the operation conflicts with current business state"
	case errors.Is(err, apperr.ErrInvalid):
		return http.StatusUnprocessableEntity, "invalid_request", "the request does not satisfy business validation"
	default:
		return http.StatusInternalServerError, "internal", "internal server error"
	}
}
func decodeJSON(r *http.Request, target any) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return apperr.Wrap(apperr.ErrInvalid, "httpapi.decodeJSON", "invalid JSON body", err)
	}
	if decoder.More() {
		return apperr.Invalid("httpapi.decodeJSON", "request must contain one JSON value")
	}
	return nil
}
