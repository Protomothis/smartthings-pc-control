package webui

// GET /api/telemetry: the readings behind the page's usage graphs (#193).

import (
	"net/http"
	"strconv"
	"time"

	"github.com/Protomothis/smartthings-pc-control/internal/httpx"
	"github.com/Protomothis/smartthings-pc-control/service/telemetry"
)

// telemetryView is GET /api/telemetry. Samples is empty (never null)
// while telemetry.enabled is off: nothing is sampled then.
type telemetryView struct {
	Enabled      bool              `json:"enabled"`
	EverySeconds int               `json:"every_seconds"`
	Samples      []telemetrySample `json:"samples"`
}

// telemetrySample is one reading: at is Unix milliseconds, each figure a
// number or null as in the status "telemetry" block.
type telemetrySample struct {
	At         int64    `json:"at"`
	CPUPercent *float64 `json:"cpu_percent"`
	GPUPercent *float64 `json:"gpu_percent"`
	MemPercent *float64 `json:"mem_percent"`
	CPUWatts   *float64 `json:"cpu_watts"`
	GPUWatts   *float64 `json:"gpu_watts"`
}

// serveTelemetry serves GET /api/telemetry[?since=<Unix ms>]: the kept
// readings taken after since (all of them without it), oldest first, so
// the page's 5-second poll only fetches what is new.
func (s *Server) serveTelemetry(w http.ResponseWriter, r *http.Request) {
	out := telemetryView{
		Enabled:      s.d.Config().Telemetry.Enabled,
		EverySeconds: int(telemetry.DefaultEvery / time.Second),
		Samples:      []telemetrySample{},
	}
	var since time.Time
	if v := r.URL.Query().Get("since"); v != "" {
		ms, err := strconv.ParseInt(v, 10, 64)
		if err != nil || ms < 0 {
			writeAPIError(w, http.StatusBadRequest, "since must be Unix milliseconds")
			return
		}
		since = time.UnixMilli(ms)
	}
	if out.Enabled && s.d.TelemetryHistory != nil {
		for _, smp := range s.d.TelemetryHistory(since) {
			out.Samples = append(out.Samples, telemetrySample{
				At:         smp.At.UnixMilli(),
				CPUPercent: smp.CPUPercent, GPUPercent: smp.GPUPercent, MemPercent: smp.MemPercent,
				CPUWatts: smp.CPUWatts, GPUWatts: smp.GPUWatts,
			})
		}
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}
