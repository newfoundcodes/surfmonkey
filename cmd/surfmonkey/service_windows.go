//go:build windows

package main

import (
	"context"
	"log/slog"
	"time"

	"golang.org/x/sys/windows/svc"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// isWindowsService reports whether the process was started by the service
// control manager.
func isWindowsService() bool {
	inService, err := svc.IsWindowsService()
	return err == nil && inService
}

type service struct {
	cfg        *config.Config
	configPath string
	log        *slog.Logger
	env        serveEnv
	exit       int
}

// Execute implements svc.Handler.
func (s *service) Execute(args []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	// A parameter change (sc control Surfmonkey paramchange) reloads the
	// configuration, the Windows counterpart of SIGHUP.
	const accepted = svc.AcceptStop | svc.AcceptShutdown | svc.AcceptParamChange
	status <- svc.Status{State: svc.StartPending}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- serve(ctx, s.cfg, s.configPath, s.log, s.env) }()
	status <- svc.Status{State: svc.Running, Accepts: accepted}
	for {
		select {
		case code := <-done:
			cancel()
			status <- svc.Status{State: svc.StopPending}
			s.exit = code
			return false, uint32(code)
		case req := <-requests:
			switch req.Cmd {
			case svc.Interrogate:
				status <- req.CurrentStatus
			case svc.ParamChange:
				requestReload()
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				cancel()
				select {
				case code := <-done:
					s.exit = code
				case <-time.After(s.cfg.Server.ShutdownTimeout.Std() + 10*time.Second):
				}
				return false, 0
			}
		}
	}
}

// runWindowsService runs the server under the service control manager.
func runWindowsService(cfg *config.Config, configPath string, log *slog.Logger, env serveEnv) int {
	s := &service{cfg: cfg, configPath: configPath, log: log, env: env}
	if err := svc.Run("Surfmonkey", s); err != nil {
		log.Error("service failed", "error", err)
		return 1
	}
	return s.exit
}
