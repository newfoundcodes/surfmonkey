// Package telemetry sets up OpenTelemetry tracing for the server: a tracer
// provider with an OTLP (HTTP or gRPC), stdout or no exporter, W3C trace
// context propagation, and small helpers the API and browser packages use
// to open spans and read the current trace id.
package telemetry

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/exporters/stdout/stdouttrace"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
)

// Options configure Setup; they mirror telemetry.tracing in the config.
type Options struct {
	// Exporter is otlp (HTTP/protobuf, the default), otlp-grpc, stdout or none.
	Exporter string
	// Endpoint is the collector address: host:port, or a URL for otlp
	// (https://collector:4318/v1/traces). Empty uses the exporter's own
	// default and the OTEL_EXPORTER_OTLP_* environment variables.
	Endpoint string
	// Insecure sends OTLP without TLS.
	Insecure bool
	// Headers are added to every export request (authentication).
	Headers map[string]string
	// SampleRatio is the fraction of new traces recorded (parent decisions
	// are honoured); 1 records everything.
	SampleRatio float64
	// ServiceName and ServiceVersion name the resource; InstanceID is the
	// node name; Attributes adds resource attributes.
	ServiceName    string
	ServiceVersion string
	InstanceID     string
	Attributes     map[string]string
	// Timeout bounds one export batch.
	Timeout time.Duration
}

// Provider is the configured tracer provider.
type Provider struct {
	tp       *sdktrace.TracerProvider
	exporter string
	endpoint string
}

// instrumentation names, one per subsystem.
const (
	ScopeAPI     = "github.com/newfoundcodes/surfmonkey/internal/api"
	ScopeBrowser = "github.com/newfoundcodes/surfmonkey/internal/browser"
	ScopeJobs    = "github.com/newfoundcodes/surfmonkey/internal/jobs"
)

// Setup installs a global tracer provider and propagator. With Exporter
// "none" (or an empty exporter) it installs propagation only, so incoming
// trace ids still reach logs and responses without any export.
func Setup(ctx context.Context, o Options, log *slog.Logger) (*Provider, error) {
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		if log != nil {
			log.Warn("telemetry export error", "error", err)
		}
	}))
	exporter := strings.ToLower(strings.TrimSpace(o.Exporter))
	if exporter == "" || exporter == "none" {
		return &Provider{exporter: "none"}, nil
	}
	attrs := []attribute.KeyValue{semconv.ServiceName(firstNonEmpty(o.ServiceName, "surfmonkey"))}
	if o.ServiceVersion != "" {
		attrs = append(attrs, semconv.ServiceVersion(o.ServiceVersion))
	}
	if o.InstanceID != "" {
		attrs = append(attrs, semconv.ServiceInstanceID(o.InstanceID))
	}
	if host, err := os.Hostname(); err == nil && host != "" {
		attrs = append(attrs, semconv.HostName(host))
	}
	for k, v := range o.Attributes {
		attrs = append(attrs, attribute.String(k, v))
	}
	res, err := resource.Merge(resource.Default(), resource.NewWithAttributes(semconv.SchemaURL, attrs...))
	if err != nil {
		return nil, fmt.Errorf("telemetry resource: %w", err)
	}
	var exp sdktrace.SpanExporter
	timeout := o.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	switch exporter {
	case "otlp", "otlp-http", "otlphttp", "http":
		opts := []otlptracehttp.Option{otlptracehttp.WithTimeout(timeout)}
		if ep := strings.TrimSpace(o.Endpoint); ep != "" {
			if strings.Contains(ep, "://") {
				opts = append(opts, otlptracehttp.WithEndpointURL(ep))
			} else {
				opts = append(opts, otlptracehttp.WithEndpoint(ep))
			}
		}
		if o.Insecure {
			opts = append(opts, otlptracehttp.WithInsecure())
		}
		if len(o.Headers) > 0 {
			opts = append(opts, otlptracehttp.WithHeaders(o.Headers))
		}
		exp, err = otlptracehttp.New(ctx, opts...)
	case "otlp-grpc", "otlpgrpc", "grpc":
		opts := []otlptracegrpc.Option{otlptracegrpc.WithTimeout(timeout)}
		if ep := strings.TrimSpace(o.Endpoint); ep != "" {
			if strings.Contains(ep, "://") {
				opts = append(opts, otlptracegrpc.WithEndpointURL(ep))
			} else {
				opts = append(opts, otlptracegrpc.WithEndpoint(ep))
			}
		}
		if o.Insecure {
			opts = append(opts, otlptracegrpc.WithInsecure())
		}
		if len(o.Headers) > 0 {
			opts = append(opts, otlptracegrpc.WithHeaders(o.Headers))
		}
		exp, err = otlptracegrpc.New(ctx, opts...)
	case "stdout":
		exp, err = stdouttrace.New(stdouttrace.WithWriter(os.Stderr))
	default:
		return nil, fmt.Errorf("telemetry.tracing.exporter: unknown exporter %q (otlp, otlp-grpc, stdout, none)", o.Exporter)
	}
	if err != nil {
		return nil, fmt.Errorf("telemetry exporter: %w", err)
	}
	ratio := o.SampleRatio
	if ratio <= 0 || ratio > 1 {
		ratio = 1
	}
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(ratio))),
		sdktrace.WithBatcher(exp, sdktrace.WithBatchTimeout(2*time.Second)),
	)
	otel.SetTracerProvider(tp)
	return &Provider{tp: tp, exporter: exporter, endpoint: o.Endpoint}, nil
}

// Enabled reports whether spans are exported.
func (p *Provider) Enabled() bool { return p != nil && p.tp != nil }

// Exporter names the configured exporter (none when tracing is off).
func (p *Provider) Exporter() string {
	if p == nil {
		return "none"
	}
	return p.exporter
}

// Shutdown flushes and stops the exporter.
func (p *Provider) Shutdown(ctx context.Context) error {
	if p == nil || p.tp == nil {
		return nil
	}
	err := p.tp.Shutdown(ctx)
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return nil
	}
	return err
}

// Tracer returns a tracer for an instrumentation scope; it is a no-op until
// Setup installed a provider.
func Tracer(scope string) trace.Tracer { return otel.Tracer(scope) }

// Start opens an internal span under ctx.
func Start(ctx context.Context, scope, name string, attrs ...attribute.KeyValue) (context.Context, trace.Span) {
	return Tracer(scope).Start(ctx, name, trace.WithAttributes(attrs...))
}

// StartKind opens a span of a given kind (server, client, consumer, ...).
func StartKind(ctx context.Context, scope, name string, kind trace.SpanKind, attrs ...attribute.KeyValue) (context.Context, trace.Span) {
	return Tracer(scope).Start(ctx, name, trace.WithSpanKind(kind), trace.WithAttributes(attrs...))
}

// End finishes a span, recording err when set.
func End(span trace.Span, err error) {
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	span.End()
}

// TraceID returns the hex trace id of the span in ctx, or "" when there is
// no recording or propagated span.
func TraceID(ctx context.Context) string {
	sc := trace.SpanContextFromContext(ctx)
	if !sc.HasTraceID() {
		return ""
	}
	return sc.TraceID().String()
}

// SpanID returns the hex span id of the span in ctx.
func SpanID(ctx context.Context) string {
	sc := trace.SpanContextFromContext(ctx)
	if !sc.HasSpanID() {
		return ""
	}
	return sc.SpanID().String()
}

// Extract reads W3C trace context (traceparent, tracestate, baggage) from a
// carrier into ctx.
func Extract(ctx context.Context, carrier propagation.TextMapCarrier) context.Context {
	return otel.GetTextMapPropagator().Extract(ctx, carrier)
}

// Inject writes the span in ctx as W3C trace context into a carrier.
func Inject(ctx context.Context, carrier propagation.TextMapCarrier) {
	otel.GetTextMapPropagator().Inject(ctx, carrier)
}

// Traceparent renders the span in ctx as a traceparent header value, or ""
// when there is none.
func Traceparent(ctx context.Context) string {
	mc := propagation.MapCarrier{}
	Inject(ctx, mc)
	return mc.Get("traceparent")
}

// ContextWithTraceparent returns ctx carrying the remote span described by a
// traceparent value (as stored with a job), or ctx unchanged when invalid.
func ContextWithTraceparent(ctx context.Context, traceparent string) context.Context {
	if traceparent == "" {
		return ctx
	}
	return Extract(ctx, propagation.MapCarrier{"traceparent": traceparent})
}

// SafeURL strips userinfo from a URL for span attributes.
func SafeURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	u.User = nil
	return u.String()
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
