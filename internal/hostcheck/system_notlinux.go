//go:build !linux

package hostcheck

import "context"

// probeUserns is only meaningful on Linux, where Chromium's sandbox uses
// user namespaces.
var probeUserns func(context.Context) error
