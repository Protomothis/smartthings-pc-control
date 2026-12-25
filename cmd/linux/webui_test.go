package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
)

// The WebUI listener (#185): nothing without a secret, loopback once one
// is set, every address with remote access.
func TestWebUIListen(t *testing.T) {
	cases := []struct {
		name       string
		cfg        config.Config
		addr       string
		remote, ok bool
	}{
		{"no secret", config.Config{Port: 5001}, "", false, false},
		{"no secret, remote on", config.Config{Port: 5001, WebUIRemote: true}, "", false, false},
		{"secret", config.Config{Port: 5001, Secret: "s"}, "127.0.0.1:5002", false, true},
		{"secret, remote on", config.Config{Port: 5001, Secret: "s", WebUIRemote: true}, ":5002", true, true},
		{"other port", config.Config{Port: 6000, Secret: "s"}, "127.0.0.1:6001", false, true},
	}
	for _, c := range cases {
		addr, remote, ok := webUIListen(c.cfg)
		if addr != c.addr || remote != c.remote || ok != c.ok {
			t.Errorf("%s: = %q %v %v, want %q %v %v", c.name, addr, remote, ok, c.addr, c.remote, c.ok)
		}
	}
}

func TestWebUISummary(t *testing.T) {
	if s := webUISummary(config.Config{Port: 5001}); !strings.Contains(s, "off") {
		t.Errorf("no secret: %q", s)
	}
	if s := webUISummary(config.Config{Port: 5001, Secret: "s"}); !strings.Contains(s, "http://127.0.0.1:5002/") || strings.Contains(s, "<this host>") {
		t.Errorf("local: %q", s)
	}
	if s := webUISummary(config.Config{Port: 5001, Secret: "s", WebUIRemote: true}); !strings.Contains(s, "http://127.0.0.1:5002/") || !strings.Contains(s, "<this host>:5002") {
		t.Errorf("remote: %q", s)
	}
}

func TestValidLocalURL(t *testing.T) {
	for u, want := range map[string]bool{
		"http://127.0.0.1:5002/":      true,
		"http://127.0.0.1:65535/":     true,
		"http://127.0.0.1:5002":       false,
		"http://127.0.0.1:0/":         false,
		"http://127.0.0.1:65536/":     false,
		"http://127.0.0.1:05002/":     false,
		"http://127.0.0.1:5002/x":     false,
		"https://127.0.0.1:5002/":     false,
		"http://evil.example:5002/":   false,
		"http://127.0.0.1:5002@evil/": false,
		"file:///etc/shadow":          false,
		"http://127.0.0.1:5002/\nfoo": false,
		"":                            false,
	} {
		if got := validLocalURL(u); got != want {
			t.Errorf("validLocalURL(%q) = %v, want %v", u, got, want)
		}
	}
}

// `open` takes the daemon's webui-url first, then config.json, then the
// default port; a file with anything but a loopback URL is not opened.
func TestOpenTarget(t *testing.T) {
	run, cfgDir := t.TempDir(), t.TempDir()
	if u, running := openTarget(run, cfgDir); u != "http://127.0.0.1:5002/" || running {
		t.Errorf("nothing there = %q %v, want the default port", u, running)
	}
	if err := writeConfig(cfgDir, config.Config{Port: 7000, Secret: "s"}); err != nil {
		t.Fatal(err)
	}
	if u, running := openTarget(run, cfgDir); u != "http://127.0.0.1:7001/" || running {
		t.Errorf("config only = %q %v, want port 7001", u, running)
	}
	if err := writeWebUIURL(run, localWebUIURL(8001)); err != nil {
		t.Fatal(err)
	}
	if u, running := openTarget(run, cfgDir); u != "http://127.0.0.1:8001/" || !running {
		t.Errorf("webui-url = %q %v, want the daemon's", u, running)
	}
	if err := os.WriteFile(filepath.Join(run, webUIURLFile), []byte("http://evil.example/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if u, running := openTarget(run, cfgDir); u != "http://127.0.0.1:7001/" || running {
		t.Errorf("bad webui-url = %q %v, want config.json's", u, running)
	}
	removeWebUIURL(run)
	if _, err := os.Stat(filepath.Join(run, webUIURLFile)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("webui-url after remove: %v", err)
	}
}

func TestWriteWebUIURLMakesFolderAndLeavesNoTemp(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "run")
	if err := writeWebUIURL(dir, "http://127.0.0.1:5002/"); err != nil {
		t.Fatal(err)
	}
	ents, err := os.ReadDir(dir)
	if err != nil || len(ents) != 1 || ents[0].Name() != webUIURLFile {
		t.Fatalf("folder = %v %v, want webui-url alone", ents, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, webUIURLFile)); string(b) != "http://127.0.0.1:5002/\n" {
		t.Errorf("content = %q", b)
	}
	if err := writeWebUIURL("", "x"); err != nil {
		t.Errorf("no folder: %v", err)
	}
}

func TestRunOpen(t *testing.T) {
	dirs := paths{Config: t.TempDir(), Run: t.TempDir()}
	if err := writeWebUIURL(dirs.Run, localWebUIURL(5002)); err != nil {
		t.Fatal(err)
	}
	var opened string
	var out, errb strings.Builder
	if code := runOpen(dirs, func(u string) error { opened = u; return nil }, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if opened != "http://127.0.0.1:5002/" || strings.TrimSpace(out.String()) != opened || errb.Len() != 0 {
		t.Errorf("opened %q, out %q, err %q", opened, out.String(), errb.String())
	}

	removeWebUIURL(dirs.Run)
	out.Reset()
	errb.Reset()
	missing := &exec.Error{Name: "xdg-open", Err: exec.ErrNotFound}
	if code := runOpen(dirs, func(string) error { return missing }, &out, &errb); code != 1 {
		t.Errorf("no xdg-open: exit %d", code)
	}
	if !strings.Contains(errb.String(), "does not say it serves") || !strings.Contains(errb.String(), "xdg-open") {
		t.Errorf("stderr = %q", errb.String())
	}
}

// With a secret and remote access off the daemon serves the WebUI on
// loopback (one listener, the loopback Host check) and leaves webui-url;
// the stop takes it away.
func TestDaemonServesLocalWebUI(t *testing.T) {
	d := newDaemon(newFakePlatform(), "dev", paths{Config: t.TempDir(), State: t.TempDir(), Run: t.TempDir()})
	d.poll = 20 * time.Millisecond
	d.ssdp = false
	d.externalIP = func() string { return "" }
	var mu sync.Mutex
	asked := map[string]string{} // requested address -> real one
	d.listen = func(addr string) (net.Listener, error) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err == nil {
			mu.Lock()
			asked[addr] = ln.Addr().String()
			mu.Unlock()
		}
		return ln, err
	}
	cfg := config.Default()
	cfg.Secret = testSecret
	if err := writeConfig(d.dirs.Config, cfg); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- d.run(ctx) }()
	select {
	case <-d.started:
	case <-time.After(10 * time.Second):
		t.Fatal("did not start")
	}
	mu.Lock()
	real, ok := asked["127.0.0.1:5002"]
	n := len(asked)
	mu.Unlock()
	if !ok || n != 2 {
		t.Fatalf("listeners = %v, want the hub API and 127.0.0.1:5002", asked)
	}
	if u, running := openTarget(d.dirs.Run, d.dirs.Config); u != "http://127.0.0.1:5002/" || !running {
		t.Errorf("webui-url = %q %v", u, running)
	}

	get := func(host string) int {
		req, _ := http.NewRequest("GET", "http://"+real+"/login", nil)
		req.Host = host
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if c := get("127.0.0.1:5002"); c != http.StatusOK {
		t.Errorf("login page from 127.0.0.1 = %d", c)
	}
	if c := get("rebound.example:5002"); c != http.StatusForbidden {
		t.Errorf("login page with a foreign Host = %d, want 403", c)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("did not stop")
	}
	if _, err := os.Stat(filepath.Join(d.dirs.Run, webUIURLFile)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("webui-url after the stop: %v", err)
	}
}
