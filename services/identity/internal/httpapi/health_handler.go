// Package httpapi — health handlers.
package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/wishlist/identity/internal/health"
)

// HealthHandler exposes the live/ready/startup probes.
type HealthHandler struct {
	StartedAt time.Time
	ReadyFn   func(context.Context) health.Result
	StartedFn func(context.Context) health.Result
}

// Live handles GET /healthz. Always 200 as long as the process is up.
func (h *HealthHandler) Live(w http.ResponseWriter, r *http.Request) {
	writeJSONOK(w, http.StatusOK, health.Result{
		Status:    health.StatusOK,
		UptimeSec: int(time.Since(h.StartedAt).Seconds()),
	})
}

// Ready handles GET /readyz. Returns 503 when any check is down.
func (h *HealthHandler) Ready(w http.ResponseWriter, r *http.Request) {
	res := h.ReadyFn(r.Context())
	status := http.StatusOK
	if res.Status == health.StatusDown {
		status = http.StatusServiceUnavailable
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(res)
}

// Startup handles GET /startupz. Returns 200 once startup tasks complete.
func (h *HealthHandler) Startup(w http.ResponseWriter, r *http.Request) {
	res := h.StartedFn(r.Context())
	status := http.StatusOK
	if res.Status == health.StatusDown {
		status = http.StatusServiceUnavailable
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(res)
}
