package secureacl

// Linux (#185): file modes stand in for the Windows DACLs. The daemon's
// folders (/etc/smartthings-pc-control, /var/lib/smartthings-pc-control)
// belong to its own user, so "SYSTEM and Administrators only" becomes
// "owner only": 0600 for files, 0700 for the folder. root can read them
// anyway, as Administrators can on Windows.

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

const (
	privateFileMode fs.FileMode = 0o600
	privateDirMode  fs.FileMode = 0o700
)

// Apply makes dir owner-only (0700). Files below it are not walked: the
// private ones are written 0600 on their own, and nothing else the daemon
// keeps there is secret. changed is false when dir already had that mode.
func Apply(dir string) (changed bool, err error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		return false, fmt.Errorf("%s is not a folder", dir)
	}
	if info.Mode().Perm() == privateDirMode {
		return false, nil
	}
	if err := os.Chmod(dir, privateDirMode); err != nil {
		return false, err
	}
	return true, nil
}

// LockInstallDir checks that dir is a folder only this app uses (see
// Lockable) and then Applies the owner-only mode to it.
func LockInstallDir(dir string) (changed bool, err error) {
	if err := Lockable(dir); err != nil {
		return false, err
	}
	return Apply(dir)
}

// sharedDirs are folders other programs and users rely on; tightening one
// would lock them out.
var sharedDirs = []string{
	"/", "/bin", "/boot", "/dev", "/etc", "/home", "/lib", "/lib64", "/media",
	"/mnt", "/opt", "/proc", "/root", "/run", "/sbin", "/srv", "/sys", "/tmp",
	"/usr", "/usr/local", "/var", "/var/lib", "/var/log", "/var/tmp",
}

// Lockable returns nil when dir looks like a folder only this app uses. The
// error wraps ErrNotDedicated and says why.
func Lockable(dir string) error {
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("%w: %s (not an absolute path)", ErrNotDedicated, dir)
	}
	clean := filepath.Clean(dir)
	for _, s := range sharedDirs {
		if clean == s {
			return fmt.Errorf("%w: %s (shared system folder)", ErrNotDedicated, dir)
		}
	}
	n := 0
	return filepath.WalkDir(clean, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == clean {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%w: %s (contains a link: %s)", ErrNotDedicated, dir, path)
		}
		if n++; n > MaxEntries {
			return fmt.Errorf("%w: %s (more than %d files and folders)", ErrNotDedicated, dir, MaxEntries)
		}
		return nil
	})
}

// LockFile makes path owner-only (0600). changed is false when it already
// was. A missing file is fs.ErrNotExist; a symlink is refused.
func LockFile(path string) (changed bool, err error) {
	info, err := os.Lstat(path)
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("%s is not a regular file", path)
	}
	if info.Mode().Perm() == privateFileMode {
		return false, nil
	}
	if err := os.Chmod(path, privateFileMode); err != nil {
		return false, err
	}
	return true, nil
}

// WritePrivateFile writes data to path like os.WriteFile, but owner-only:
// an existing file is locked before it is truncated, a new one is created
// 0600. An error that wraps ErrNotPrivate means the data was written all
// the same.
func WritePrivateFile(path string, data []byte) error {
	_, lockErr := LockFile(path)
	if os.IsNotExist(lockErr) {
		lockErr = nil
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, privateFileMode)
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	cerr := f.Close()
	if werr != nil {
		return werr
	}
	if cerr != nil {
		return cerr
	}
	if lockErr != nil {
		return fmt.Errorf("%w: %w", ErrNotPrivate, lockErr)
	}
	return nil
}

// CreatePrivateFile creates a new 0600 file at path and returns it open for
// writing. An existing file is an error that matches fs.ErrExist.
func CreatePrivateFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, privateFileMode)
}

// NonAdminWritable reports whether every ordinary user may write to path:
// it is writable by others, or by a group other than root's. The owner is
// not weighed, as on Windows.
func NonAdminWritable(path string) (bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	perm := info.Mode().Perm()
	if perm&0o002 != 0 {
		return true, nil
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && perm&0o020 != 0 && st.Gid != 0, nil
}

// WritableByOthers reports who besides root, path's owner and the allowed
// users (decimal uids) may write to path: "other", "gid:<n>" or
// "uid:<n>"; "" when nobody.
func WritableByOthers(path string, allowed ...string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", fmt.Errorf("%s: no owner information", path)
	}
	return othersWithWrite(info.Mode().Perm(), st.Uid, st.Gid, allowed), nil
}

// othersWithWrite is the decision WritableByOthers makes on a file's mode
// and owner.
func othersWithWrite(perm fs.FileMode, uid, gid uint32, allowed []string) string {
	switch {
	case perm&0o002 != 0:
		return "other"
	case perm&0o020 != 0 && gid != 0:
		return "gid:" + strconv.FormatUint(uint64(gid), 10)
	}
	if uid == 0 {
		return ""
	}
	owner := strconv.FormatUint(uint64(uid), 10)
	for _, a := range allowed {
		if a == owner {
			return ""
		}
	}
	return "uid:" + owner
}
