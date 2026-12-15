package health

import (
	"time"

	"golang.org/x/sys/windows"
)

// processTimes is the CPU time (kernel plus user) this process has used
// and when it started.
func processTimes() (time.Duration, time.Time, error) {
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(windows.CurrentProcess(), &creation, &exit, &kernel, &user); err != nil {
		return 0, time.Time{}, err
	}
	return filetimeDuration(kernel) + filetimeDuration(user), time.Unix(0, creation.Nanoseconds()), nil
}

// filetimeDuration reads a FILETIME that holds a span (100ns ticks) rather
// than a date.
func filetimeDuration(ft windows.Filetime) time.Duration {
	return time.Duration(int64(ft.HighDateTime)<<32|int64(ft.LowDateTime)) * 100
}
