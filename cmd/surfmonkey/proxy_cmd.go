package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/proxy"
)

const proxyUsage = `Usage: surfmonkey proxy --node URL [--node URL ...] [flags]

Front a few Surfmonkey nodes with one address. Sessions and jobs are routed to
the node that holds them (learned from creation responses, or found by asking
the nodes), everything else is spread over the ready nodes, and a node that is
draining or out of resources is skipped.

Flags:
  --listen ADDR              Address to listen on (default 127.0.0.1:8080)
  --node URL                 A node base URL, repeatable; "name=URL" fixes the
                             name. Also SURFMONKEY_PROXY_NODES (comma separated).
  --health-interval DUR      How often /readyz of every node is checked (5s)
  --timeout DUR              Health check, probe and connect timeout (3s)
  --affinity-cookie NAME     Route requests carrying this cookie (the nodes'
                             server.affinity.cookie) to the node it names
  --retry-body-limit BYTES   Largest request body kept for a replay on another
                             node (4194304)
  --tls-cert FILE            Serve TLS with this certificate (with --tls-key)
  --tls-key FILE
  --log-level LEVEL          debug, info, warn or error (info)
  --log-format FORMAT        text or json (text)

Endpoints of the proxy itself: /_proxy/status (JSON), /_proxy/healthz
(200 while any node is reachable) and /_proxy/readyz (200 while any node is
ready). Send Surfmonkey-Proxy-Node: NAME to pin a request to one node.
`

type stringList []string

func (l *stringList) String() string { return strings.Join(*l, ",") }
func (l *stringList) Set(v string) error {
	for _, part := range strings.Split(v, ",") {
		if part = strings.TrimSpace(part); part != "" {
			*l = append(*l, part)
		}
	}
	return nil
}

func cmdProxy(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("proxy", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, proxyUsage) }
	var (
		listen         string
		nodes          stringList
		healthInterval time.Duration
		timeout        time.Duration
		cookie         string
		bodyLimit      int64
		tlsCert        string
		tlsKey         string
		logLevel       string
		logFormat      string
	)
	fs.StringVar(&listen, "listen", "127.0.0.1:8080", "listen address")
	fs.Var(&nodes, "node", "node base URL (repeatable)")
	fs.DurationVar(&healthInterval, "health-interval", 5*time.Second, "health check interval")
	fs.DurationVar(&timeout, "timeout", 3*time.Second, "health, probe and connect timeout")
	fs.StringVar(&cookie, "affinity-cookie", "", "affinity cookie name")
	fs.Int64Var(&bodyLimit, "retry-body-limit", 4<<20, "largest replayable request body")
	fs.StringVar(&tlsCert, "tls-cert", "", "TLS certificate file")
	fs.StringVar(&tlsKey, "tls-key", "", "TLS key file")
	fs.StringVar(&logLevel, "log-level", "info", "log level")
	fs.StringVar(&logFormat, "log-format", "text", "log format")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if len(nodes) == 0 {
		_ = nodes.Set(os.Getenv("SURFMONKEY_PROXY_NODES"))
	}
	if len(nodes) == 0 {
		fmt.Fprint(stderr, "proxy: at least one --node is required\n\n"+proxyUsage)
		return 2
	}
	if (tlsCert == "") != (tlsKey == "") {
		fmt.Fprintln(stderr, "proxy: --tls-cert and --tls-key go together")
		return 2
	}
	logger, _ := newLogger(config.LoggingConfig{Level: logLevel, Format: logFormat}, stderr)
	log := logger.With("component", "proxy")
	p, err := proxy.New(proxy.Options{Nodes: nodes, HealthInterval: healthInterval, Timeout: timeout, AffinityCookie: cookie, RetryBodyLimit: bodyLimit, Logger: log})
	if err != nil {
		fmt.Fprintf(stderr, "proxy: %v\n", err)
		return 2
	}
	return runProxy(p, listen, tlsCert, tlsKey, log, stdout, stderr)
}

func runProxy(p *proxy.Proxy, listen, tlsCert, tlsKey string, log interface {
	Info(string, ...any)
	Warn(string, ...any)
}, stdout, stderr io.Writer) int {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p.Start(ctx)
	defer p.Stop()
	for _, st := range p.Status().Nodes {
		log.Info("node", "name", st.Name, "url", st.URL, "up", st.Up, "ready", st.Ready, "error", st.LastError)
	}
	srv := &http.Server{Addr: listen, Handler: p, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second}
	errCh := make(chan error, 1)
	go func() {
		var err error
		if tlsCert != "" {
			err = srv.ListenAndServeTLS(tlsCert, tlsKey)
		} else {
			err = srv.ListenAndServe()
		}
		if !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()
	scheme := "http"
	if tlsCert != "" {
		scheme = "https"
	}
	fmt.Fprintf(stdout, "surfmonkey proxy listening on %s://%s in front of %d node(s)\n", scheme, listen, len(p.Nodes()))
	sigCtx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	select {
	case err := <-errCh:
		if err != nil {
			fmt.Fprintf(stderr, "proxy: %v\n", err)
			return 1
		}
		return 0
	case <-sigCtx.Done():
	}
	log.Info("shutting down")
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancelShutdown()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Warn("shutdown", "error", err)
		_ = srv.Close()
	}
	return 0
}
