package telemetry

// Linux counters (#188):
//
//   - cpu_percent: /proc/stat deltas.
//   - mem_percent: /proc/meminfo, MemTotal less MemAvailable (#199).
//   - cpu_watts: the powercap RAPL package zones
//     (/sys/class/powercap/intel-rapl:N/energy_uj, also how the kernel
//     exposes AMD's RAPL), summed over sockets, wrap-safe with
//     max_energy_range_uj. energy_uj is root-only since Linux 5.10: the
//     service runs as root by default; as the --user account it reads nil.
//   - gpu_percent and gpu_watts: nvidia-smi (looked up once, at the
//     reader's start) for NVIDIA, and amdgpu's sysfs files
//     (device/gpu_busy_percent, hwmon power1_average or power1_input in
//     microwatts). Busiest GPU, summed power (mergeGPUs).

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Protomothis/smartthings-pc-control/service/status"
)

// smiTimeout bounds one nvidia-smi run; it normally answers in well under
// a second.
const smiTimeout = 2 * time.Second

var (
	raplZone = regexp.MustCompile(`^intel-rapl:\d+$`)
	drmCard  = regexp.MustCompile(`^card\d+$`)
)

type linuxReader struct {
	// root is "/" (a test directory in the tests).
	root string
	// smi is nvidia-smi's path, "" without one; run runs it.
	smi string
	run func(ctx context.Context, name string, args ...string) ([]byte, error)
	now func() time.Time

	cpu cpuTracker

	rapl   map[string]uint64 // zone → previous energy_uj
	raplAt time.Time
}

func newPlatformReader() reader {
	r := &linuxReader{root: "/", run: runCommand, now: time.Now}
	if p, err := exec.LookPath("nvidia-smi"); err == nil {
		r.smi = p
	}
	return r
}

func runCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).Output()
}

func (r *linuxReader) path(p string) string { return filepath.Join(r.root, p) }

func (r *linuxReader) read() status.Telemetry {
	var t status.Telemetry
	data, err := os.ReadFile(r.path("proc/stat"))
	var s cpuSample
	if err == nil {
		s, err = parseProcStat(string(data))
	}
	t.CPUPercent = r.cpu.next(s, err == nil)
	if m, err := os.ReadFile(r.path("proc/meminfo")); err == nil {
		t.MemPercent = parseMeminfo(string(m))
	}
	t.CPUWatts = r.raplWatts()
	gs := r.amdGPUs()
	if r.smi != "" {
		gs = append(gs, r.nvidiaGPUs()...)
	}
	t.GPUPercent, t.GPUWatts = mergeGPUs(gs)
	return t
}

func (r *linuxReader) close() {}

// readUint reads a sysfs file holding one unsigned number.
func readUint(path string) (uint64, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	n, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
	return n, err == nil
}

// raplWatts is the package power since the previous tick; nil on the first
// tick, without a readable zone, or when a zone came or went.
func (r *linuxReader) raplWatts() *float64 {
	dirs, _ := filepath.Glob(r.path("sys/class/powercap/intel-rapl:*"))
	now := r.now()
	cur := map[string]uint64{}
	maxes := map[string]uint64{}
	for _, d := range dirs {
		zone := filepath.Base(d)
		if !raplZone.MatchString(zone) {
			continue // a sub-zone (core, uncore, dram) or the mmio twin
		}
		e, ok := readUint(filepath.Join(d, "energy_uj"))
		if !ok {
			continue
		}
		cur[zone] = e
		maxes[zone], _ = readUint(filepath.Join(d, "max_energy_range_uj"))
	}
	prev, prevAt := r.rapl, r.raplAt
	r.rapl, r.raplAt = cur, now
	if len(cur) == 0 || len(prev) != len(cur) {
		return nil
	}
	secs := now.Sub(prevAt).Seconds()
	if secs <= 0 {
		return nil
	}
	var uj uint64
	for zone, e := range cur {
		p, ok := prev[zone]
		if !ok {
			return nil
		}
		d, ok := raplDelta(p, e, maxes[zone])
		if !ok {
			return nil
		}
		uj += d
	}
	return ptr(float64(uj) / 1e6 / secs)
}

// amdGPUs reads amdgpu's busy percentage and hwmon power for each card.
func (r *linuxReader) amdGPUs() []gpuReading {
	cards, _ := filepath.Glob(r.path("sys/class/drm/card*"))
	var gs []gpuReading
	for _, c := range cards {
		if !drmCard.MatchString(filepath.Base(c)) {
			continue // a connector (card0-DP-1)
		}
		dev := filepath.Join(c, "device")
		busy, ok := readUint(filepath.Join(dev, "gpu_busy_percent"))
		if !ok {
			continue
		}
		g := gpuReading{percent: ptr(clampPercent(float64(busy)))}
		hw, _ := filepath.Glob(filepath.Join(dev, "hwmon", "hwmon*"))
		for _, h := range hw {
			for _, f := range []string{"power1_average", "power1_input"} {
				if uw, ok := readUint(filepath.Join(h, f)); ok {
					g.watts = ptr(float64(uw) / 1e6)
					break
				}
			}
			if g.watts != nil {
				break
			}
		}
		gs = append(gs, g)
	}
	return gs
}

// nvidiaGPUs asks nvidia-smi; nil when it fails.
func (r *linuxReader) nvidiaGPUs() []gpuReading {
	ctx, cancel := context.WithTimeout(context.Background(), smiTimeout)
	defer cancel()
	out, err := r.run(ctx, r.smi, "--query-gpu=utilization.gpu,power.draw", "--format=csv,noheader,nounits")
	if err != nil {
		return nil
	}
	return parseNvidiaSMI(string(out))
}
