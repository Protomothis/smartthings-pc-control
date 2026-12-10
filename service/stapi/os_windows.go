package stapi

import (
	"fmt"
	"time"

	"golang.org/x/sys/windows"
)

// osVersion is the OS part of the SSDP SERVER header, "Windows/10.0.22631".
func osVersion() string {
	v := windows.RtlGetVersion()
	return fmt.Sprintf("Windows/%d.%d.%d", v.MajorVersion, v.MinorVersion, v.BuildNumber)
}

// sinceBoot is the PC's uptime.
func sinceBoot() time.Duration { return windows.DurationSinceBoot() }
