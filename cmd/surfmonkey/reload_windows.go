//go:build windows

package main

import (
	"log/slog"

	"github.com/newfoundcodes/surfmonkey/internal/api"
)

// windowsReload carries reload requests from the service control manager
// (a parameter change) to the server; Windows has no SIGHUP.
var windowsReload = make(chan struct{}, 1)

// requestReload asks the running server to reload its configuration.
func requestReload() {
	select {
	case windowsReload <- struct{}{}:
	default:
	}
}

// watchReload reloads the configuration on a service parameter change
// (sc control Surfmonkey paramchange) until the returned function is
// called; POST /api/v1/admin/reload does the same.
func watchReload(srv *api.Server, log *slog.Logger) func() {
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-done:
				return
			case <-windowsReload:
				reloadAndLog(srv, log, "service parameter change")
			}
		}
	}()
	return func() { close(done) }
}
