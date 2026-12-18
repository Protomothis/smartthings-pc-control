package telemetry

// Windows counters, all readable from session 0 as LocalSystem and none of
// them starting a process:
//
//   - cpu_percent: GetSystemTimes deltas.
//   - mem_percent: GlobalMemoryStatusEx, total less available physical
//     memory (#199); its dwMemoryLoad is a whole number, too coarse.
//   - gpu_percent: PDH \GPU Engine(*)\Utilization Percentage, vendor
//     agnostic (busiestGPU).
//   - cpu_watts: PDH \Energy Meter(*)\Power, the RAPL counters Windows
//     exposes on Intel and AMD (milliwatts), summed over the "_PKG"
//     instances (one per socket). \Power Meter is left out: it measures
//     the platform or the battery, not the CPU package.
//   - gpu_watts: NVML from the NVIDIA driver (nvml_windows.go), loaded at
//     run time; nil without an NVIDIA GPU.

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/Protomothis/smartthings-pc-control/service/status"
)

// pdhRetry is how long a reader waits before trying to open counters that
// were missing (the GPU driver may load after the service starts).
const pdhRetry = time.Minute

const (
	gpuCounterPath   = `\GPU Engine(*)\Utilization Percentage`
	powerCounterPath = `\Energy Meter(*)\Power`
)

type winReader struct {
	cpu cpuTracker

	q       *pdhQuery
	gpu     pdhCounter // 0 when the counter is missing
	pkg     pdhCounter
	retryAt time.Time

	nv *nvml
}

func newPlatformReader() reader {
	r := &winReader{}
	r.nv = openNVML()
	return r
}

func (r *winReader) read() status.Telemetry {
	var t status.Telemetry
	idle, kernel, user, err := SystemTimes()
	// kernel includes idle.
	t.CPUPercent = r.cpu.next(cpuSample{idle: uint64(idle), total: uint64(kernel + user)}, err == nil)
	if total, avail, err := PhysicalMemory(); err == nil {
		t.MemPercent = usedPercent(total, avail)
	}

	r.openPDH()
	if r.q != nil && r.q.collect() == nil {
		if r.gpu != 0 {
			if vals, ok := r.q.values(r.gpu); ok {
				if v, ok := busiestGPU(vals); ok {
					t.GPUPercent = ptr(v)
				}
			}
		}
		if r.pkg != 0 {
			if vals, ok := r.q.values(r.pkg); ok {
				t.CPUWatts = packageWatts(vals)
			}
		}
	}
	if r.nv != nil {
		t.GPUWatts = r.nv.powerWatts()
	}
	return t
}

// openPDH opens the query and whichever counters exist, retrying the
// missing ones every pdhRetry.
func (r *winReader) openPDH() {
	if r.gpu != 0 && r.pkg != 0 {
		return
	}
	now := time.Now()
	if now.Before(r.retryAt) {
		return
	}
	r.retryAt = now.Add(pdhRetry)
	if r.q == nil {
		q, err := openPDHQuery()
		if err != nil {
			return
		}
		r.q = q
	}
	if r.gpu == 0 {
		r.gpu, _ = r.q.add(gpuCounterPath)
	}
	if r.pkg == 0 {
		r.pkg, _ = r.q.add(powerCounterPath)
	}
}

func (r *winReader) close() {
	if r.q != nil {
		r.q.close()
		r.q, r.gpu, r.pkg = nil, 0, 0
	}
	if r.nv != nil {
		r.nv.close()
		r.nv = nil
	}
}

// ---- GetSystemTimes ----------------------------------------------------------

var procGetSystemTimes = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetSystemTimes")

// FiletimeSpan reads a FILETIME that holds a span (100ns ticks), as
// GetSystemTimes and GetProcessTimes report them.
func FiletimeSpan(ft windows.Filetime) time.Duration {
	return time.Duration(int64(ft.HighDateTime)<<32|int64(ft.LowDateTime)) * 100
}

// SystemTimes is GetSystemTimes: the machine's idle, kernel (which includes
// idle) and user time since boot, summed over all cores. The desktop app's
// problem report (gui/report_snapshot.go) uses it too.
func SystemTimes() (idle, kernel, user time.Duration, err error) {
	var i, k, u windows.Filetime
	if r, _, e := procGetSystemTimes.Call(uintptr(unsafe.Pointer(&i)), uintptr(unsafe.Pointer(&k)), uintptr(unsafe.Pointer(&u))); r == 0 {
		return 0, 0, 0, e
	}
	return FiletimeSpan(i), FiletimeSpan(k), FiletimeSpan(u), nil
}

// ---- GlobalMemoryStatusEx ----------------------------------------------------

// memoryStatusEx is MEMORYSTATUSEX.
type memoryStatusEx struct {
	length               uint32
	memoryLoad           uint32
	totalPhys            uint64
	availPhys            uint64
	totalPageFile        uint64
	availPageFile        uint64
	totalVirtual         uint64
	availVirtual         uint64
	availExtendedVirtual uint64
}

// procGlobalMemoryStatusEx is kernel32's GlobalMemoryStatusEx, which
// x/sys/windows does not wrap.
var procGlobalMemoryStatusEx = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx")

// PhysicalMemory is the physical memory in total and available now, in
// bytes. The desktop app's problem report (gui/report_sysinfo.go) uses it
// too.
func PhysicalMemory() (total, avail uint64, err error) {
	var m memoryStatusEx
	m.length = uint32(unsafe.Sizeof(m))
	if r, _, e := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&m))); r == 0 {
		return 0, 0, e
	}
	return m.totalPhys, m.availPhys, nil
}
