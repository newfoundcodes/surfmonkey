//go:build !windows

package main

import (
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/newfoundcodes/surfmonkey/internal/api"
)

// watchReload reloads the configuration on SIGHUP until the returned
// function is called.
func watchReload(srv *api.Server, log *slog.Logger) func() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGHUP)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-done:
				return
			case <-ch:
				reloadAndLog(srv, log, "SIGHUP")
			}
		}
	}()
	return func() {
		signal.Stop(ch)
		close(done)
	}
}
