package main

// The update notice the SSH login banner shows (#185, linux-agent.md §6.4).
// The daemon's release check writes update-available into the state folder
// when a newer release is out and removes it when there is none; the MOTD
// script (packaging/linux/motd/90-smartthings-pc-control, run by
// update-motd/pam_motd at every login) only reads it, so a login never
// waits on the network or on this binary. `update` removes it after a
// successful install, and the restarted daemon writes it again only if the
// new version is still behind.
//
// Format, one key=value per line (versions only, nothing secret):
//
//	latest=v1.3.1
//	current=v1.3.0-rc2

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Protomothis/smartthings-pc-control/internal/logx"
	"github.com/Protomothis/smartthings-pc-control/internal/release"
)

// updateNoticeName is the notice's file name in the state folder.
const updateNoticeName = "update-available"

// updateNoticePath is the notice in dir ("" when dir is "": not kept).
func updateNoticePath(dir string) string {
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, updateNoticeName)
}

// writeUpdateNotice records that latest is out while current runs. The
// file is 0644 (the unit's UMask=0077 would make it 0600): the folder
// around it is what keeps others out.
func writeUpdateNotice(dir, latest, current string) error {
	p := updateNoticePath(dir)
	if p == "" {
		return nil
	}
	data := []byte("latest=" + latest + "\ncurrent=" + current + "\n")
	if old, err := os.ReadFile(p); err == nil && bytes.Equal(old, data) {
		return nil
	}
	return replaceFile(p, data, 0o644)
}

// clearUpdateNotice removes the notice; a missing one is not an error.
func clearUpdateNotice(dir string) error {
	p := updateNoticePath(dir)
	if p == "" {
		return nil
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// readUpdateNotice returns the notice's versions ("" when there is none).
func readUpdateNotice(dir string) (latest, current string) {
	p := updateNoticePath(dir)
	if p == "" {
		return "", ""
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return "", ""
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if !ok {
			continue
		}
		switch k {
		case "latest":
			latest = v
		case "current":
			current = v
		}
	}
	return latest, current
}

// syncUpdateNotice follows one successful release lookup: the notice
// exists exactly while latest is newer than current.
func syncUpdateNotice(dir, current, latest string, newer bool) {
	var err error
	if newer {
		err = writeUpdateNotice(dir, latest, current)
	} else {
		err = clearUpdateNotice(dir)
	}
	if err != nil {
		logx.Printf("WARNING: login update notice %s: %v", updateNoticePath(dir), err)
	}
}

// pruneUpdateNotice settles, at the daemon's start, a notice an earlier
// version wrote: gone once this version has caught up (installed by apt,
// install.sh or update), else rewritten with this version as current.
func pruneUpdateNotice(dir, current string) {
	latest, _ := readUpdateNotice(dir)
	if latest == "" {
		if err := clearUpdateNotice(dir); err != nil {
			logx.Printf("WARNING: login update notice %s: %v", updateNoticePath(dir), err)
		}
		return
	}
	syncUpdateNotice(dir, current, latest, release.IsNewer(current, latest))
}

// clearUpdateNoticeAfterInstall is update's last step: the login banner
// stops asking for an update that is done.
func (u *updater) clearUpdateNoticeAfterInstall() {
	if u.stateDir == "" {
		return
	}
	if err := clearUpdateNotice(u.path(u.stateDir)); err != nil {
		fmt.Fprintf(u.stderr, "update: could not remove the login notice: %v\n", err)
	}
}
