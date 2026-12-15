package systool

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
)

// The Linux tools the client may start, by file name.
const (
	Ethtool   = "ethtool"
	Systemctl = "systemctl"
)

// systemDirs are searched in order for a tool. PATH is never used: the
// daemon may run as root, and a writable folder early on PATH would then
// decide what runs.
var systemDirs = []string{"/usr/sbin", "/usr/bin", "/sbin", "/bin"}

// Path is the absolute path of a tool in the first system folder that has
// it; /usr/bin/<tool> when none does, so the start fails with "not found"
// rather than running something else.
func Path(tool string) string {
	for _, d := range systemDirs {
		p := filepath.Join(d, tool)
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return filepath.Join("/usr/bin", tool)
}

// Command is exec.Command for a system tool, by absolute path.
func Command(tool string, args ...string) *exec.Cmd {
	return exec.Command(Path(tool), args...)
}

// CommandContext is exec.CommandContext for a system tool.
func CommandContext(ctx context.Context, tool string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, Path(tool), args...)
}
