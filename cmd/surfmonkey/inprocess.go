package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/api"
	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/urlpolicy"
)

// inProcessServer is a Surfmonkey server that lives inside the command that
// uses it, with no socket: surfmonkey mcp, when it was not given a --url, and
// the one-shot commands (extract, content, har). It is the browser engine and
// the API handler, started when the first request needs them and stopped with
// the process.
//
// It belongs to this process alone. Its data directory is a temporary one,
// its browser profile is a temporary one, and it takes no part in what a
// server on the same machine keeps: no job queue (a shared one included), no
// session snapshots. The URL policy, the limits and the browser settings of
// the configuration apply as they do to a server.
type inProcessServer struct {
	cfg *config.Config
	log *slog.Logger
	// name says what the server is for; it is part of the name of the
	// temporary data directory, which tells somebody who finds one left over
	// which command it came from.
	name string
	// keepKeys makes the server accept the keys that the keys file of the
	// configuration holds, when that file exists, so that a key made for a
	// server on this machine works here too (the agent of surfmonkey mcp is
	// given one). A command that brings a key of its own leaves the file
	// alone.
	keepKeys bool

	mu  sync.Mutex
	h   http.Handler
	srv *api.Server
	dir string
}

// isolated is the configuration of the private server: cfg, with the settings
// that would tie it to other processes switched off and a fresh data
// directory. keepKeys is the setting of the same name of inProcessServer.
func isolated(cfg *config.Config, dir string, keepKeys bool) *config.Config {
	next := *cfg
	// Only the one-shot operations are used: no jobs, whatever their queue.
	next.Jobs.Enabled = false
	next.Sessions.Persistence.Enabled = false
	// Short-lived tokens are for URLs that a client opens later (an event
	// stream, a download); nothing outside this process can use them, and
	// without a secret of their own the server warns that they would not
	// survive a restart.
	next.Security.Tokens.Enabled = false
	// The keys managed through a server's admin API are read from where that
	// server keeps them, when it keeps any, so that a key made for it works.
	// When there is no such file none is made.
	next.Security.KeysFile = ""
	if keysFile := cfg.KeysFilePath(); keepKeys && keysFile != "" {
		if _, err := os.Stat(keysFile); err == nil {
			next.Security.KeysFile = keysFile
		}
	}
	next.DataDir = dir
	next.Browser.UserDataDir = ""
	return &next
}

// handler returns the handler of the private server, starting it the first
// time. A failure to start is returned to the caller and tried again by the
// next one.
func (p *inProcessServer) handler(_ context.Context) (http.Handler, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.h != nil {
		return p.h, nil
	}
	dir, err := os.MkdirTemp("", "surfmonkey-"+p.name+"-")
	if err != nil {
		return nil, fmt.Errorf("cannot create a data directory: %w", err)
	}
	cfg := isolated(p.cfg, dir, p.keepKeys)
	policy := urlpolicy.New(cfg.Security.URLPolicy)
	engine, err := browser.New(browser.Options{Browser: cfg.Browser, Limits: cfg.Limits, Sessions: cfg.Sessions, Logger: p.log, Policy: policy, Egress: cfg.Security.Egress})
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("the browser could not be set up: %w", err)
	}
	// The browser is not tied to the call that happened to need it first.
	startCtx, cancel := context.WithTimeout(context.Background(), cfg.Browser.StartupTimeout.Std()+10*time.Second)
	err = engine.Start(startCtx)
	cancel()
	if err != nil {
		_ = os.RemoveAll(dir)
		if hint := browser.StartHint(err); hint != "" {
			return nil, fmt.Errorf("the browser did not start: %w (%s)", err, hint)
		}
		return nil, fmt.Errorf("the browser did not start: %w", err)
	}
	srv, err := api.New(api.Options{Config: cfg, Engine: engine, Logger: p.log, Policy: policy})
	if err != nil {
		_ = engine.Stop(context.Background())
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("the server could not be set up: %w", err)
	}
	srv.StartBackground()
	p.srv, p.h, p.dir = srv, srv.Handler(), dir
	return p.h, nil
}

// close stops the private server and its browser and removes its data.
func (p *inProcessServer) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.srv != nil {
		timeout := p.cfg.Server.ShutdownTimeout.Std()
		if timeout < 5*time.Second {
			timeout = 5 * time.Second
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		if err := p.srv.Shutdown(ctx); err != nil {
			p.log.Warn("shutdown finished with errors", "error", err)
		}
		cancel()
		p.srv, p.h = nil, nil
	}
	if p.dir != "" {
		_ = os.RemoveAll(p.dir)
		p.dir = ""
	}
}
