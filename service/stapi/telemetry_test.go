package stapi

import (
	"slices"
	"testing"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
	"github.com/Protomothis/smartthings-pc-control/service/status"
)

// The telemetry block follows telemetry.enabled, and the feature follows
// the figures (#188).
func TestStatusTelemetry(t *testing.T) {
	watts := 85.3
	cases := []struct {
		name        string
		enabled     bool
		reading     status.Telemetry
		wantFeature bool
		wantWatts   bool
	}{
		{"on with a figure", true, status.Telemetry{GPUWatts: &watts, WattsReadable: true, GPUReadable: true}, true, true},
		{"on, nothing read", true, status.Telemetry{}, false, false},
		{"off hides the figures", false, status.Telemetry{GPUWatts: &watts, WattsReadable: true, GPUReadable: true}, false, false},
	}
	for _, c := range cases {
		cfg := config.Default().WithDefaults()
		cfg.Telemetry.Enabled = c.enabled
		s := newTestServer(t, cfg)
		s.d.Status = fakeSource{tel: c.reading}
		st := s.BuildStatus(cfg)
		if st.Telemetry.Enabled != c.enabled {
			t.Errorf("%s: enabled = %v", c.name, st.Telemetry.Enabled)
		}
		if got := slices.Contains(st.Features, "telemetry"); got != c.wantFeature {
			t.Errorf("%s: features %v", c.name, st.Features)
		}
		if got := st.Telemetry.GPUWatts != nil; got != c.wantWatts {
			t.Errorf("%s: gpu_watts %v", c.name, st.Telemetry.GPUWatts)
		}
		// #194: the power and GPU flags ride along, and go with the block
		// when off.
		if st.Telemetry.WattsReadable != c.wantWatts || st.Telemetry.GPUReadable != c.wantWatts {
			t.Errorf("%s: watts_readable %v gpu_readable %v", c.name,
				st.Telemetry.WattsReadable, st.Telemetry.GPUReadable)
		}
		if st.Telemetry.CPUPercent != nil || st.Telemetry.CPUWatts != nil {
			t.Errorf("%s: figures nobody read: %+v", c.name, st.Telemetry)
		}
	}
}
