package browser

import (
	"context"
	"errors"
	"testing"
	"time"
)

// A browser records one trace at a time, for all of its tabs. The second tab to ask is in conflict with the
// first, which is a 409 for the caller; the protocol's own error is a 500.
func TestIntegrationOneTraceAtATimeInABrowser(t *testing.T) {
	eng := testEngine(t)
	_, first := newTestPage(t, eng)
	_, second := newTestPage(t, eng)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	if err := first.StartTracing(ctx, TraceOptions{}); err != nil {
		t.Fatalf("the first trace: %v", err)
	}
	err := second.StartTracing(ctx, TraceOptions{})
	var be *Error
	if !errors.As(err, &be) || be.Code != CodeConflict {
		t.Fatalf("a second trace in the same browser should be a conflict, got %v", err)
	}
	// The first trace is still running and can be stopped.
	if _, err := first.StopTracing(ctx); err != nil {
		t.Fatalf("stop the first trace: %v", err)
	}
	// And now the second tab may have its turn.
	if err := second.StartTracing(ctx, TraceOptions{}); err != nil {
		t.Fatalf("a trace after the first ended: %v", err)
	}
	if _, err := second.StopTracing(ctx); err != nil {
		t.Fatalf("stop the second trace: %v", err)
	}
}
