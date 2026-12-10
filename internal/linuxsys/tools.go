package linuxsys

import (
	"fmt"
	"os/exec"
)

// toolPaths are the absolute paths each tool may live at, merged-/usr
// location first. A tool is never looked up on PATH: the service must not
// run whatever a writable PATH entry puts first.
var toolPaths = map[string][]string{
	"systemctl": {"/usr/bin/systemctl", "/bin/systemctl"},
	"busctl":    {"/usr/bin/busctl", "/bin/busctl"},
	"ethtool":   {"/usr/sbin/ethtool", "/sbin/ethtool", "/usr/bin/ethtool"},
}

// toolPath returns the first existing absolute path for a known tool.
// exists is os.Stat-like; it is a parameter for tests.
func toolPath(name string, exists func(string) bool) (string, error) {
	paths, ok := toolPaths[name]
	if !ok {
		return "", fmt.Errorf("linuxsys: unknown tool %q", name)
	}
	for _, p := range paths {
		if exists(p) {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s: %w", name, exec.ErrNotFound)
}
