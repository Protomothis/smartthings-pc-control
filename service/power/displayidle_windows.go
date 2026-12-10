package power

// The display-off timeouts of the active power plan (#181). On a modern
// standby PC, SC_MONITORPOWER — what screen off has always broadcast — is
// handled like the user asking for sleep: Windows enters standby at once
// and drops the power requests that would keep it awake, so the screen-off
// hold (screenhold.go) never got a chance. A display that goes off on
// Windows' own idle timeout is different: the PC stays in "display off,
// still running" for as long as a system-required request is out, audio
// and network included. So on those PCs the service turns the display off
// by setting the plan's display timeouts to one second for a moment, then
// writing the old values back.

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procPowerGetActiveScheme   = modPowrprof.NewProc("PowerGetActiveScheme")
	procPowerSetActiveScheme   = modPowrprof.NewProc("PowerSetActiveScheme")
	procPowerReadACValueIndex  = modPowrprof.NewProc("PowerReadACValueIndex")
	procPowerReadDCValueIndex  = modPowrprof.NewProc("PowerReadDCValueIndex")
	procPowerWriteACValueIndex = modPowrprof.NewProc("PowerWriteACValueIndex")
	procPowerWriteDCValueIndex = modPowrprof.NewProc("PowerWriteDCValueIndex")
)

// guidVideoSubgroup is GUID_VIDEO_SUBGROUP {7516B95F-F776-4464-8C53-06167F40CC99}.
var guidVideoSubgroup = windows.GUID{
	Data1: 0x7516B95F, Data2: 0xF776, Data3: 0x4464,
	Data4: [8]byte{0x8C, 0x53, 0x06, 0x16, 0x7F, 0x40, 0xCC, 0x99},
}

// The display timeouts, in seconds.
var (
	// DisplayIdle is VIDEOIDLE, GUID_VIDEO_POWERDOWN_TIMEOUT
	// {3C0BC021-C8A8-4E07-A973-6B14CBCB2B7E}: the display goes off after
	// this long without input.
	DisplayIdle = windows.GUID{
		Data1: 0x3C0BC021, Data2: 0xC8A8, Data3: 0x4E07,
		Data4: [8]byte{0xA9, 0x73, 0x6B, 0x14, 0xCB, 0xCB, 0x2B, 0x7E},
	}
	// DisplayIdleLocked is VIDEOCONLOCK {8EC4B3A5-6868-48C2-BE75-4F3044BE88A7}:
	// the same while the console is locked.
	DisplayIdleLocked = windows.GUID{
		Data1: 0x8EC4B3A5, Data2: 0x6868, Data3: 0x48C2,
		Data4: [8]byte{0xBE, 0x75, 0x4F, 0x30, 0x44, 0xBE, 0x88, 0xA7},
	}
)

// ActiveScheme is the active power plan's GUID.
func ActiveScheme() (windows.GUID, error) {
	var p *windows.GUID
	if r, _, _ := procPowerGetActiveScheme.Call(0, uintptr(unsafe.Pointer(&p))); r != 0 {
		return windows.GUID{}, fmt.Errorf("PowerGetActiveScheme: %v", windows.Errno(r))
	}
	g := *p
	_, _ = windows.LocalFree(windows.Handle(unsafe.Pointer(p)))
	return g, nil
}

// ReadDisplayTimeout is a display timeout's AC and DC values in seconds.
func ReadDisplayTimeout(scheme, setting windows.GUID) (ac, dc uint32, err error) {
	read := func(proc *windows.LazyProc) (uint32, error) {
		var v uint32
		r, _, _ := proc.Call(0, uintptr(unsafe.Pointer(&scheme)), uintptr(unsafe.Pointer(&guidVideoSubgroup)),
			uintptr(unsafe.Pointer(&setting)), uintptr(unsafe.Pointer(&v)))
		if r != 0 {
			return 0, fmt.Errorf("%s: %v", proc.Name, windows.Errno(r))
		}
		return v, nil
	}
	if ac, err = read(procPowerReadACValueIndex); err != nil {
		return 0, 0, err
	}
	if dc, err = read(procPowerReadDCValueIndex); err != nil {
		return 0, 0, err
	}
	return ac, dc, nil
}

// WriteDisplayTimeout writes a display timeout's AC and DC values. They
// take effect with ApplyScheme.
func WriteDisplayTimeout(scheme, setting windows.GUID, ac, dc uint32) error {
	write := func(proc *windows.LazyProc, v uint32) error {
		r, _, _ := proc.Call(0, uintptr(unsafe.Pointer(&scheme)), uintptr(unsafe.Pointer(&guidVideoSubgroup)),
			uintptr(unsafe.Pointer(&setting)), uintptr(v))
		if r != 0 {
			return fmt.Errorf("%s: %v", proc.Name, windows.Errno(r))
		}
		return nil
	}
	if err := write(procPowerWriteACValueIndex, ac); err != nil {
		return err
	}
	return write(procPowerWriteDCValueIndex, dc)
}

// ApplyScheme makes scheme active again, which applies values written to
// it (powercfg /setactive).
func ApplyScheme(scheme windows.GUID) error {
	if r, _, _ := procPowerSetActiveScheme.Call(0, uintptr(unsafe.Pointer(&scheme))); r != 0 {
		return fmt.Errorf("PowerSetActiveScheme: %v", windows.Errno(r))
	}
	return nil
}
