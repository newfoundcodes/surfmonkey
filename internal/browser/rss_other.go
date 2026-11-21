//go:build !linux

package browser

// processTreeRSS is only implemented on Linux; other platforms report 0 so
// memory based recycling stays inactive.
func processTreeRSS(pid int) int64 { return 0 }

// processTreeStats is only implemented on Linux.
func processTreeStats(pid int) (int64, float64) { return 0, 0 }
