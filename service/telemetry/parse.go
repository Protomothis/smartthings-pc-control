package telemetry

// The platform-free parts of the readers, unit-tested on every OS: the CPU
// delta, the Windows GPU-engine instance names, /proc/stat, /proc/meminfo,
// the RAPL energy counter and the nvidia-smi CSV.

import (
	"bufio"
	"errors"
	"strconv"
	"strings"
)

// cpuSample is a cumulative CPU time pair in any unit: total time and the
// idle part of it.
type cpuSample struct {
	idle, total uint64
}

// busyPercent is the share of non-idle time between two samples; false
// when no time passed (or a counter went backwards).
func busyPercent(prev, cur cpuSample) (float64, bool) {
	if cur.total <= prev.total || cur.idle < prev.idle {
		return 0, false
	}
	total := float64(cur.total - prev.total)
	idle := float64(cur.idle - prev.idle)
	return clampPercent((total - idle) / total * 100), true
}

// cpuTracker turns cumulative samples into a percentage per interval.
type cpuTracker struct {
	prev cpuSample
	have bool
}

// next feeds a sample; nil until there are two.
func (c *cpuTracker) next(s cpuSample, ok bool) *float64 {
	if !ok {
		c.have = false
		return nil
	}
	prev, had := c.prev, c.have
	c.prev, c.have = s, true
	if !had {
		return nil
	}
	if v, ok := busyPercent(prev, s); ok {
		return ptr(v)
	}
	return nil
}

// errProcStat is a /proc/stat without a usable "cpu" line.
var errProcStat = errors.New("no aggregate cpu line in /proc/stat")

// parseProcStat reads the aggregate "cpu" line of /proc/stat: user nice
// system idle iowait irq softirq steal (guest and guest_nice are already in
// user and nice). Idle is idle + iowait.
func parseProcStat(text string) (cpuSample, error) {
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 5 || f[0] != "cpu" {
			continue
		}
		var v [8]uint64
		for i := 0; i < len(v) && i+1 < len(f); i++ {
			n, err := strconv.ParseUint(f[i+1], 10, 64)
			if err != nil {
				return cpuSample{}, errProcStat
			}
			v[i] = n
		}
		var total uint64
		for _, n := range v {
			total += n
		}
		return cpuSample{idle: v[3] + v[4], total: total}, nil
	}
	return cpuSample{}, errProcStat
}

// raplDelta is the energy used between two energy_uj readings, across one
// wrap of the counter at maxRange (max_energy_range_uj).
func raplDelta(prev, cur, maxRange uint64) (uint64, bool) {
	if cur >= prev {
		return cur - prev, true
	}
	if maxRange == 0 || prev > maxRange {
		return 0, false
	}
	return maxRange - prev + cur, true
}

// gpuReading is one GPU's figures; nil where the source has none.
type gpuReading struct {
	percent, watts *float64
}

// mergeGPUs is the status view of several GPUs: the busiest one's
// utilisation and the summed board power (a hybrid laptop's iGPU may be the
// busiest while the dGPU draws the power, and the card shows the machine's
// GPU power, not one board's).
func mergeGPUs(gs []gpuReading) (percent, watts *float64) {
	for _, g := range gs {
		if g.percent != nil && (percent == nil || *g.percent > *percent) {
			percent = ptr(*g.percent)
		}
		if g.watts != nil {
			if watts == nil {
				watts = ptr(0)
			}
			*watts += *g.watts
		}
	}
	return percent, watts
}

// parseSMIField reads one nvidia-smi value; "[N/A]", "[Not Supported]" and
// the like are not numbers.
func parseSMIField(s string) *float64 {
	s = strings.TrimSpace(s)
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil
	}
	return &v
}

// parseNvidiaSMI reads `nvidia-smi --query-gpu=utilization.gpu,power.draw
// --format=csv,noheader,nounits`: one "util, watts" line per GPU.
func parseNvidiaSMI(out string) []gpuReading {
	var gs []gpuReading
	for line := range strings.Lines(out) {
		util, watts, ok := strings.Cut(strings.TrimSpace(line), ",")
		if !ok {
			continue
		}
		g := gpuReading{percent: parseSMIField(util), watts: parseSMIField(watts)}
		if g.percent != nil {
			g.percent = ptr(clampPercent(*g.percent))
		}
		gs = append(gs, g)
	}
	return gs
}

// gpuEngine is one PDH "GPU Engine" instance name taken apart:
// "pid_1068_luid_0x00000000_0x0000DD48_phys_0_eng_0_engtype_3D".
type gpuEngine struct {
	adapter string // "luid_0x00000000_0x0000DD48_phys_0"
	engine  string // "eng_0"
	kind    string // "3D", "Compute_0", "VideoDecode", …
}

// parseGPUEngine splits an instance name; false when it is not one.
func parseGPUEngine(name string) (gpuEngine, bool) {
	i := strings.Index(name, "luid_")
	j := strings.Index(name, "_eng_")
	k := strings.Index(name, "_engtype_")
	if i < 0 || j < i || k < j {
		return gpuEngine{}, false
	}
	return gpuEngine{adapter: name[i:j], engine: name[j+1 : k], kind: name[k+len("_engtype_"):]}, true
}

// countsAsBusy is whether an engine type is what "GPU usage" means here:
// 3D and compute (CUDA shows as Compute_N or Cuda), not copy or video.
func countsAsBusy(kind string) bool {
	return kind == "3D" || strings.HasPrefix(kind, "Compute") || strings.HasPrefix(kind, "Cuda")
}

// busiestGPU is the GPU utilisation from the "GPU Engine" instances, as
// Task Manager computes it: each engine's per-process values summed, and
// the busiest 3D/compute engine of any adapter. False with no instances at
// all (no GPU counters to speak of); 0 when there are some but none of
// the counted types is busy.
func busiestGPU(values map[string]float64) (float64, bool) {
	if len(values) == 0 {
		return 0, false
	}
	perEngine := map[[2]string]float64{}
	for name, v := range values {
		e, ok := parseGPUEngine(name)
		if !ok || !countsAsBusy(e.kind) {
			continue
		}
		perEngine[[2]string{e.adapter, e.engine}] += v
	}
	best := 0.0
	for _, v := range perEngine {
		best = max(best, v)
	}
	return clampPercent(best), true
}

// packageWatts sums the RAPL package instances (milliwatts); nil without
// one.
func packageWatts(mw map[string]float64) *float64 {
	var sum *float64
	for name, v := range mw {
		if !strings.HasSuffix(strings.ToUpper(name), "_PKG") {
			continue
		}
		if sum == nil {
			sum = ptr(0)
		}
		*sum += v / 1000
	}
	return sum
}

// usedPercent is the share of total memory not available; nil when the
// total is unknown or the figures do not add up.
func usedPercent(total, avail uint64) *float64 {
	if total == 0 || avail > total {
		return nil
	}
	return ptr(float64(total-avail) / float64(total) * 100)
}

// parseMeminfo is the memory in use from /proc/meminfo: MemTotal less
// MemAvailable, over MemTotal. nil without MemAvailable (kernels before
// 3.14): MemFree alone would count the page cache as used.
func parseMeminfo(text string) *float64 {
	var total, avail uint64
	var haveTotal, haveAvail bool
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 2 || (f[0] != "MemTotal:" && f[0] != "MemAvailable:") {
			continue
		}
		n, err := strconv.ParseUint(f[1], 10, 64)
		if err != nil {
			return nil
		}
		if f[0] == "MemTotal:" {
			total, haveTotal = n, true
		} else {
			avail, haveAvail = n, true
		}
	}
	if !haveTotal || !haveAvail {
		return nil
	}
	return usedPercent(total, avail)
}
