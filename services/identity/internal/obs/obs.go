// Package obs centralises observability bootstrapping: structured
// logging (slog -> JSON to stdout with traceId), OpenTelemetry
// tracing (OTLP), and Prometheus metrics. Everything is wired here
// so the rest of the code only consumes the helpers.
package obs

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/prometheus"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
	"go.opentelemetry.io/otel/trace"
	"log/slog"
)

// Logger is the slog.Logger used everywhere. We configure it once
// at startup.
type Logger struct {
	*slog.Logger
}

// Config is the runtime configuration for obs.
type Config struct {
	Service  string
	Version  string
	Env      string
	Level    string
	// OTLP endpoint (host:port). Empty disables export.
	OTLPEndpoint string
	// Insecure disables TLS for OTLP. Default true for local dev.
	OTLPInsecure bool
	// SampleRatio is the head sampling ratio. Errors always sampled.
	SampleRatio float64
}

// Shutdown is the cleanup function returned by Init.
type Shutdown func(ctx context.Context) error

// Init wires up logging, tracing, and metrics. It returns a shutdown
// function that should be called on graceful shutdown.
func Init(ctx context.Context, cfg Config) (*Logger, Shutdown, error) {
	if cfg.Service == "" {
		return nil, nil, errors.New("service name is required")
	}
	if cfg.Version == "" {
		cfg.Version = "dev"
	}
	if cfg.Env == "" {
		cfg.Env = "local"
	}
	if cfg.Level == "" {
		cfg.Level = "info"
	}
	logger := newLogger(cfg)
	slog.SetDefault(logger.Logger)

	res, err := resource.New(ctx,
		resource.WithAttributes(
			semconv.ServiceName(cfg.Service),
			semconv.ServiceVersion(cfg.Version),
			semconv.DeploymentEnvironment(cfg.Env),
		),
	)
	if err != nil {
		return nil, nil, fmt.Errorf("otel resource: %w", err)
	}

	tp, err := initTracer(ctx, res, cfg)
	if err != nil {
		return nil, nil, fmt.Errorf("init tracer: %w", err)
	}
	mp, err := initMeter(ctx, res, cfg)
	if err != nil {
		return nil, nil, fmt.Errorf("init meter: %w", err)
	}
	otel.SetTracerProvider(tp)
	otel.SetMeterProvider(mp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))

	shutdown := func(ctx context.Context) error {
		if err := tp.Shutdown(ctx); err != nil {
			return err
		}
		if err := mp.Shutdown(ctx); err != nil {
			return err
		}
		return nil
	}
	return logger, shutdown, nil
}

// newLogger returns a structured JSON logger that includes traceId
// and spanId on every record when a span is active.
func newLogger(cfg Config) *Logger {
	level := parseLevel(cfg.Level)
	h := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: level,
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey {
				a.Key = "time"
			}
			if a.Key == slog.MessageKey {
				a.Key = "msg"
			}
			if a.Key == slog.LevelKey {
				a.Key = "level"
			}
			return a
		},
	})
	base := slog.New(&traceHandler{Handler: h, base: []slog.Attr{
		slog.String("service", cfg.Service),
		slog.String("version", cfg.Version),
		slog.String("env", cfg.Env),
	}})
	return &Logger{base}
}

// traceHandler injects traceId/spanId from the active context.
type traceHandler struct {
	slog.Handler
	base []slog.Attr
}

func (h *traceHandler) Handle(ctx context.Context, r slog.Record) error {
	span := trace.SpanFromContext(ctx)
	if span.SpanContext().IsValid() {
		r.AddAttrs(
			slog.String("traceId", span.SpanContext().TraceID().String()),
			slog.String("spanId", span.SpanContext().SpanID().String()),
		)
	}
	for _, a := range h.base {
		r.AddAttrs(a)
	}
	return h.Handler.Handle(ctx, r)
}

func (h *traceHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &traceHandler{Handler: h.Handler.WithAttrs(attrs), base: h.base}
}

func (h *traceHandler) WithGroup(name string) slog.Handler {
	return &traceHandler{Handler: h.Handler.WithGroup(name), base: h.base}
}

// WrapHTTPHandler wraps an http.Handler with otelhttp.
func WrapHTTPHandler(handler http.Handler, service string) http.Handler {
	return otelhttp.NewHandler(handler, service,
		otelhttp.WithPropagators(otel.GetTextMapPropagator()),
		otelhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string {
			return r.Method + " " + r.URL.Path
		}),
	)
}

// initTracer wires the OTLP trace exporter.
func initTracer(ctx context.Context, res *resource.Resource, cfg Config) (*sdktrace.TracerProvider, error) {
	opts := []sdktrace.TracerProviderOption{
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(cfg.SampleRatio))),
	}
	if cfg.OTLPEndpoint != "" {
		expOpts := []otlptracegrpc.Option{otlptracegrpc.WithEndpoint(cfg.OTLPEndpoint)}
		if cfg.OTLPInsecure {
			expOpts = append(expOpts, otlptracegrpc.WithInsecure())
		}
		exp, err := otlptracegrpc.New(ctx, expOpts...)
		if err != nil {
			return nil, fmt.Errorf("create otlp trace exporter: %w", err)
		}
		opts = append(opts, sdktrace.WithBatcher(exp,
			sdktrace.WithBatchTimeout(5*time.Second),
		))
	}
	return sdktrace.NewTracerProvider(opts...), nil
}

// initMeter wires both Prometheus (always on, for /metrics) and the
// OTLP metric exporter (when configured).
func initMeter(ctx context.Context, res *resource.Resource, cfg Config) (*sdkmetric.MeterProvider, error) {
	opts := []sdkmetric.Option{sdkmetric.WithResource(res)}
	if cfg.OTLPEndpoint != "" {
		expOpts := []otlpmetricgrpc.Option{otlpmetricgrpc.WithEndpoint(cfg.OTLPEndpoint)}
		if cfg.OTLPInsecure {
			expOpts = append(expOpts, otlpmetricgrpc.WithInsecure())
		}
		exp, err := otlpmetricgrpc.New(ctx, expOpts...)
		if err != nil {
			return nil, fmt.Errorf("create otlp metric exporter: %w", err)
		}
		opts = append(opts, sdkmetric.WithReader(sdkmetric.NewPeriodicReader(exp,
			sdkmetric.WithInterval(15*time.Second),
		)))
	}
	promExp, err := prometheus.New()
	if err != nil {
		return nil, fmt.Errorf("create prometheus exporter: %w", err)
	}
	opts = append(opts, sdkmetric.WithReader(promExp))
	return sdkmetric.NewMeterProvider(opts...), nil
}

// Meter is the canonical meter used by handlers to record RED metrics.
func Meter() metric.Meter { return otel.Meter("github.com/wishlist/identity") }

// Tracer is the canonical tracer used by the application layer.
func Tracer() trace.Tracer { return otel.Tracer("github.com/wishlist/identity") }

// parseLevel converts a string to slog.Level.
func parseLevel(s string) slog.Level {
	switch strings.ToLower(s) {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// HTTPAttrs are the standard attributes attached to a request span.
func HTTPAttrs(method, route string, status int) []attribute.KeyValue {
	return []attribute.KeyValue{
		attribute.String("http.method", method),
		attribute.String("http.route", route),
		attribute.Int("http.status_code", status),
	}
}
