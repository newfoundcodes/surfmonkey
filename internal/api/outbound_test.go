package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/urlpolicy"
)

// The connections that the server opens by itself (webhooks and the templates of a PDF) are judged by the URL
// policy where they are opened, and a reload that changes the policy ends the ones that were judged under the old rules.

func TestAReloadThatChangesTheURLPolicyStartsTheGuardedConnectionsOver(t *testing.T) {
	f := newReloadFixture(t, false)
	pool := f.srv.engine.Outbound()
	if got := pool.Stats().Resets; got != 0 {
		t.Fatalf("%d resets before any reload", got)
	}

	// A reload that leaves the policy alone leaves the connections alone.
	f.set(func(c *config.Config) { c.Limits.MaxBatchSize = 3 }, nil)
	if resp := f.reload("", 200); len(resp.Applied) == 0 {
		t.Fatal("the reload applied nothing, so it says nothing about the connections")
	}
	if got := pool.Stats().Resets; got != 0 {
		t.Fatalf("a reload of the limits reset the connections (%d)", got)
	}

	f.set(func(c *config.Config) { c.Limits.MaxBatchSize = 3; c.Security.URLPolicy.BlockPrivateNetworks = true }, nil)
	f.reload("", 200)
	if got := pool.Stats().Resets; got != 1 {
		t.Fatalf("a reload that blocks the private networks reset the connections %d times, want 1", got)
	}

	// The same file again has nothing to apply.
	f.reload("", 200)
	if got := pool.Stats().Resets; got != 1 {
		t.Fatalf("a reload with nothing to apply reset the connections again (%d)", got)
	}

	// A dry run changes nothing.
	f.set(func(c *config.Config) { c.Security.URLPolicy.DeniedHosts = []string{"x.example"} }, nil)
	f.reload("?dryRun=true", 200)
	if got := pool.Stats().Resets; got != 1 {
		t.Fatalf("a dry run reset the connections (%d)", got)
	}
}

func TestWebhooksAreCarriedByTheGuardedConnectionsUnlessTheOperatorListedTheHosts(t *testing.T) {
	var asked atomic.Int64
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer hook.Close()
	f := newReloadFixture(t, false)
	// The receiver is on the loopback, and the policy does not let the server connect there.
	f.srv.policy.Update(config.URLPolicyConfig{BlockPrivateNetworks: true, AllowedSchemes: []string{"http", "https"}})
	send := func(jobs config.JobsConfig) error {
		req, _ := http.NewRequest(http.MethodPost, hook.URL, strings.NewReader("{}"))
		resp, err := (&http.Client{Transport: f.srv.callbackTransport(jobs), Timeout: 5 * time.Second}).Do(req)
		if err == nil {
			_ = resp.Body.Close()
		}
		return err
	}

	err := send(config.JobsConfig{})
	var denied *urlpolicy.DeniedError
	if !errors.As(err, &denied) || denied.Kind != "private_network" {
		t.Fatalf("a webhook to the loopback, with no list of hosts, ended in %v", err)
	}
	if asked.Load() != 0 {
		t.Fatalf("the receiver was asked %d times through a connection that the policy refused", asked.Load())
	}

	// The operator named the host: the connection goes where the name leads.
	if err := send(config.JobsConfig{AllowedCallbacks: []string{"127.0.0.1"}}); err != nil {
		t.Fatalf("a webhook to a host that the operator listed: %v", err)
	}
	if asked.Load() != 1 {
		t.Fatalf("the receiver was asked %d times, want 1", asked.Load())
	}
}

// A webhook was judged when its job was submitted, and the job may run much later. The connection is judged again
// when it is made, so a policy that was tightened in between holds for the delivery too.
func TestAWebhookIsJudgedWhenItIsDeliveredAndNotOnlyWhenItsJobIsSubmitted(t *testing.T) {
	for _, tc := range []struct {
		name      string
		listed    bool
		delivered bool
	}{
		{"with no list of hosts the policy that holds then decides", false, false},
		{"a host that the operator listed is trusted", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var asked atomic.Int64
			hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				asked.Add(1)
				w.WriteHeader(http.StatusNoContent)
			}))
			defer hook.Close()
			h := startAPIWith(t, func(c *config.Config) {
				c.Jobs.CallbackRetries = 0
				if tc.listed {
					c.Jobs.AllowedCallbacks = []string{"127.0.0.1"}
				}
			})
			start := time.Now().Add(1500 * time.Millisecond).UTC().Format(time.RFC3339Nano)
			job := h.json("POST", "/api/v1/jobs", map[string]any{"type": "metadata", "request": map[string]any{"url": h.site + "/"}, "callbackUrl": hook.URL, "notBefore": start}, 202)

			// The loopback was fine when the job was submitted. It is not any longer.
			tightened := h.srv.policy.Config()
			tightened.AllowLocalhost = false
			h.srv.policy.Update(tightened)

			var cb map[string]any
			deadline := time.Now().Add(30 * time.Second)
			for time.Now().Before(deadline) {
				got := h.json("GET", "/api/v1/jobs/"+job["id"].(string), nil, 200)
				if c, ok := got["callback"].(map[string]any); ok && c["attempts"].(float64) >= 1 {
					cb = c
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			if cb == nil {
				t.Fatal("the webhook was never attempted")
			}
			if cb["delivered"] != tc.delivered {
				t.Fatalf("delivered %v, want %v: %v", cb["delivered"], tc.delivered, cb)
			}
			if !tc.delivered {
				if msg, _ := cb["lastError"].(string); !strings.Contains(msg, "loopback") {
					t.Fatalf("the delivery failed for another reason than the policy: %v", cb)
				}
				if asked.Load() != 0 {
					t.Fatalf("the receiver was asked %d times", asked.Load())
				}
			}
		})
	}
}
