package browser

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A tab that is not in front gets no frames from the compositor, and a screenshot of it can wait for ever. A popup takes
// the front from the page that opened it, so both of them are asked for pictures here, over and over, because the wait
// is not every time: in a browser that has the defect, ten captures of a page that is behind another all end well
// about once in a hundred runs.
func TestScreenshotOfATabThatIsBehindAnother(t *testing.T) {
	eng := testEngine(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><body><h1>opener</h1><button id="open" onclick="window.open('/child', 'child')">open</button></body></html>`)
	})
	mux.HandleFunc("/child", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><body><h1 id="h">child</h1></body></html>`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	_, pg := newTestPage(t, eng)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/"}); err != nil {
		t.Fatal(err)
	}
	before := pg.PopupCount()
	if _, err := pg.Click(ctx, ClickOptions{Selector: "#open"}); err != nil {
		t.Fatalf("click: %v", err)
	}
	popup, err := pg.WaitForPopup(ctx, before, 15*time.Second)
	if err != nil {
		t.Fatalf("wait for popup: %v", err)
	}
	if _, err := popup.WaitFor(ctx, WaitOptions{Selector: "#h", State: "visible", Timeout: 10000}); err != nil {
		t.Fatalf("popup content: %v", err)
	}
	for i := 0; i < 12; i++ {
		for name, p := range map[string]*Page{"the popup": popup, "its opener": pg} {
			shot, cancel := context.WithTimeout(ctx, 10*time.Second)
			out, err := p.Screenshot(shot, ScreenshotOptions{})
			cancel()
			if err != nil {
				t.Fatalf("screenshot %d of %s: %v", i, name, err)
			}
			if len(out.Data) == 0 || out.Width == 0 {
				t.Fatalf("screenshot %d of %s is empty: %+v", i, name, out)
			}
		}
	}
}
