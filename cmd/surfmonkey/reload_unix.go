//go:build !windows

package main

import (
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/newfoundcodes/surfmonkey/internal/api"
)

// watchReload reloads keys and scripts on SIGHUP until the returned function
// is called.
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
				resp, err := srv.Reload()
				if err != nil {
					log.Error("reload failed", "error", err)
					continue
				}
				log.Info("reloaded on SIGHUP", "keys", resp.Keys, "scripts", resp.Scripts, "config", resp.Config)
			}
		}
	}()
	return func() {
		signal.Stop(ch)
		close(done)
	}
}
