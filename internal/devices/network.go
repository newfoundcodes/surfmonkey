package devices

import "strings"

// NetworkPreset is a named network throttling profile.
type NetworkPreset struct {
	Name               string  `json:"name" doc:"Preset name." example:"slow-3g"`
	Description        string  `json:"description" doc:"Human readable description."`
	LatencyMs          float64 `json:"latencyMs" doc:"Round trip latency in milliseconds."`
	DownloadThroughput float64 `json:"downloadThroughput" doc:"Download throughput in bytes per second (-1 = unlimited)."`
	UploadThroughput   float64 `json:"uploadThroughput" doc:"Upload throughput in bytes per second (-1 = unlimited)."`
	ConnectionType     string  `json:"connectionType,omitempty" doc:"Connection type reported to the page."`
	Offline            bool    `json:"offline" doc:"Network is disconnected."`
}

const kbps = 1024 / 8

var networkPresets = []NetworkPreset{
	{Name: "offline", Description: "No connectivity.", Offline: true, DownloadThroughput: 0, UploadThroughput: 0, ConnectionType: "none"},
	{Name: "gprs", Description: "GPRS 50 kbps / 20 kbps, 500 ms latency.", LatencyMs: 500, DownloadThroughput: 50 * kbps, UploadThroughput: 20 * kbps, ConnectionType: "cellular2g"},
	{Name: "regular-2g", Description: "Regular 2G 250 kbps / 50 kbps, 300 ms latency.", LatencyMs: 300, DownloadThroughput: 250 * kbps, UploadThroughput: 50 * kbps, ConnectionType: "cellular2g"},
	{Name: "good-2g", Description: "Good 2G 450 kbps / 150 kbps, 150 ms latency.", LatencyMs: 150, DownloadThroughput: 450 * kbps, UploadThroughput: 150 * kbps, ConnectionType: "cellular2g"},
	{Name: "slow-3g", Description: "Slow 3G 400 kbps / 400 kbps, 2000 ms latency (DevTools profile).", LatencyMs: 2000, DownloadThroughput: 500 * kbps, UploadThroughput: 500 * kbps, ConnectionType: "cellular3g"},
	{Name: "regular-3g", Description: "Regular 3G 750 kbps / 250 kbps, 100 ms latency.", LatencyMs: 100, DownloadThroughput: 750 * kbps, UploadThroughput: 250 * kbps, ConnectionType: "cellular3g"},
	{Name: "fast-3g", Description: "Fast 3G 1.6 Mbps / 750 kbps, 562 ms latency (DevTools profile).", LatencyMs: 562.5, DownloadThroughput: 1.6 * 1024 * kbps, UploadThroughput: 750 * kbps, ConnectionType: "cellular3g"},
	{Name: "regular-4g", Description: "Regular 4G 4 Mbps / 3 Mbps, 20 ms latency.", LatencyMs: 20, DownloadThroughput: 4 * 1024 * kbps, UploadThroughput: 3 * 1024 * kbps, ConnectionType: "cellular4g"},
	{Name: "lte", Description: "LTE 12 Mbps / 12 Mbps, 70 ms latency.", LatencyMs: 70, DownloadThroughput: 12 * 1024 * kbps, UploadThroughput: 12 * 1024 * kbps, ConnectionType: "cellular4g"},
	{Name: "dsl", Description: "DSL 2 Mbps / 1 Mbps, 5 ms latency.", LatencyMs: 5, DownloadThroughput: 2 * 1024 * kbps, UploadThroughput: 1024 * kbps, ConnectionType: "other"},
	{Name: "cable", Description: "Cable 30 Mbps / 10 Mbps, 10 ms latency.", LatencyMs: 10, DownloadThroughput: 30 * 1024 * kbps, UploadThroughput: 10 * 1024 * kbps, ConnectionType: "ethernet"},
	{Name: "wifi", Description: "WiFi 30 Mbps / 15 Mbps, 2 ms latency.", LatencyMs: 2, DownloadThroughput: 30 * 1024 * kbps, UploadThroughput: 15 * 1024 * kbps, ConnectionType: "wifi"},
	{Name: "fiber", Description: "Fiber 1 Gbps symmetric, 1 ms latency.", LatencyMs: 1, DownloadThroughput: 1024 * 1024 * kbps, UploadThroughput: 1024 * 1024 * kbps, ConnectionType: "ethernet"},
	{Name: "satellite", Description: "Satellite 10 Mbps / 2 Mbps, 600 ms latency.", LatencyMs: 600, DownloadThroughput: 10 * 1024 * kbps, UploadThroughput: 2 * 1024 * kbps, ConnectionType: "other"},
	{Name: "none", Description: "Disable throttling.", LatencyMs: 0, DownloadThroughput: -1, UploadThroughput: -1},
}

// NetworkPresets returns every preset.
func NetworkPresets() []NetworkPreset { return append([]NetworkPreset{}, networkPresets...) }

// LookupNetworkPreset finds a preset by name.
func LookupNetworkPreset(name string) (NetworkPreset, bool) {
	n := strings.ToLower(strings.TrimSpace(name))
	n = strings.ReplaceAll(n, " ", "-")
	n = strings.ReplaceAll(n, "_", "-")
	for _, p := range networkPresets {
		if p.Name == n {
			return p, true
		}
	}
	return NetworkPreset{}, false
}
