package api

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/newfoundcodes/surfmonkey/internal/openapi"
	"github.com/newfoundcodes/surfmonkey/internal/telemetry"
)

// Tracing: one server span per request, named after the operation, with
// child spans for the slot wait, the browser work (navigate, capture, steps:
// opened by the browser package) and jobs. Incoming W3C trace context is
// honoured; the response carries the trace id in traceparent and
// X-Trace-ID so a client can quote it, and problem documents include it.

// traceRequest starts the server span and returns the request with the span
// in its context plus the function that ends it.
func (s *Server) traceRequest(w http.ResponseWriter, r *http.Request, reqID string) (*http.Request, func(status int, bytes int64)) {
	ctx := telemetry.Extract(r.Context(), propagation.HeaderCarrier(r.Header))
	name := r.Method + " " + r.URL.Path
	if r.Pattern != "" {
		name = r.Pattern
	}
	ctx, span := telemetry.StartKind(ctx, telemetry.ScopeAPI, name, trace.SpanKindServer,
		semconv.HTTPRequestMethodKey.String(r.Method),
		semconv.URLPath(r.URL.Path),
		semconv.ClientAddress(s.clientIP(r)),
		attribute.String("surfmonkey.request_id", reqID),
		attribute.String("surfmonkey.node", s.node),
	)
	if ua := r.UserAgent(); ua != "" {
		span.SetAttributes(semconv.UserAgentOriginal(ua))
	}
	if sc := span.SpanContext(); sc.HasTraceID() {
		w.Header().Set("X-Trace-ID", sc.TraceID().String())
		telemetry.Inject(ctx, propagation.HeaderCarrier(w.Header()))
	}
	return r.WithContext(ctx), func(status int, bytes int64) {
		span.SetAttributes(semconv.HTTPResponseStatusCode(status), attribute.Int64("http.response.body.size", bytes))
		if status >= 500 {
			span.SetStatus(codes.Error, http.StatusText(status))
		}
		span.End()
	}
}

// annotateSpan records the operation and the caller on the server span once
// routing and authentication are done.
func (c *Ctx) annotateSpan(op openapi.Op) {
	span := trace.SpanFromContext(c.R.Context())
	if !span.IsRecording() {
		return
	}
	if op.ID != "" {
		span.SetName(op.ID)
		span.SetAttributes(attribute.String("surfmonkey.operation", op.ID))
	}
	if c.Ident != nil {
		span.SetAttributes(attribute.String("surfmonkey.caller", c.Ident.ID), attribute.String("surfmonkey.caller.kind", c.Ident.Kind))
		if c.Ident.Tenant != "" {
			span.SetAttributes(attribute.String("surfmonkey.tenant", c.Ident.Tenant))
		}
	}
}

// spanEvent adds an event with attributes to the current span.
func spanEvent(ctx context.Context, name string, attrs ...attribute.KeyValue) {
	trace.SpanFromContext(ctx).AddEvent(name, trace.WithAttributes(attrs...))
}

// traceSlotWait wraps a slot acquisition in a span and records the wait.
func traceSlotWait(ctx context.Context, client string) (context.Context, func(err error, waited time.Duration)) {
	ctx, span := telemetry.Start(ctx, telemetry.ScopeAPI, "slot.wait", attribute.String("surfmonkey.client", client))
	return ctx, func(err error, waited time.Duration) {
		span.SetAttributes(attribute.Int64("surfmonkey.slot.wait_ms", waited.Milliseconds()))
		telemetry.End(span, err)
	}
}

// traceIDOf returns the trace id of a request for logs and problems.
func traceIDOf(r *http.Request) string {
	if r == nil {
		return ""
	}
	return telemetry.TraceID(r.Context())
}

// durationAttr renders a duration in milliseconds for span attributes.
func durationAttr(key string, d time.Duration) attribute.KeyValue {
	return attribute.String(key, strconv.FormatInt(d.Milliseconds(), 10)+"ms")
}
