package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
)

// #198: which channel `update` uses and what its first line says: the
// flag for this run, then the setting (config.json for root, the running
// daemon for anyone else), then stable.
func TestUpdateChannelPrecedence(t *testing.T) {
	g := newFakeGitHub(t)
	for _, tc := range []struct {
		name     string
		root     bool
		config   string // config.json content; "" none, "-" unreadable
		daemon   string // the daemon's update-channel file; "" none
		args     []string
		first    string
		code     int
		contains string
	}{
		{"root, config pre", true, `{"update_channel":"pre"}`, "", []string{"--check"}, "Channel:   pre (config.json)", exitUpdateAvailable, "v1.4.0-rc1 (prerelease)"},
		{"root, no config", true, "", "", []string{"--check"}, "Channel:   stable (config.json)", 0, "Up to date."},
		{"root ignores the daemon", true, `{"update_channel":"stable"}`, "pre", []string{"--check"}, "Channel:   stable (config.json)", 0, "Up to date."},
		{"--stable beats config", true, `{"update_channel":"pre"}`, "", []string{"--check", "--stable"}, "Channel:   stable (--stable, this run only)", 0, "Up to date."},
		{"--pre beats config", true, `{"update_channel":"stable"}`, "pre", []string{"--check", "--pre"}, "Channel:   pre (--pre, this run only)", exitUpdateAvailable, "update --pre\n"},
		{"user asks the daemon", false, "-", "pre", []string{"--check"}, "Channel:   pre (the running service)", exitUpdateAvailable, "Update available: sudo smartthings-pc-control update\n"},
		{"user, no daemon", false, "-", "", []string{"--check"}, "Channel:   stable (default)", 0, "config.json is root's"},
		{"user, bad daemon file", false, "-", "nightly", []string{"--check"}, "Channel:   stable (default)", 0, "Up to date."},
		{"user, readable config", false, `{"update_channel":"pre"}`, "", []string{"--check"}, "Channel:   pre (config.json)", exitUpdateAvailable, "v1.4.0-rc1"},
		{"pinned", false, "", "", []string{"--check", "--version", "v1.3.1"}, "Channel:   not used (--version v1.3.1)", 0, "Up to date."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u, out, errOut := testUpdater(t, g, &fakeCmds{}, "")
			u.version = "v1.3.1"
			u.isRoot = func() bool { return tc.root }
			u.configDir, u.runDir = t.TempDir(), t.TempDir()
			switch tc.config {
			case "":
			case "-":
				// config.json is root's: a folder stands in for a file this
				// user cannot read (ReadFile fails, not with ErrNotExist).
				os.Mkdir(filepath.Join(u.configDir, config.FileName), 0o755)
			default:
				os.WriteFile(filepath.Join(u.configDir, config.FileName), []byte(tc.config), 0o600)
			}
			if tc.daemon != "" {
				os.WriteFile(filepath.Join(u.runDir, updateChannelFile), []byte(tc.daemon+"\n"), 0o644)
			}
			code := runUpdate(context.Background(), u, tc.args)
			if code != tc.code {
				t.Errorf("exit %d, want %d; stderr %q", code, tc.code, errOut.String())
			}
			first, _, _ := strings.Cut(out.String(), "\n")
			if first != tc.first {
				t.Errorf("first line %q, want %q", first, tc.first)
			}
			if !strings.Contains(out.String(), tc.contains) {
				t.Errorf("output %q lacks %q", out.String(), tc.contains)
			}
		})
	}
}

// `update --channel` saves (root), keeps the other settings, then checks
// by the saved channel; a running daemon on another channel gets a
// restart hint.
func TestUpdateChannelSave(t *testing.T) {
	g := newFakeGitHub(t)
	u, out, errOut := testUpdater(t, g, &fakeCmds{}, "")
	u.version = "v1.3.1"
	u.configDir, u.runDir = t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(u.configDir, config.FileName), []byte(`{"port": 6001, "secret": "keep"}`), 0o600)
	writeUpdateChannel(u.runDir, "stable")
	if code := runUpdate(context.Background(), u, []string{"--channel", "PRE"}); code != exitUpdateAvailable {
		t.Fatalf("exit %d; stderr %q", code, errOut.String())
	}
	cfg := config.Load(u.configDir)
	if cfg.UpdateChannel != "pre" || cfg.Port != 6001 || cfg.Secret != "keep" {
		t.Errorf("saved %+v", cfg)
	}
	lines := strings.Split(out.String(), "\n")
	if want := "Channel:   pre (--channel, saved to " + filepath.Join(u.configDir, config.FileName) + ")"; lines[0] != want {
		t.Errorf("first line %q, want %q", lines[0], want)
	}
	if lines[1] != "Restarted smartthings-pc-control so it uses the pre channel." {
		t.Errorf("second line %q", lines[1])
	}

	// Not root: nothing saved.
	u2, _, errOut2 := testUpdater(t, g, &fakeCmds{}, "")
	u2.configDir = t.TempDir()
	u2.isRoot = func() bool { return false }
	if code := runUpdate(context.Background(), u2, []string{"--channel", "pre"}); code != 1 || !strings.Contains(errOut2.String(), "needs root") {
		t.Errorf("non-root: exit %d, stderr %q", code, errOut2.String())
	}
	if _, err := os.Stat(filepath.Join(u2.configDir, config.FileName)); err == nil {
		t.Error("non-root saved config.json")
	}
	// A config.json that does not parse is not overwritten with defaults.
	os.WriteFile(filepath.Join(u.configDir, config.FileName), []byte(`{"port": `), 0o600)
	if code := runUpdate(context.Background(), u, []string{"--channel", "stable"}); code != 1 {
		t.Errorf("broken config: exit %d", code)
	}
	if b, _ := os.ReadFile(filepath.Join(u.configDir, config.FileName)); string(b) != `{"port": ` {
		t.Errorf("broken config rewritten: %s", b)
	}
}

func TestUpdateChannelFlags(t *testing.T) {
	for _, args := range [][]string{
		{"--pre", "--stable"},
		{"--channel", "nightly"},
		{"--channel", "pre", "--pre"},
		{"--channel", "pre", "--version", "v1.3.1"},
		{"--channel", "stable", "--force"},
	} {
		var errOut strings.Builder
		if _, err := parseUpdateFlags(args, &errOut); err == nil {
			t.Errorf("%q accepted", args)
		}
	}
	o, err := parseUpdateFlags([]string{"--channel", " Stable "}, &strings.Builder{})
	if err != nil || o.channel != "stable" || !o.check {
		t.Errorf("--channel Stable = %+v, %v", o, err)
	}
}

// After `update --channel` an active service is restarted (try-restart),
// so a later WebUI save cannot write the old channel back; no systemd, a
// stopped service or a failed restart leave the hint instead.
func TestUpdateChannelRestart(t *testing.T) {
	g := newFakeGitHub(t)
	const hint = "The running service announces stable releases until it restarts: sudo systemctl restart smartthings-pc-control"
	for _, tc := range []struct {
		name     string
		cmds     *fakeCmds
		noSysctl bool
		calls    string
		second   string
	}{
		{"active", &fakeCmds{}, false, "systemctl is-active --quiet smartthings-pc-control\nsystemctl try-restart smartthings-pc-control", "Restarted smartthings-pc-control so it uses the pre channel."},
		{"stopped", &fakeCmds{inactive: true}, false, "systemctl is-active --quiet smartthings-pc-control", hint},
		{"no systemd", &fakeCmds{}, true, "", hint},
		{"restart fails", &fakeCmds{}, false, "", hint},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u, out, _ := testUpdater(t, g, tc.cmds, "")
			u.version = "v1.3.1"
			u.configDir, u.runDir = t.TempDir(), t.TempDir()
			writeUpdateChannel(u.runDir, "stable")
			if tc.noSysctl {
				u.lookPath = func(string) (string, error) { return "", errors.New("not found") }
			}
			if tc.name == "restart fails" {
				// is-active answers, try-restart fails.
				u.run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
					if len(args) > 0 && args[0] == "try-restart" {
						return []byte("Job failed"), errors.New("exit status 1")
					}
					return nil, nil
				}
			}
			runUpdate(context.Background(), u, []string{"--channel", "pre"})
			lines := strings.Split(out.String(), "\n")
			if len(lines) < 2 || lines[1] != tc.second {
				t.Errorf("output %q, want second line %q", out.String(), tc.second)
			}
			if tc.calls != "" || tc.noSysctl {
				if got := tc.cmds.joined(); got != tc.calls {
					t.Errorf("ran %q, want %q", got, tc.calls)
				}
			}
		})
	}
}
