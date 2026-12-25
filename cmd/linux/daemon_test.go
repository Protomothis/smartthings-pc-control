package main

import (
	"context"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
	"github.com/Protomothis/smartthings-pc-control/service/core"
)

func newTestDaemon(t *testing.T, plat *fakePlatform) (*daemon, chan string) {
	t.Helper()
	d := newDaemon(plat, "dev", paths{Config: t.TempDir(), State: filepath.Join(t.TempDir(), "state"), Run: t.TempDir()})
	d.poll = 20 * time.Millisecond
	d.ssdp = false
	d.externalIP = func() string { return "" }
	addrs := make(chan string, 2)
	d.listen = func(string) (net.Listener, error) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err == nil {
			addrs <- ln.Addr().String()
		}
		return ln, err
	}
	return d, addrs
}

// Without a secret the daemon does not exit (the packages start it right
// after installing): it says it is ready, waits, and starts once setup
// has written one. A stop is then clean, and the next start knows it.
func TestDaemonWaitsForSetupThenServes(t *testing.T) {
	plat := newFakePlatform()
	plat.jobs = "812 reboot.target start waiting\n"
	d, addrs := newTestDaemon(t, plat)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- d.run(ctx) }()

	// It has said that it waits; then a few polls' time to do it wrong.
	for deadline := time.Now().Add(10 * time.Second); len(plat.notes()) < 2 && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(5 * d.poll)
	select {
	case <-d.started:
		t.Fatal("served without a secret")
	case code := <-done:
		t.Fatalf("exited (%d) without a secret", code)
	default:
	}
	if n := plat.notes(); len(n) < 2 || n[0] != "READY=1" || !strings.Contains(n[1], "setup") {
		t.Errorf("sd_notify before setup = %v", n)
	}

	cfg := config.Default()
	cfg.Secret = testSecret
	cfg.UpdateChannel = "pre"
	if err := writeConfig(d.dirs.Config, cfg); err != nil {
		t.Fatal(err)
	}
	select {
	case <-d.started:
	case <-time.After(10 * time.Second):
		t.Fatal("did not start after setup")
	}
	addr := <-addrs
	req, _ := http.NewRequest("GET", "http://"+addr+"/st/v1/status", nil)
	req.Header.Set("X-PC-Secret", testSecret)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	// A plain user's `update --check` learns the channel from here (#198).
	if ch, ok := daemonChannel(d.dirs.Run); ch != "pre" || !ok {
		t.Errorf("update-channel = %q %v", ch, ok)
	}
	d.agent.saveConfig(func() config.Config { c := d.agent.config(); c.UpdateChannel = "stable"; return c }())
	if ch, _ := daemonChannel(d.dirs.Run); ch != "stable" {
		t.Errorf("update-channel after a save = %q", ch)
	}

	cancel()
	select {
	case code := <-done:
		if code != 0 {
			t.Errorf("exit code %d", code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("did not stop")
	}
	if _, ok := daemonChannel(d.dirs.Run); ok {
		t.Error("update-channel left after the stop")
	}
	if n := plat.notes(); n[len(n)-1] != "STOPPING=1" {
		t.Errorf("sd_notify = %v", n)
	}
	if got := d.stopReason(); got != "restart" {
		t.Errorf("stop reason = %q (queued reboot.target)", got)
	}
	st := core.LoadState(filepath.Join(d.dirs.State, core.StateFileName), nil)
	if !st.CleanShutdown {
		t.Error("clean_shutdown not recorded")
	}
}

// A stop before setup ends quietly.
func TestDaemonStopsWhileWaiting(t *testing.T) {
	d, _ := newTestDaemon(t, newFakePlatform())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- d.run(ctx) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case code := <-done:
		if code != 0 {
			t.Errorf("exit %d", code)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("did not stop")
	}
}

func TestDispatchVersionAndUsage(t *testing.T) {
	var out, errb strings.Builder
	Version = "v1.3.0"
	t.Cleanup(func() { Version = "dev" })
	if code := dispatch([]string{"version"}, nil, &out, &errb); code != 0 || !strings.HasPrefix(out.String(), "smartthings-pc-control v1.3.0 ") {
		t.Errorf("version: %d %q", code, out.String())
	}
	if code := dispatch(nil, nil, &out, &errb); code != 2 {
		t.Errorf("no command: %d", code)
	}
	if code := dispatch([]string{"frobnicate"}, nil, &out, &errb); code != 2 {
		t.Errorf("unknown command: %d", code)
	}
}
