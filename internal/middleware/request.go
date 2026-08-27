package middleware

import (
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/requestmeta"
)

func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-ID")
		if id == "" {
			id = newRequestID()
		}
		w.Header().Set("X-Request-ID", id)
		next.ServeHTTP(w, r.WithContext(requestmeta.WithRequestID(r.Context(), id)))
	})
}

func Recover(logger *slog.Logger, next http.Handler) http.Handler {
	pool := newRecoveryResponsePool()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buffered := pool.borrow()
		defer func() {
			if value := recover(); value != nil {
				logger.Error("panic recovered", "request_id", requestmeta.RequestID(r.Context()), "panic", value, "stack", string(debug.Stack()))
				buffered.fail()
				buffered.flush(w)
				pool.release(buffered)
				return
			}
			buffered.flush(w)
			buffered.reset()
			pool.release(buffered)
		}()
		next.ServeHTTP(buffered, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}
func (w *statusWriter) Write(payload []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	count, err := w.ResponseWriter.Write(payload)
	w.bytes += count
	return count, err
}
func AccessLog(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		wrapped := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(wrapped, r)
		logger.Info("http request", "request_id", requestmeta.RequestID(r.Context()), "method", r.Method, "path", r.URL.Path, "status", wrapped.status, "bytes", wrapped.bytes, "duration_ms", time.Since(started).Milliseconds())
	})
}
func newRequestID() string {
	buffer := make([]byte, 12)
	if _, err := rand.Read(buffer); err != nil {
		return hex.EncodeToString([]byte(time.Now().UTC().Format(time.RFC3339Nano)))
	}
	return hex.EncodeToString(buffer)
}
