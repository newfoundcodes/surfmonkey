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
	fs, bind := newFlagSet("proxy", stderr)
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
	bind.String(&listen, "listen")
	bind.Var(&nodes, "node")
	bind.Duration(&healthInterval, "health-interval")
	bind.Duration(&timeout, "timeout")
	bind.String(&cookie, "affinity-cookie")
	bind.Int64(&bodyLimit, "retry-body-limit")
	bind.String(&tlsCert, "tls-cert")
	bind.String(&tlsKey, "tls-key")
	bind.String(&logLevel, "log-level")
	bind.String(&logFormat, "log-format")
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
		fmt.Fprint(stderr, "proxy: at least one --node is required\n\n"+helpText(lookupCommand("proxy"), nil))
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
