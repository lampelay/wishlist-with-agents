// Package httpapi is the HTTP adapter. It translates HTTP requests
// into application-service calls and renders app-level errors as
// RFC 9457 problem responses.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/wishlist/identity/internal/domain/apperrors"
)

// Problem is the wire shape of an error response. Mirrors
// contracts/common/errors.yaml.
type Problem struct {
	Type     string             `json:"type"`
	Title    string             `json:"title"`
	Status   int                `json:"status"`
	Detail   string             `json:"detail,omitempty"`
	Instance string             `json:"instance,omitempty"`
	TraceID  string             `json:"traceId"`
	Errors   []FieldErrorDetail `json:"errors,omitempty"`
}

// FieldErrorDetail mirrors the FieldError schema.
type FieldErrorDetail struct {
	Field   string `json:"field,omitempty"`
	Code    string `json:"code"`
	Message string `json:"message,omitempty"`
}

// Problem type URLs — stable identifiers per the contract.
const (
	TypeValidationFailed    = "https://errors.wishlist.local/validation-failed"
	TypeResourceNotFound    = "https://errors.wishlist.local/resource-not-found"
	TypeResourceConflict    = "https://errors.wishlist.local/resource-conflict"
	TypeUnauthorized        = "https://errors.wishlist.local/unauthorized"
	TypeForbidden           = "https://errors.wishlist.local/forbidden"
	TypeRateLimited         = "https://errors.wishlist.local/rate-limited"
	TypeIdempotencyConflict = "https://errors.wishlist.local/idempotency-conflict"
	TypeInternalError       = "https://errors.wishlist.local/internal-error"
)

// FromError converts an app error into a Problem. Returns nil when
// err is nil (caller should check first).
func FromError(ctx context.Context, err error, r *http.Request) *Problem {
	if err == nil {
		return nil
	}
	traceID := TraceIDFromContext(ctx)
	instance := ""
	if r != nil && r.URL != nil {
		instance = r.URL.Path
	}
	var ae *apperrors.Error
	if !errors.As(err, &ae) {
		return &Problem{
			Type:     TypeInternalError,
			Title:    "Internal server error",
			Status:   http.StatusInternalServerError,
			Detail:   "",
			Instance: instance,
			TraceID:  traceID,
		}
	}
	p := &Problem{
		Status:   httpStatusFor(ae.Kind),
		TraceID:  traceID,
		Instance: instance,
	}
	for _, f := range ae.Fields {
		p.Errors = append(p.Errors, FieldErrorDetail{Field: f.Field, Code: f.Code, Message: f.Message})
	}
	switch ae.Kind {
	case apperrors.KindValidation:
		p.Type = TypeValidationFailed
		p.Title = "Validation failed"
		p.Detail = ae.Message
	case apperrors.KindNotFound:
		p.Type = TypeResourceNotFound
		p.Title = "Resource not found"
		p.Detail = ae.Message
	case apperrors.KindConflict:
		p.Type = TypeResourceConflict
		p.Title = "Resource conflict"
		p.Detail = ae.Message
	case apperrors.KindUnauthorized:
		p.Type = TypeUnauthorized
		p.Title = "Unauthorized"
		p.Detail = ae.Message
	case apperrors.KindForbidden:
		p.Type = TypeForbidden
		p.Title = "Forbidden"
		p.Detail = ae.Message
	case apperrors.KindRateLimited:
		p.Type = TypeRateLimited
		p.Title = "Rate limited"
		p.Detail = ae.Message
	case apperrors.KindIdempotencyConflict:
		p.Type = TypeIdempotencyConflict
		p.Title = "Idempotency conflict"
		p.Detail = ae.Message
	default:
		p.Type = TypeInternalError
		p.Title = "Internal server error"
		p.Detail = ""
	}
	return p
}

// Write renders the problem as a JSON response with the proper
// status code and content type.
func (p *Problem) Write(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p)
}

// httpStatusFor maps an apperrors.Kind to the HTTP status.
func httpStatusFor(k apperrors.Kind) int {
	switch k {
	case apperrors.KindValidation:
		return http.StatusUnprocessableEntity
	case apperrors.KindNotFound:
		return http.StatusNotFound
	case apperrors.KindConflict:
		return http.StatusConflict
	case apperrors.KindUnauthorized:
		return http.StatusUnauthorized
	case apperrors.KindForbidden:
		return http.StatusForbidden
	case apperrors.KindRateLimited:
		return http.StatusTooManyRequests
	case apperrors.KindIdempotencyConflict:
		return http.StatusConflict
	default:
		return http.StatusInternalServerError
	}
}
