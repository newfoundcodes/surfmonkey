package browser

import (
	"context"
	"errors"
	"testing"
)

// A page that someone closed while an operation ran on it is a conflict with that request. Only a browser
// that is gone, or a renderer that crashed, is the browser being unavailable.
func TestAPageClosedDuringAnOperationIsNotABrowserOutage(t *testing.T) {
	cases := []struct {
		name    string
		reason  string
		healthy bool
		want    string
	}{
		{"closed by the client", "closed by client", true, CodeSessionClosed},
		{"closed with its session", "session idle timeout", true, CodeSessionClosed},
		{"the renderer crashed", "renderer crashed", true, CodeBrowserUnavailable},
		{"the browser process exited", "browser process exited", true, CodeBrowserUnavailable},
		{"closed, but the browser is unhealthy", "closed by client", false, CodeBrowserUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			inst := &Instance{}
			inst.healthy.Store(tc.healthy)
			p := &Page{inst: inst, ctx: context.Background()}
			p.dead.Store(true)
			p.deadMsg = tc.reason
			err := p.classify(context.Background(), context.Background(), 0, context.Canceled)
			var be *Error
			if !errors.As(err, &be) || be.Code != tc.want {
				t.Fatalf("got %v, want code %s", err, tc.want)
			}
		})
	}
}
