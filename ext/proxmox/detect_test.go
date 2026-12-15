package proxmox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	dpkgPVE = `Package: pve-manager
Status: install ok installed
Priority: optional
Version: 9.3.1
Description: Proxmox Virtual Environment Management Tools
 A continuation line: Package: not-this

Package: proxmox-ve
Status: install ok installed
Version: 9.3.0
`
	dpkgPBS = `Package: proxmox-backup-server
Status: install ok installed
Version: 4.0.11
`
	dpkgRemoved = `Package: pve-manager
Status: deinstall ok config-files
Version: 9.3.1
`
	mountFuse = `22 1 8:1 / / rw,relatime shared:1 - ext4 /dev/sda1 rw
36 25 0:32 / /etc/pve rw,nosuid,nodev,relatime shared:13 - fuse /dev/fuse rw,user_id=0,group_id=0,default_permissions,allow_other
`
	mountExt4 = `22 1 8:1 / / rw,relatime shared:1 - ext4 /dev/sda1 rw
`
	mountOther = `36 25 0:32 / /etc/pve2 rw,nosuid shared:13 - fuse /dev/fuse rw
37 25 0:33 / /etc/pve rw shared:14 - tmpfs tmpfs rw
`
)

// fakeRoot writes a machine under a temporary root: dpkg's status file,
// mountinfo, and /etc/pve/local pointing at link ("" for none).
func fakeRoot(t *testing.T, dpkg, mounts, link string) string {
	t.Helper()
	root := t.TempDir()
	write := func(rel, text string) {
		if text == "" {
			return
		}
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("var/lib/dpkg/status", dpkg)
	write("proc/self/mountinfo", mounts)
	links[filepath.Join(root, "etc/pve/local")] = link
	return root
}

// links are the fake /etc/pve/local targets (a symlink needs a privilege on
// Windows); readLink reads them during the tests.
var links = map[string]string{}

func TestMain(m *testing.M) {
	readLink = func(p string) (string, error) {
		if l := links[p]; l != "" {
			return l, nil
		}
		return "", os.ErrNotExist
	}
	os.Exit(m.Run())
}

// The three facts only a running Proxmox VE node has; anything less is
// absent (no pve-manager: a guest, PBS, plain Debian) or not ready.
func TestDetect(t *testing.T) {
	cases := []struct {
		name               string
		dpkg, mounts, link string
		state, node, ver   string
	}{
		{"plain Debian / a container guest", "", mountExt4, "", StateAbsent, "", ""},
		{"Proxmox Backup Server", dpkgPBS, mountExt4, "", StateAbsent, "", ""},
		{"pve-manager removed, config kept", dpkgRemoved, mountFuse, "nodes/pve", StateAbsent, "", ""},
		{"booting: pmxcfs not mounted", dpkgPVE, mountExt4, "", StateNotReady, "", "9.3.1"},
		{"/etc/pve not fuse", dpkgPVE, mountOther, "nodes/pve", StateNotReady, "", "9.3.1"},
		{"no mountinfo", dpkgPVE, "", "nodes/pve", StateNotReady, "", "9.3.1"},
		{"local points elsewhere", dpkgPVE, mountFuse, "../tmp", StateNotReady, "", "9.3.1"},
		{"ready", dpkgPVE, mountFuse, "nodes/protomox", StateReady, "protomox", "9.3.1"},
	}
	for _, c := range cases {
		d := Detect(fakeRoot(t, c.dpkg, c.mounts, c.link))
		if d.State != c.state || d.Version != c.ver {
			t.Errorf("%s: %+v, want %s %s", c.name, d, c.state, c.ver)
		}
		if c.node != "" && d.Node != c.node {
			t.Errorf("%s: node %q, want %q", c.name, d.Node, c.node)
		}
		if (d.State == StateNotReady) != (d.Reason != "") {
			t.Errorf("%s: reason %q", c.name, d.Reason)
		}
	}
}

func TestDpkgVersionLastStanza(t *testing.T) {
	// No blank line after the last stanza.
	v, ok := dpkgVersionIn(strings.NewReader("Package: a\nStatus: install ok installed\nVersion: 1\n\nPackage: pve-manager\nStatus: install ok installed\nVersion: 8.4.1"), "pve-manager")
	if !ok || v != "8.4.1" {
		t.Errorf("= %q %v", v, ok)
	}
	if got := unescapeMount(`/mnt/with\040space`); got != "/mnt/with space" {
		t.Errorf("unescape = %q", got)
	}
}
