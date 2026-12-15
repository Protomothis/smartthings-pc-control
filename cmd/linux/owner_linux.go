//go:build linux

package main

import (
	"fmt"
	"os"
	"syscall"
)

// keepDirOwner gives file the owner of dir when this process runs as root
// and they differ: `sudo smartthings-pc-control setup` on an install that
// runs as the stpc user (install.sh --user stpc hands the folder to it)
// must leave config.json readable by that user. As anyone else, or when
// they already match, it does nothing; the daemon never needs it (it owns
// what it writes, and the unit gives root no CAP_CHOWN).
func keepDirOwner(dir, file string) error {
	if os.Geteuid() != 0 {
		return nil
	}
	di, err := os.Stat(dir)
	if err != nil {
		return err
	}
	fi, err := os.Lstat(file)
	if err != nil {
		return err
	}
	ds, ok1 := di.Sys().(*syscall.Stat_t)
	fs, ok2 := fi.Sys().(*syscall.Stat_t)
	if !ok1 || !ok2 {
		return fmt.Errorf("no owner information for %s", file)
	}
	if ds.Uid == fs.Uid && ds.Gid == fs.Gid {
		return nil
	}
	return os.Lchown(file, int(ds.Uid), int(ds.Gid))
}

// isRoot reports whether this process runs as root.
func isRoot() bool { return os.Geteuid() == 0 }
