package devstate

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var procGetSystemPowerStatus = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetSystemPowerStatus")

// GetSystemPowerStatus is the real query.
func GetSystemPowerStatus() (PowerStatus, error) {
	var s PowerStatus
	ok, _, err := procGetSystemPowerStatus.Call(uintptr(unsafe.Pointer(&s)))
	if ok == 0 {
		return s, err
	}
	return s, nil
}
