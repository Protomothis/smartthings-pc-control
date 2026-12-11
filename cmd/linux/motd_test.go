package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func noticeExists(dir string) bool {
	_, err := os.Stat(updateNoticePath(dir))
	return err == nil
}

// The notice exists exactly while the last lookup saw a newer release.
func TestSyncUpdateNotice(t *testing.T) {
	dir := t.TempDir()
	syncUpdateNotice(dir, "v1.3.0-rc2", "v1.3.1", true)
	if latest, current := readUpdateNotice(dir); latest != "v1.3.1" || current != "v1.3.0-rc2" {
		t.Fatalf("notice = %q/%q", latest, current)
	}
	if runtime.GOOS == "linux" {
		if fi, err := os.Stat(updateNoticePath(dir)); err != nil || fi.Mode().Perm() != 0o644 {
			t.Errorf("mode = %v, %v; want 0644", fi.Mode(), err)
		}
	}
	syncUpdateNotice(dir, "v1.3.0-rc2", "v1.3.1", false)
	if noticeExists(dir) {
		t.Error("an up-to-date lookup kept the notice")
	}
	// Clearing twice, or with no folder, is quiet.
	if err := clearUpdateNotice(dir); err != nil {
		t.Error(err)
	}
	syncUpdateNotice("", "v1.3.0", "v1.3.1", true)
}

// At the start a daemon keeps the notice only while it is still behind.
func TestPruneUpdateNotice(t *testing.T) {
	for _, tc := range []struct {
		name, body, version string
		keep                bool
		current             string
	}{
		{"still behind", "latest=v1.3.1\ncurrent=v1.3.0\n", "v1.3.0", true, "v1.3.0"},
		{"updated past it", "latest=v1.3.1\ncurrent=v1.3.0\n", "v1.3.1", false, ""},
		{"updated, still behind", "latest=v1.3.2\ncurrent=v1.3.0\n", "v1.3.1", true, "v1.3.1"},
		{"garbage", "nonsense\n", "v1.3.0", false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(updateNoticePath(dir), []byte(tc.body), 0o644); err != nil {
				t.Fatal(err)
			}
			pruneUpdateNotice(dir, tc.version)
			if noticeExists(dir) != tc.keep {
				t.Fatalf("kept = %v, want %v", !tc.keep, tc.keep)
			}
			if _, current := readUpdateNotice(dir); tc.keep && current != tc.current {
				t.Errorf("current = %q, want %q", current, tc.current)
			}
		})
	}
	pruneUpdateNotice(t.TempDir(), "v1.3.0") // no notice: nothing happens
}

// The login script against fixture files, where a POSIX sh is at hand
// (Linux CI, Git Bash).
func TestMOTDScript(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	script, err := filepath.Abs(filepath.Join("..", "..", "packaging", "linux", "motd", "90-smartthings-pc-control"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, tc := range []struct {
		name, body, bin, want string
	}{
		{"no file", "", "", ""},
		{"up to date", "latest=v1.3.1\ncurrent=v1.3.1\n", "", ""},
		{"no current", "latest=v1.3.1\n", "", ""},
		{"package removed", "latest=v1.3.1\ncurrent=v1.3.0\n", "/nonexistent/smartthings-pc-control", ""},
		{"not a version", "latest=$(reboot)\ncurrent=v1.3.0\n", "", ""},
		{"update available", "latest=v1.3.1\ncurrent=v1.3.0-rc2\n", "",
			"\n SmartThings PC Control: 새 버전 v1.3.1 (지금 v1.3.0-rc2)\n   업데이트: sudo smartthings-pc-control update\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(dir, tc.name)
			if tc.body != "" {
				if err := os.WriteFile(file, []byte(tc.body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command(sh, filepath.ToSlash(script)) //nolint:gosec // the repository's own script
			bin := tc.bin
			if bin == "" {
				bin = filepath.ToSlash(script) // any file stands in for the installed binary
			}
			cmd.Env = append(os.Environ(), "STPC_UPDATE_FILE="+filepath.ToSlash(file), "STPC_BIN="+bin)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("exit: %v: %s", err, out)
			}
			if string(out) != tc.want {
				t.Errorf("output %q, want %q", out, tc.want)
			}
		})
	}
}
