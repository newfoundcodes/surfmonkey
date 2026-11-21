//go:build !windows

package main

import (
	"context"
	"log/slog"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// isWindowsService reports whether the process runs as a Windows service.
func isWindowsService() bool { return false }

// runWindowsService is a no-op on non-Windows platforms.
func runWindowsService(cfg *config.Config, configPath string, log *slog.Logger, env serveEnv) int {
	return serve(context.Background(), cfg, configPath, log, env)
}
