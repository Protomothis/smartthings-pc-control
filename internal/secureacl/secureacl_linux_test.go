package secureacl

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestWritePrivateFileIsOwnerOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WritePrivateFile(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("mode %o, want 600", perm)
	}
	if changed, err := LockFile(path); err != nil || changed {
		t.Errorf("LockFile again = %v, %v", changed, err)
	}
}

func TestCreatePrivateFileRefusesExisting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "crash.txt")
	f, err := CreatePrivateFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err := CreatePrivateFile(path); !errors.Is(err, os.ErrExist) {
		t.Errorf("second create: %v", err)
	}
}

func TestLockableRefusesSharedFolders(t *testing.T) {
	for _, dir := range []string{"/", "/etc", "/var/lib/", "relative"} {
		if err := Lockable(dir); !errors.Is(err, ErrNotDedicated) {
			t.Errorf("Lockable(%q) = %v", dir, err)
		}
	}
	if err := Lockable(t.TempDir()); err != nil {
		t.Errorf("own folder: %v", err)
	}
}

func TestOthersWithWrite(t *testing.T) {
	for _, c := range []struct {
		perm     os.FileMode
		uid, gid uint32
		allowed  []string
		want     string
	}{
		{0o755, 0, 0, nil, ""},
		{0o777, 0, 0, nil, "other"},
		{0o775, 0, 100, nil, "gid:100"},
		{0o775, 0, 0, nil, ""},
		{0o755, 1000, 1000, nil, "uid:1000"},
		{0o755, 1000, 1000, []string{"1000"}, ""},
	} {
		if got := othersWithWrite(c.perm, c.uid, c.gid, c.allowed); got != c.want {
			t.Errorf("%o uid %d gid %d %v = %q, want %q", c.perm, c.uid, c.gid, c.allowed, got, c.want)
		}
	}
}
