//go:build !linux

package browser

// processTreeRSS is only implemented on Linux; other platforms report 0 so
// memory based recycling stays inactive.
func processTreeRSS(pid int) int64 { return 0 }
