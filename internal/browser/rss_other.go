//go:build !linux

package browser

// processTreeStats is only implemented on Linux; other platforms report
// zeros so memory based recycling stays inactive.
func processTreeStats(pid int) (int64, float64) { return 0, 0 }
