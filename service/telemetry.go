package service

// CPU/memory/GPU usage and power for the status (#188, #199). The sampler reads
// telemetry.enabled on every tick, so a save turns it on or off without a
// restart; while off it holds no counter open and the status reports
// nulls. The readers are service/telemetry.

import "github.com/Protomothis/smartthings-pc-control/service/telemetry"

// telemetrySampler is the service's sampler; status builds copy its
// newest reading (sources.telemetry).
var telemetrySampler = telemetry.New(func() bool { return getConfig().Telemetry.Enabled })

// startTelemetry samples until stop closes. startupHooks calls it.
func startTelemetry(stop <-chan struct{}) { go telemetrySampler.Run(stop) }
