package telemetry

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeFile(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The Linux reader over a fake /proc and /sys: CPU and RAPL from the second
// tick, amdgpu and nvidia-smi combined.
func TestLinuxReader(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	smiOut, smiErr := "40, 120.5\n", error(nil)
	r := &linuxReader{
		root: root,
		smi:  "/usr/bin/nvidia-smi",
		now:  func() time.Time { return now },
		run: func(context.Context, string, ...string) ([]byte, error) {
			return []byte(smiOut), smiErr
		},
	}
	writeFile(t, root, "proc/stat", "cpu 100 0 100 800 0 0 0 0 0 0\n")
	writeFile(t, root, "proc/meminfo", "MemTotal:       16000000 kB\nMemFree:         2000000 kB\nMemAvailable:    6000000 kB\n")
	zone := "sys/class/powercap/intel-rapl:0/"
	writeFile(t, root, zone+"energy_uj", "262143300000\n")
	writeFile(t, root, zone+"max_energy_range_uj", "262143328850\n")
	writeFile(t, root, "sys/class/powercap/intel-rapl:0:0/energy_uj", "5\n") // sub-zone: ignored
	card := "sys/class/drm/card1/device/"
	writeFile(t, root, card+"gpu_busy_percent", "65\n")
	writeFile(t, root, card+"hwmon/hwmon3/power1_average", "30000000\n")
	writeFile(t, root, "sys/class/drm/card1-DP-1/device/gpu_busy_percent", "99\n") // connector: ignored

	first := r.read()
	if !eq(first.MemPercent, f(62.5)) {
		t.Errorf("first tick memory = %v, want 62.5 (no rate needed)", first.MemPercent)
	}
	if first.CPUPercent != nil || first.CPUWatts != nil {
		t.Errorf("first tick has rates: %+v", first)
	}
	if !eq(first.GPUPercent, f(65)) || !eq(first.GPUWatts, f(150.5)) {
		t.Errorf("first tick GPUs: %v %v", first.GPUPercent, first.GPUWatts)
	}

	now = now.Add(5 * time.Second)
	writeFile(t, root, "proc/stat", "cpu 200 0 200 1400 0 0 0 0 0 0\n")
	// Wrapped: 28 850 µJ to the end of the range plus 171 150 µJ = 0.2 J.
	writeFile(t, root, zone+"energy_uj", "171150\n")
	smiOut = "[N/A], [N/A]\n"
	second := r.read()
	if !eq(second.CPUPercent, f(25)) {
		t.Errorf("cpu = %v, want 25", second.CPUPercent)
	}
	if !eq(second.CPUWatts, f(0.04)) {
		t.Errorf("cpu watts = %v, want 0.04", second.CPUWatts)
	}
	if !eq(second.GPUPercent, f(65)) || !eq(second.GPUWatts, f(30)) {
		t.Errorf("GPUs with nvidia-smi saying N/A: %v %v", second.GPUPercent, second.GPUWatts)
	}

	// Nothing readable: no RAPL (the --user account), no GPU, nvidia-smi
	// failing.
	empty := &linuxReader{root: t.TempDir(), smi: "x", now: time.Now,
		run: func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("exit 9") }}
	if got := empty.read(); got.Any() {
		t.Errorf("empty machine read %+v", got)
	}
}
