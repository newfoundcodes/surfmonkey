package browser

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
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

// A popup that closes itself is ended by the browser, and nothing tells the server except the first command that
// reaches the tab. That command, and every one after it, finds the page closed: a 409, as it is for a page that
// was closed any other way, and not the protocol error of the command that happened to be sent.
func TestACommandThatFindsTheTabGoneClosesThePage(t *testing.T) {
	detached := fmt.Errorf("target ABC: %w: inspected target navigated or closed", chromedp.ErrTargetDetached)
	for name, wrapped := range map[string]error{
		"a command wrapped as a protocol error": WrapError(CodeProtocol, detached, "set viewport"),
		"a command wrapped as an internal one":  WrapError(CodeInternal, detached, "capture screenshot"),
		"the bare error":                        detached,
		"no target at all":                      chromedp.ErrNoTarget,
	} {
		t.Run(name, func(t *testing.T) {
			inst := &Instance{}
			inst.healthy.Store(true)
			p := &Page{inst: inst, ctx: context.Background(), engine: &Engine{}}
			err := p.classify(context.Background(), context.Background(), 0, wrapped)
			var be *Error
			if !errors.As(err, &be) || be.Code != CodeSessionClosed {
				t.Fatalf("got %v, want code %s", err, CodeSessionClosed)
			}
			if !p.Dead() || p.deadReason() != "closed by the page" {
				t.Fatalf("the page is not marked closed: dead=%v reason=%q", p.Dead(), p.deadReason())
			}
			// Everything after it is told at once, without a trip to the browser.
			again := p.Do(context.Background(), 0, func(context.Context) error { t.Fatal("a closed page ran a command"); return nil })
			if !errors.As(again, &be) || be.Code != CodeSessionClosed || !strings.Contains(be.Message, "closed by the page") {
				t.Fatalf("a second command: %v", again)
			}
		})
	}
}

func TestAnUnhealthyBrowserIsNotAPageThatClosed(t *testing.T) {
	inst := &Instance{}
	inst.healthy.Store(false)
	p := &Page{inst: inst, ctx: context.Background(), engine: &Engine{}}
	err := p.classify(context.Background(), context.Background(), 0, fmt.Errorf("target ABC: %w", chromedp.ErrTargetDetached))
	var be *Error
	if !errors.As(err, &be) || be.Code != CodeBrowserUnavailable {
		t.Fatalf("got %v, want %s", err, CodeBrowserUnavailable)
	}
}

func TestWrapErrorSaysThePageIsGoneWhenTheTabIs(t *testing.T) {
	gone := fmt.Errorf("target ABC: %w: inspected target navigated or closed", chromedp.ErrTargetDetached)
	err := WrapError(CodeProtocol, gone, "set viewport")
	if err.Code != CodeSessionClosed || err.Message != "set viewport: the page is no longer available" || !errors.Is(err, chromedp.ErrTargetDetached) {
		t.Fatalf("got %+v", err)
	}
	if other := WrapError(CodeProtocol, errors.New("boom"), "set viewport"); other.Code != CodeProtocol {
		t.Fatalf("an ordinary failure became %s", other.Code)
	}
	if kept := WrapError(CodeTimeout, gone, "wait"); kept.Code != CodeTimeout {
		t.Fatalf("a timeout became %s", kept.Code)
	}
}

// A browser-level command that the browser did not live to answer ends in a canceled context of the instance. The
// client is still there, so it is told that the session is closed: a 499 says that the client went away, and it
// did not.
func TestABrowserCommandThatTheBrowserDidNotAnswerIsTheEndOfTheSession(t *testing.T) {
	gone, end := context.WithCancel(context.Background())
	end()
	alive, stop := context.WithCancel(context.Background())
	defer stop()
	left, leave := context.WithCancel(context.Background())
	leave()

	cases := []struct {
		name     string
		instance context.Context
		request  context.Context
		err      error
		want     string
	}{
		{"the browser exited under the command", gone, context.Background(), context.Canceled, CodeSessionClosed},
		{"the browser exited and the client left", gone, left, context.Canceled, CodeCanceled},
		{"the client left", alive, left, context.Canceled, CodeCanceled},
		{"the browser does not know the method", alive, context.Background(), errors.New("'Nope.nope' wasn't found (-32601)"), CodeNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &Session{inst: &Instance{ctx: tc.instance}}
			var be *Error
			if err := s.rawCallError(tc.request, tc.err); !errors.As(err, &be) || be.Code != tc.want {
				t.Fatalf("got %v, want code %s", err, tc.want)
			}
		})
	}
	if got := (&Error{Code: CodeSessionClosed}).HTTPStatus(); got != 409 {
		t.Fatalf("a closed session is a %d", got)
	}
}
