package telemetry

import (
	"math"
	"testing"
	"time"

	"github.com/Protomothis/smartthings-pc-control/service/status"
)

func f(v float64) *float64 { return &v }

func eq(a, b *float64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return math.Abs(*a-*b) < 1e-9
}

func TestBusyPercent(t *testing.T) {
	cases := []struct {
		name      string
		prev, cur cpuSample
		want      float64
		ok        bool
	}{
		{"quarter busy", cpuSample{idle: 100, total: 200}, cpuSample{idle: 175, total: 300}, 25, true},
		{"idle", cpuSample{idle: 0, total: 0}, cpuSample{idle: 50, total: 50}, 0, true},
		{"flat out", cpuSample{idle: 10, total: 20}, cpuSample{idle: 10, total: 120}, 100, true},
		{"no time passed", cpuSample{idle: 10, total: 20}, cpuSample{idle: 10, total: 20}, 0, false},
		{"counter went back", cpuSample{idle: 10, total: 20}, cpuSample{idle: 5, total: 30}, 0, false},
	}
	for _, c := range cases {
		got, ok := busyPercent(c.prev, c.cur)
		if ok != c.ok || (ok && math.Abs(got-c.want) > 1e-9) {
			t.Errorf("%s: %v %v, want %v %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

// The tracker needs two samples, and a failed read starts over.
func TestCPUTracker(t *testing.T) {
	var c cpuTracker
	if v := c.next(cpuSample{idle: 0, total: 100}, true); v != nil {
		t.Fatalf("first sample = %v, want nil", *v)
	}
	if v := c.next(cpuSample{idle: 50, total: 200}, true); !eq(v, f(50)) {
		t.Fatalf("second = %v, want 50", v)
	}
	if v := c.next(cpuSample{}, false); v != nil {
		t.Fatal("failed read gave a figure")
	}
	if v := c.next(cpuSample{idle: 60, total: 300}, true); v != nil {
		t.Fatal("first sample after a failure gave a figure")
	}
}

func TestRounded(t *testing.T) {
	got := rounded(status.Telemetry{Enabled: true, CPUPercent: f(37.249), GPUPercent: f(12.05), MemPercent: f(61.26), CPUWatts: f(math.NaN()), GPUWatts: f(math.Inf(1))})
	if !eq(got.CPUPercent, f(37.2)) || !eq(got.GPUPercent, f(12.1)) || !eq(got.MemPercent, f(61.3)) || got.CPUWatts != nil || got.GPUWatts != nil {
		t.Errorf("rounded = %+v", got)
	}
	if got.Enabled {
		t.Error("rounded kept Enabled: the status sets it from the config")
	}
}

// Gate and Any decide the block and the feature.
func TestGateAndAny(t *testing.T) {
	r := status.Telemetry{GPUWatts: f(85.3)}
	if on := r.Gate(true); !on.Enabled || !on.Any() || !eq(on.GPUWatts, f(85.3)) {
		t.Errorf("on = %+v", on)
	}
	if off := r.Gate(false); off.Enabled || off.Any() {
		t.Errorf("off = %+v", off)
	}
	if (status.Telemetry{}).Gate(true).Any() {
		t.Error("no figure counted as one")
	}
	// Memory alone lists the feature (#199): a server whose /proc/stat
	// has not given a rate yet still reports something.
	if !(status.Telemetry{MemPercent: f(40)}).Any() {
		t.Error("memory not counted as a figure")
	}
}

// Memory in use, from /proc/meminfo or GlobalMemoryStatusEx's totals (#199).
func TestMemoryPercent(t *testing.T) {
	for _, tc := range []struct {
		name    string
		meminfo string
		want    *float64
	}{
		{"typical", "MemTotal:       32768000 kB\nMemFree:         1024000 kB\nMemAvailable:   20480000 kB\nBuffers:          100 kB\n", f(37.5)},
		{"order does not matter", "MemAvailable: 1 kB\nMemTotal: 4 kB\n", f(75)},
		{"no MemAvailable (old kernel)", "MemTotal: 16000 kB\nMemFree: 8000 kB\n", nil},
		{"no MemTotal", "MemAvailable: 8000 kB\n", nil},
		{"zero total", "MemTotal: 0 kB\nMemAvailable: 0 kB\n", nil},
		{"available above total", "MemTotal: 10 kB\nMemAvailable: 11 kB\n", nil},
		{"garbled number", "MemTotal: x kB\nMemAvailable: 1 kB\n", nil},
		{"empty", "", nil},
	} {
		if got := parseMeminfo(tc.meminfo); !eq(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
	// The Windows totals are bytes: 16 GiB with 5 GiB available.
	if got := usedPercent(16<<30, 5<<30); !eq(got, f(68.75)) {
		t.Errorf("usedPercent = %v, want 68.75", got)
	}
}

type fakeReader struct {
	t      status.Telemetry
	closed *int
}

func (r fakeReader) read() status.Telemetry { return r.t }
func (r fakeReader) close()                 { *r.closed++ }

// Off, the sampler drops its reader and its reading; on again, it opens a
// new one.
func TestSamplerFollowsEnabled(t *testing.T) {
	on := true
	opened, closed := 0, 0
	s := &Sampler{Enabled: func() bool { return on }, newReader: func() reader {
		opened++
		return fakeReader{t: status.Telemetry{CPUPercent: f(12.34)}, closed: &closed}
	}}
	s.tick()
	if got := s.Latest(); !eq(got.CPUPercent, f(12.3)) {
		t.Fatalf("latest = %+v", got)
	}
	on = false
	s.tick()
	if got := s.Latest(); got.Any() || closed != 1 {
		t.Fatalf("off: latest %+v, closed %d", got, closed)
	}
	s.tick()
	if opened != 1 {
		t.Fatalf("opened %d readers while off", opened)
	}
	on = true
	s.tick()
	if opened != 2 || !s.Latest().Any() {
		t.Fatalf("on again: opened %d, latest %+v", opened, s.Latest())
	}
	var nilSampler *Sampler
	if nilSampler.Latest().Any() {
		t.Error("nil sampler has a reading")
	}
}

func TestParseProcStat(t *testing.T) {
	const stat = "cpu  4705 150 1120 16250 520 30 45 5 0 0\ncpu0 1 2 3 4 5 6 7 8 0 0\nintr 1\n"
	got, err := parseProcStat(stat)
	if err != nil {
		t.Fatal(err)
	}
	if want := (cpuSample{idle: 16250 + 520, total: 4705 + 150 + 1120 + 16250 + 520 + 30 + 45 + 5}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	// An old kernel with only the first four columns.
	if got, err := parseProcStat("cpu 1 2 3 4\n"); err != nil || got != (cpuSample{idle: 4, total: 10}) {
		t.Errorf("short line: %+v %v", got, err)
	}
	for _, bad := range []string{"", "cpu0 1 2 3 4 5\n", "cpu a b c d e\n"} {
		if _, err := parseProcStat(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestRAPLDelta(t *testing.T) {
	cases := []struct {
		name                string
		prev, cur, maxRange uint64
		want                uint64
		ok                  bool
	}{
		{"forward", 1_000, 6_000, 262_143_328_850, 5_000, true},
		{"wrapped", 262_143_328_000, 1_150, 262_143_328_850, 2_000, true},
		{"wrapped without a range", 500, 100, 0, 0, false},
		{"previous above the range", 900, 100, 800, 0, false},
	}
	for _, c := range cases {
		got, ok := raplDelta(c.prev, c.cur, c.maxRange)
		if got != c.want || ok != c.ok {
			t.Errorf("%s: %d %v, want %d %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

func TestParseNvidiaSMI(t *testing.T) {
	gs := parseNvidiaSMI("37, 85.30\n[N/A], [N/A]\n 100 , [Not Supported]\nnot a line\n")
	if len(gs) != 3 {
		t.Fatalf("got %d GPUs", len(gs))
	}
	if !eq(gs[0].percent, f(37)) || !eq(gs[0].watts, f(85.3)) {
		t.Errorf("gpu0 = %+v", gs[0])
	}
	if gs[1].percent != nil || gs[1].watts != nil {
		t.Errorf("gpu1 = %+v", gs[1])
	}
	if !eq(gs[2].percent, f(100)) || gs[2].watts != nil {
		t.Errorf("gpu2 = %+v", gs[2])
	}
	if got := parseNvidiaSMI(""); len(got) != 0 {
		t.Errorf("empty output = %+v", got)
	}
}

// The busiest GPU's utilisation, the summed power.
func TestMergeGPUs(t *testing.T) {
	p, w := mergeGPUs([]gpuReading{{percent: f(20), watts: f(10)}, {percent: f(70)}, {watts: f(85.5)}})
	if !eq(p, f(70)) || !eq(w, f(95.5)) {
		t.Errorf("got %v %v", p, w)
	}
	if p, w := mergeGPUs(nil); p != nil || w != nil {
		t.Error("no GPU gave figures")
	}
}

func TestBusiestGPU(t *testing.T) {
	const a, b = "luid_0x00000000_0x0000DD48_phys_0", "luid_0x00000000_0x0000F00D_phys_0"
	vals := map[string]float64{
		"pid_1068_" + a + "_eng_0_engtype_3D":          30,
		"pid_2000_" + a + "_eng_0_engtype_3D":          25.5, // same engine: 55.5
		"pid_2000_" + a + "_eng_5_engtype_Copy":        90,   // not counted
		"pid_3000_" + a + "_eng_8_engtype_VideoDecode": 80,   // not counted
		"pid_4000_" + b + "_eng_1_engtype_Compute_0":   60,
		"pid_4000_" + b + "_eng_2_engtype_3D":          10,
		"garbage":                                      99,
	}
	if got, ok := busiestGPU(vals); !ok || math.Abs(got-60) > 1e-9 {
		t.Errorf("got %v %v, want 60", got, ok)
	}
	vals["pid_5000_"+a+"_eng_0_engtype_3D"] = 70 // engine 0 of a: 125.5, capped
	if got, _ := busiestGPU(vals); got != 100 {
		t.Errorf("got %v, want 100", got)
	}
	if got, ok := busiestGPU(map[string]float64{"pid_1_" + a + "_eng_5_engtype_Copy": 3}); !ok || got != 0 {
		t.Errorf("only copy engines: %v %v, want 0 true", got, ok)
	}
	if _, ok := busiestGPU(nil); ok {
		t.Error("no instances gave a figure")
	}
}

// Windows' Energy Meter: the package instances, milliwatts to watts.
func TestPackageWatts(t *testing.T) {
	got := packageWatts(map[string]float64{
		"RAPL_Package0_PKG":        49157.3,
		"RAPL_Package1_PKG":        842.7,
		"RAPL_Package0_Core0_CORE": 9000,
		"_Total":                   70000,
	})
	if !eq(got, f(50)) {
		t.Errorf("got %v, want 50", got)
	}
	if packageWatts(map[string]float64{"_Total": 1}) != nil {
		t.Error("no package instance gave a figure")
	}
}

// The history keeps the newest HistoryLen readings in order, answers
// "since" and starts over when telemetry goes off (#193).
func TestSamplerHistory(t *testing.T) {
	on := true
	closed := 0
	clock := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	n := 0.0
	s := &Sampler{Enabled: func() bool { return on }, now: func() time.Time { return clock }}
	s.newReader = func() reader { return &countingReader{n: &n, closed: &closed} }
	for range HistoryLen + 5 {
		clock = clock.Add(5 * time.Second)
		s.tick()
	}
	h := s.History(time.Time{})
	if len(h) != HistoryLen || *h[0].CPUPercent != 6 || *h[len(h)-1].CPUPercent != HistoryLen+5 {
		t.Fatalf("history: %d readings, first %v last %v", len(h), *h[0].CPUPercent, *h[len(h)-1].CPUPercent)
	}
	for i := 1; i < len(h); i++ {
		if !h[i].At.After(h[i-1].At) {
			t.Fatalf("out of order at %d", i)
		}
	}
	if got := s.History(clock.Add(-10 * time.Second)); len(got) != 2 {
		t.Errorf("since: %d readings, want 2", len(got))
	}
	on = false
	s.tick()
	if got := s.History(time.Time{}); len(got) != 0 {
		t.Errorf("off: %d readings kept", len(got))
	}
	var nilSampler *Sampler
	if nilSampler.History(time.Time{}) != nil {
		t.Error("nil sampler has a history")
	}
}

// countingReader reads 1, 2, 3, … as the CPU figure.
type countingReader struct {
	n      *float64
	closed *int
}

func (r *countingReader) read() status.Telemetry {
	*r.n++
	v := *r.n
	return status.Telemetry{CPUPercent: &v}
}
func (r *countingReader) close() { *r.closed++ }

// seqReader hands out its readings in turn, the last one for good.
type seqReader struct{ ts *[]status.Telemetry }

func (r seqReader) read() status.Telemetry {
	t := (*r.ts)[0]
	if len(*r.ts) > 1 {
		*r.ts = (*r.ts)[1:]
	}
	return t
}
func (r seqReader) close() {}

// #194: watts_readable and gpu_readable each turn true with the first
// figure of their kind and stay true through a reading that misses one;
// telemetry off starts both over. A server without a GPU says false for
// gpu_readable while it reads CPU watts.
func TestSamplerReadableFlags(t *testing.T) {
	on := true
	readings := []status.Telemetry{
		{CPUPercent: f(5)},                   // first rate tick: nothing yet
		{CPUPercent: f(5), CPUWatts: f(20)},  // RAPL answers, no GPU
		{CPUPercent: f(5), GPUPercent: f(0)}, // a GPU counter shows up late
		{CPUPercent: f(5)},                   // a missed reading of both
	}
	s := &Sampler{Enabled: func() bool { return on }, newReader: func() reader {
		return seqReader{ts: &readings}
	}}
	want := []struct{ watts, gpu bool }{{false, false}, {true, false}, {true, true}, {true, true}}
	for i, w := range want {
		s.tick()
		got := s.Latest()
		if got.WattsReadable != w.watts || got.GPUReadable != w.gpu {
			t.Fatalf("tick %d: watts_readable %v gpu_readable %v, want %v %v",
				i, got.WattsReadable, got.GPUReadable, w.watts, w.gpu)
		}
	}
	on = false
	s.tick()
	if got := s.Latest(); got.WattsReadable || got.GPUReadable {
		t.Fatalf("off: flags stayed true: %+v", got)
	}
	on = true
	readings = []status.Telemetry{{CPUPercent: f(5)}}
	s.tick()
	if got := s.Latest(); got.WattsReadable || got.GPUReadable {
		t.Fatalf("on again: flags carried over from the last run: %+v", got)
	}
	// The flags are the sampler's; a gate invents neither.
	if g := (status.Telemetry{CPUPercent: f(1), GPUPercent: f(1)}).Gate(true); g.WattsReadable || g.GPUReadable {
		t.Error("gate invented a flag")
	}
}
