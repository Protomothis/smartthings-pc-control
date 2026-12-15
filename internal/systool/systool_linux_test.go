package systool

import (
	"context"
	"path/filepath"
	"testing"
)

// A tool is never looked up on PATH: a folder put first on PATH must not
// change what runs.
func TestCommandIgnoresPath(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, c := range [][]string{
		Command(Systemctl, "is-system-running").Args,
		CommandContext(context.Background(), Ethtool, "eth0").Args,
		Command("no-such-tool").Args,
	} {
		if !filepath.IsAbs(c[0]) {
			t.Errorf("argv[0] %q is not absolute", c[0])
		}
	}
}
