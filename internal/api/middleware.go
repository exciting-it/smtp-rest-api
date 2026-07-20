package api

import (
	"crypto/subtle"
	"log/slog"
	"net/http"
	"time"

	"github.com/jason-schell/smtp-rest-api/internal/ratelimit"
)

// withRecover converts a panic in any downstream handler into a 500 instead
// of crashing the process, logging the panic value (never request headers
// or bodies).
func withRecover(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				logger.Error("panic recovered", "panic", rec, "path", r.URL.Path)
				status, body := marshalError(http.StatusInternalServerError, "INTERNAL_ERROR", "internal server error", "")
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				_, _ = w.Write(body)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// withMaxBytes caps the request body so a huge payload (e.g. oversized
// attachments) can't exhaust memory.
func withMaxBytes(maxBytes int64, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
		next.ServeHTTP(w, r)
	})
}

// withAPIKey enforces X-Api-Key when apiKey is non-empty; an empty apiKey
// disables the gate entirely (the SMTP credentials remain the real auth).
func withAPIKey(apiKey string, next http.Handler) http.Handler {
	if apiKey == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		provided := r.Header.Get("X-Api-Key")
		if subtle.ConstantTimeCompare([]byte(provided), []byte(apiKey)) != 1 {
			status, body := marshalError(http.StatusUnauthorized, "UNAUTHORIZED", "missing or invalid X-Api-Key", "")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write(body)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// withRateLimit enforces the process-wide token bucket.
func withRateLimit(limiter *ratelimit.Limiter, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !limiter.Allow() {
			w.Header().Set("Retry-After", "1")
			status, body := marshalError(http.StatusTooManyRequests, "RATE_LIMITED", "rate limit exceeded", "")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write(body)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

// withAccessLog logs metadata only — never headers or bodies, since those
// may carry SMTP credentials.
func withAccessLog(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		logger.Info("request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"duration_ms", time.Since(start).Milliseconds(),
			"has_idempotency_key", r.Header.Get("Idempotency-Key") != "",
		)
	})
}
