package main

// The WebUI listener (#185): always on loopback once a secret is set, on
// every address with remote access, and the non-secret file that tells
// `open` (the app-menu launcher) where it is.

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
)

// webUIURLFile is the file in the runtime folder (paths.Run) that holds
// the local WebUI address while the daemon serves it: world-readable and
// never anything but the URL, since config.json (0600, root) is not
// readable by the desktop user who runs `open`.
const webUIURLFile = "webui-url"

// webUIListen is where the WebUI listens for cfg, one listener as on
// Windows: nothing without a secret (the hub API is off too), every
// address with remote access (remote true: any Host, as a Tailscale name
// or a reverse proxy must work), else loopback only with the loopback
// Host check. Either way the pages need the secret login: Linux has no
// tray to trust (service/webui/os_linux.go).
func webUIListen(cfg config.Config) (addr string, remote, ok bool) {
	if cfg.Secret == "" {
		return "", false, false
	}
	port := strconv.Itoa(cfg.Port + 1)
	if cfg.WebUIRemote {
		return ":" + port, true, true
	}
	return "127.0.0.1:" + port, false, true
}

// localWebUIURL is the WebUI as a browser on this machine opens it. It is
// the loopback address with remote access on too: 0.0.0.0 includes it.
func localWebUIURL(webPort int) string {
	return "http://127.0.0.1:" + strconv.Itoa(webPort) + "/"
}

// webUISummary is where the WebUI is for cfg, for `status` and `setup`.
func webUISummary(cfg config.Config) string {
	_, remote, ok := webUIListen(cfg)
	switch {
	case !ok:
		return "WebUI off until a secret is set"
	case remote:
		return fmt.Sprintf("WebUI %s and http://<this host>:%d (remote access on; sign in with the secret)", localWebUIURL(cfg.Port+1), cfg.Port+1)
	}
	return fmt.Sprintf("WebUI %s on this machine only (sign in with the secret)", localWebUIURL(cfg.Port+1))
}

// writeWebUIURL leaves url in dir/webui-url (writeRunFile).
func writeWebUIURL(dir, url string) error { return writeRunFile(dir, webUIURLFile, url) }

// writeRunFile leaves line in dir/name, 0644 whatever the unit's
// UMask=0077 says (the folder is systemd's RuntimeDirectory, 0755). It
// goes through a temporary file so a reader never sees half of it.
func writeRunFile(dir, name, line string) error {
	if dir == "" {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, name+".*")
	if err != nil {
		return err
	}
	_, werr := tmp.WriteString(line + "\n")
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr, os.Chmod(tmp.Name(), 0o644)); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), filepath.Join(dir, name)); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

// removeWebUIURL takes the file away at a stop (systemd removes the
// runtime folder as well; this covers a run outside it).
func removeWebUIURL(dir string) {
	if dir != "" {
		os.Remove(filepath.Join(dir, webUIURLFile))
	}
}

// openTarget is what `open` opens: the daemon's webui-url when it is there
// and is a loopback http URL; else the port from config.json when this
// user can read it; else the default port. running is whether the daemon
// said it serves the WebUI (the file was there).
func openTarget(runDir, configDir string) (url string, running bool) {
	if b, err := os.ReadFile(filepath.Join(runDir, webUIURLFile)); err == nil {
		if u := strings.TrimSpace(string(b)); validLocalURL(u) {
			return u, true
		}
	}
	// config.Load gives the defaults for a file it cannot read (0600 root).
	return localWebUIURL(config.Load(configDir).Port + 1), false
}

// validLocalURL reports whether u is http://127.0.0.1:<port>/ — the only
// thing writeWebUIURL writes, so nothing else in the file is opened.
func validLocalURL(u string) bool {
	rest, ok := strings.CutPrefix(u, "http://127.0.0.1:")
	if !ok {
		return false
	}
	port, ok := strings.CutSuffix(rest, "/")
	if !ok {
		return false
	}
	n, err := strconv.Atoi(port)
	return err == nil && n > 0 && n <= 65535 && strconv.Itoa(n) == port
}

// runOpen is `open`: opens the local WebUI in the desktop's browser
// (the app-menu entry runs it) and prints the URL. launch is xdg-open.
func runOpen(dirs paths, launch func(url string) error, stdout, stderr io.Writer) int {
	url, running := openTarget(dirs.Run, dirs.Config)
	fmt.Fprintln(stdout, url)
	if !running {
		fmt.Fprintln(stderr, "The service does not say it serves the WebUI: set a secret (sudo smartthings-pc-control setup) and check systemctl status smartthings-pc-control.")
	}
	if err := launch(url); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			fmt.Fprintf(stderr, "No browser launcher (xdg-open): open %s yourself.\n", url)
		} else {
			fmt.Fprintf(stderr, "Opening the browser: %v (open %s yourself)\n", err, url)
		}
		return 1
	}
	return 0
}
