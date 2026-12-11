//go:build linux

package main

import "os/exec"

// openBrowser hands url to the desktop's browser through xdg-open, in the
// user's own session (the app-menu entry runs `open` as that user). It
// waits for xdg-open, which returns once the browser has the URL (or, with
// a browser it starts itself, when that exits; harmless for a launcher).
func openBrowser(url string) error {
	return exec.Command("xdg-open", url).Run()
}
