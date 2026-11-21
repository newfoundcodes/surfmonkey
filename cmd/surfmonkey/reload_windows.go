//go:build windows

package main

import (
	"log/slog"

	"github.com/newfoundcodes/surfmonkey/internal/api"
)

// watchReload is a no-op on Windows, which has no SIGHUP; use
// POST /api/v1/admin/reload instead.
func watchReload(*api.Server, *slog.Logger) func() { return func() {} }
