package telemetry

import (
	"context"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

func TestSetupAndPropagation(t *testing.T) {
	ctx := context.Background()
	// No exporter: propagation only.
	p, err := Setup(ctx, Options{Exporter: "none"}, nil)
	if err != nil || p.Enabled() || p.Exporter() != "none" {
		t.Fatalf("none: %v %v", p, err)
	}
	const tp = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"
	c := ContextWithTraceparent(ctx, tp)
	if TraceID(c) != "0af7651916cd43dd8448eb211c80319c" || SpanID(c) != "b7ad6b7169203331" {
		t.Fatalf("extract: %s %s", TraceID(c), SpanID(c))
	}
	if got := Traceparent(c); got != tp {
		t.Fatalf("inject: %q", got)
	}
	mc := propagation.MapCarrier{}
	Inject(c, mc)
	if mc.Get("traceparent") != tp {
		t.Fatalf("carrier: %v", mc)
	}
	if TraceID(ctx) != "" || Traceparent(ctx) != "" || ContextWithTraceparent(ctx, "") != ctx {
		t.Fatal("empty context should carry nothing")
	}
	// A real provider with the stdout exporter records spans.
	p, err = Setup(ctx, Options{Exporter: "stdout", ServiceName: "test", SampleRatio: 1, InstanceID: "n1", Attributes: map[string]string{"deployment.environment": "test"}}, nil)
	if err != nil || !p.Enabled() || p.Exporter() != "stdout" {
		t.Fatalf("stdout: %v %v", p, err)
	}
	sctx, span := StartKind(ctx, ScopeAPI, "test.span", trace.SpanKindServer)
	if !span.IsRecording() || TraceID(sctx) == "" {
		t.Fatal("span not recording")
	}
	End(span, context.DeadlineExceeded)
	if err := p.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	// Unknown exporters are refused.
	if _, err := Setup(ctx, Options{Exporter: "jaeger"}, nil); err == nil || !strings.Contains(err.Error(), "unknown exporter") {
		t.Fatalf("unknown exporter: %v", err)
	}
	// OTLP exporters build without a collector (connection is lazy).
	for _, exp := range []string{"otlp", "otlp-grpc"} {
		p, err := Setup(ctx, Options{Exporter: exp, Endpoint: "127.0.0.1:1", Insecure: true, Headers: map[string]string{"authorization": "x"}}, nil)
		if err != nil || !p.Enabled() {
			t.Fatalf("%s: %v", exp, err)
		}
		_ = p.Shutdown(ctx)
	}
	p, err = Setup(ctx, Options{Exporter: "otlp", Endpoint: "https://otel.example.invalid:4318/v1/traces"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = p.Shutdown(ctx)
	if SafeURL("https://user:pw@example.com/a?b=c") != "https://example.com/a?b=c" {
		t.Fatal("SafeURL")
	}
}
