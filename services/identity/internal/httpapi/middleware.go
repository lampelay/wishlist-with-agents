// Package httpapi — middleware.
package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/wishlist/identity/internal/obs"
)

// statusRecorder is a wrap-around ResponseWriter that captures the
// status code so the request log can include it.
type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	n, err := s.ResponseWriter.Write(b)
	s.bytes += n
	return n, err
}

// RequestLogger logs every request after the handler finishes.
func RequestLogger(logger *obs.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w}
			next.ServeHTTP(rec, r)
			dur := time.Since(start)
			entry := logger.With(
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.Int("status", rec.status),
				slog.Duration("duration", dur),
				slog.Int("bytes", rec.bytes),
				slog.String("remote", r.RemoteAddr),
				slog.String("userAgent", r.UserAgent()),
			)
			entry.Info("http request")
		})
	}
}

// Recovery converts panics into 500 Problem responses.
func Recovery(logger *obs.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if rec := recover(); rec != nil {
					logger.Error("panic recovered",
						slog.Any("panic", rec),
						slog.String("stack", string(debug.Stack())),
					)
					p := &Problem{
						Type:     TypeInternalError,
						Title:    "Internal server error",
						Status:   http.StatusInternalServerError,
						TraceID:  TraceIDFromContext(r.Context()),
						Instance: r.URL.Path,
					}
					p.Write(w)
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

// JSONParser rejects non-JSON bodies early.
func JSONParser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch {
			ct := r.Header.Get("Content-Type")
			if ct != "" && !strings.HasPrefix(ct, "application/json") {
				p := &Problem{
					Type:     TypeValidationFailed,
					Title:    "Unsupported content type",
					Status:   http.StatusUnsupportedMediaType,
					TraceID:  TraceIDFromContext(r.Context()),
					Instance: r.URL.Path,
				}
				p.Write(w)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// DecodeJSON parses the body into v. Returns a typed validation
// error on failure so the handler can render a 400 Problem.
func DecodeJSON(r *http.Request, v any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("decode body: %w", err)
	}
	return nil
}

// ReadIdempotencyKey returns the Idempotency-Key header or "".
func ReadIdempotencyKey(r *http.Request) string {
	return r.Header.Get("Idempotency-Key")
}

// ReadCSRFToken returns the X-CSRF-Token header or "".
func ReadCSRFToken(r *http.Request) string {
	return r.Header.Get("X-CSRF-Token")
}

// ReadClientIP picks the first IP from X-Forwarded-For, else
// remoteAddr without the port.
func ReadClientIP(r *http.Request) string {
	if v := r.Header.Get("X-Forwarded-For"); v != "" {
		parts := strings.Split(v, ",")
		ip := strings.TrimSpace(parts[0])
		if ip != "" {
			return ip
		}
	}
	if r.RemoteAddr == "" {
		return ""
	}
	if idx := strings.LastIndex(r.RemoteAddr, ":"); idx >= 0 {
		return r.RemoteAddr[:idx]
	}
	return r.RemoteAddr
}

// IdempotencyMiddleware combines the per-route idempotency keeper
// with the cache. The wrapper is small because the actual replay
// logic lives in the handler.
type IdempotencyMiddleware struct {
	// placeholder for future shared state
}

// ensure errors import is used.
var _ = errors.New

// WriteRetryAfter writes a Retry-After header for 429 responses.
func WriteRetryAfter(w http.ResponseWriter, seconds int) {
	if seconds < 1 {
		seconds = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
}
