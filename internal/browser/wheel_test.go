package browser

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A wheel that moves along one axis only is what a reader of the docs sends ({"type":"wheel","deltaY":-300}), and it
// is the one that Chromium refuses when the other delta is left out of the command.
func TestIntegrationWheelAlongOneAxis(t *testing.T) {
	eng := testEngine(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<html><body style="height:4000px"><script>
window.__wheels = [];
addEventListener('wheel', e => window.__wheels.push([e.deltaX, e.deltaY, e.shiftKey]), { passive: true });
</script></body></html>`)
	}))
	t.Cleanup(srv.Close)
	_, pg := newTestPage(t, eng)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/"}); err != nil {
		t.Fatal(err)
	}

	if _, err := pg.Mouse(ctx, MouseOptions{Type: "wheel", X: 300, Y: 200, DeltaY: -300}); err != nil {
		t.Fatalf("a vertical wheel: %v", err)
	}
	if _, err := pg.Mouse(ctx, MouseOptions{Type: "wheel", X: 300, Y: 200, DeltaX: 40}); err != nil {
		t.Fatalf("a horizontal wheel: %v", err)
	}
	if _, err := pg.Scroll(ctx, ScrollOptions{Wheel: true, DeltaY: 600}); err != nil {
		t.Fatalf("a scroll by wheel: %v", err)
	}
	if _, err := pg.Mouse(ctx, MouseOptions{Type: "wheel", X: 10, Y: 10, DeltaY: 100, Modifiers: []string{"Shift"}}); err != nil {
		t.Fatalf("a wheel with a modifier: %v", err)
	}

	// The browser hands wheel events to the page on its next frame.
	if _, err := pg.WaitFor(ctx, WaitOptions{Function: "window.__wheels.length >= 4", Timeout: 5000}); err != nil {
		t.Fatalf("waiting for the wheel events: %v", err)
	}
	ev, err := pg.Evaluate(ctx, EvaluateOptions{Expression: "JSON.stringify(window.__wheels)"})
	if err != nil {
		t.Fatal(err)
	}
	if want := `"[[0,-300,false],[40,0,false],[0,600,false],[0,100,true]]"`; string(ev.Result) != want {
		t.Fatalf("the page saw wheel events %s, want %s", ev.Result, want)
	}
}
