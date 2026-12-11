//go:build linux

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// webui-url stays world-readable under the unit's UMask=0077: the desktop
// user's `open` reads it.
func TestWebUIURLReadableUnderUmask(t *testing.T) {
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	dir := t.TempDir()
	if err := writeWebUIURL(dir, localWebUIURL(5002)); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dir, webUIURLFile))
	if err != nil {
		t.Fatal(err)
	}
	if m := fi.Mode().Perm(); m != 0o644 {
		t.Errorf("mode = %o, want 644", m)
	}
}
