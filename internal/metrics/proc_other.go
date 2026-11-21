//go:build !linux

package metrics

import "runtime"

// On platforms without /proc the process collectors report what the runtime
// knows and zero for the rest.
func processCPUSeconds() float64 { return 0 }
func processRSS() int64 {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return int64(ms.Sys)
}
func processVSZ() int64     { return 0 }
func processOpenFDs() int   { return 0 }
func processMaxFDs() uint64 { return 0 }
