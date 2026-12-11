package telemetry

// GPU board power from NVML, the NVIDIA driver's management library,
// loaded at run time without cgo. The driver installs nvml.dll in System32
// (older drivers under NVSMI); without either there is no NVIDIA GPU to
// ask and gpu_watts stays null.

import (
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/Protomothis/smartthings-pc-control/internal/logx"
)

// nvml is an initialised NVML with the device handles.
type nvml struct {
	dll      *windows.DLL
	power    *windows.Proc
	shutdown *windows.Proc
	devices  []uintptr
}

// nvmlPaths are where the driver puts nvml.dll, by absolute path only: a
// DLL search would also look in the current and PATH directories.
func nvmlPaths() []string {
	var out []string
	if sys, err := windows.GetSystemDirectory(); err == nil {
		out = append(out, filepath.Join(sys, "nvml.dll"))
	}
	if pf := os.Getenv("ProgramW6432"); pf != "" {
		out = append(out, filepath.Join(pf, "NVIDIA Corporation", "NVSMI", "nvml.dll"))
	} else if pf := os.Getenv("ProgramFiles"); pf != "" {
		out = append(out, filepath.Join(pf, "NVIDIA Corporation", "NVSMI", "nvml.dll"))
	}
	return out
}

// openNVML loads and initialises NVML; nil when there is none or it does
// not start (no NVIDIA GPU, a driver mismatch).
func openNVML() *nvml {
	for _, path := range nvmlPaths() {
		if _, err := os.Stat(path); err != nil {
			continue
		}
		dll, err := windows.LoadDLL(path)
		if err != nil {
			logx.Printf("Telemetry: %s not loaded: %v", path, err)
			continue
		}
		if n := initNVML(dll); n != nil {
			return n
		}
		_ = dll.Release()
	}
	return nil
}

func initNVML(dll *windows.DLL) *nvml {
	find := func(name string) *windows.Proc {
		p, err := dll.FindProc(name)
		if err != nil {
			return nil
		}
		return p
	}
	initProc, count, byIndex := find("nvmlInit_v2"), find("nvmlDeviceGetCount_v2"), find("nvmlDeviceGetHandleByIndex_v2")
	power, shutdown := find("nvmlDeviceGetPowerUsage"), find("nvmlShutdown")
	if initProc == nil || count == nil || byIndex == nil || power == nil || shutdown == nil {
		return nil
	}
	if r, _, _ := initProc.Call(); r != 0 {
		logx.Printf("Telemetry: nvmlInit failed (%d)", r)
		return nil
	}
	n := &nvml{dll: dll, power: power, shutdown: shutdown}
	var c uint32
	if r, _, _ := count.Call(uintptr(unsafe.Pointer(&c))); r != 0 {
		_, _, _ = shutdown.Call()
		return nil
	}
	for i := range c {
		var h uintptr
		if r, _, _ := byIndex.Call(uintptr(i), uintptr(unsafe.Pointer(&h))); r == 0 {
			n.devices = append(n.devices, h)
		}
	}
	if len(n.devices) == 0 {
		_, _, _ = shutdown.Call()
		return nil
	}
	return n
}

// powerWatts is the summed board power of the devices that report it
// (nvmlDeviceGetPowerUsage: milliwatts); nil when none does.
func (n *nvml) powerWatts() *float64 {
	var sum *float64
	for _, h := range n.devices {
		var mw uint32
		if r, _, _ := n.power.Call(h, uintptr(unsafe.Pointer(&mw))); r != 0 {
			continue
		}
		if sum == nil {
			sum = ptr(0)
		}
		*sum += float64(mw) / 1000
	}
	return sum
}

func (n *nvml) close() {
	_, _, _ = n.shutdown.Call()
	_ = n.dll.Release()
}
