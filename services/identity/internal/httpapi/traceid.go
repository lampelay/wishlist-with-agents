// Package httpapi — trace id helpers.
package httpapi

import (
	"context"

	"go.opentelemetry.io/otel/trace"
)

// TraceIDFromContext returns the current W3C trace id as a string.
// Returns "" when no span is active.
func TraceIDFromContext(ctx context.Context) string {
	span := trace.SpanFromContext(ctx)
	if !span.SpanContext().IsValid() {
		return ""
	}
	return span.SpanContext().TraceID().String()
}

// spanTraceID is an alias kept for symmetry with the rest of the
// project — it forwards to TraceIDFromContext.
func spanTraceID(ctx context.Context) string { return TraceIDFromContext(ctx) }
