package crashdump

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// sessionOf is the header's session: the Windows session pid runs in, "?"
// when it cannot be read.
func sessionOf(pid int) string {
	var session uint32
	if windows.ProcessIdToSessionId(uint32(pid), &session) != nil {
		return "?"
	}
	return fmt.Sprint(session)
}
