//go:build !bundled

package bundled

// Builds without the "bundled" tag carry no browser; the engine falls back to
// a system installation and `surfmonkey browser info` explains the situation.
var (
	archive      []byte
	manifestJSON []byte
)
