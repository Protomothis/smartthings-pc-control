package proxmox

// Is this machine a Proxmox VE node, and is it ready? (#186) The owner
// asked for an answer that cannot be mistaken, so it rests on three facts
// that only a PVE node has, read from files (no perl, no pveversion):
//
//   - dpkg says pve-manager is installed (/var/lib/dpkg/status). Proxmox
//     Backup Server and a plain Debian have no pve-manager; a container
//     guest has no /etc/pve at all.
//   - /etc/pve is a FUSE mount (/proc/self/mountinfo): pmxcfs, the cluster
//     file system, runs.
//   - /etc/pve/local is the link pmxcfs makes to nodes/<this node>.
//
// No package: absent. The package without the other two (booting, or
// pve-cluster stopped): detected_not_ready, looked at again every 30 s.

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Detection states.
const (
	// StateAbsent: not a Proxmox VE node. The extension shows nothing.
	StateAbsent = "absent"
	// StateNotReady: pve-manager is installed but pmxcfs is not mounted
	// (yet), or /etc/pve/local does not point at a node.
	StateNotReady = "detected_not_ready"
	// StateReady: a Proxmox VE node whose cluster file system runs.
	StateReady = "ready"
)

// Detection is what Detect found.
type Detection struct {
	State string
	// Node is the node's name: /etc/pve/local's target, else the short
	// host name.
	Node string
	// Version is pve-manager's package version ("9.3.1").
	Version string
	// Reason says what is missing while not ready.
	Reason string
}

// Ready reports whether the node is ready.
func (d Detection) Ready() bool { return d.State == StateReady }

// readLink is os.Readlink; the tests give a fake (a symlink needs a
// privilege on Windows).
var readLink = os.Readlink

// Detect looks under root ("/" in production; a fake tree in the tests).
func Detect(root string) Detection {
	ver, ok := dpkgVersion(filepath.Join(root, "var/lib/dpkg/status"), "pve-manager")
	if !ok {
		return Detection{State: StateAbsent}
	}
	d := Detection{State: StateNotReady, Version: ver, Node: shortHostname()}
	if !fuseMounted(filepath.Join(root, "proc/self/mountinfo"), "/etc/pve") {
		d.Reason = "/etc/pve is not mounted (pve-cluster.service not running yet?)"
		return d
	}
	target, err := readLink(filepath.Join(root, "etc/pve/local"))
	node, isNode := strings.CutPrefix(filepath.ToSlash(target), "nodes/")
	if err != nil || !isNode || node == "" || strings.Contains(node, "/") {
		d.Reason = "/etc/pve/local does not point at nodes/<node>"
		return d
	}
	d.State, d.Node, d.Reason = StateReady, node, ""
	return d
}

// dpkgVersion is pkg's version when dpkg's status file says it is
// installed ("install ok installed").
func dpkgVersion(path, pkg string) (string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	return dpkgVersionIn(f, pkg)
}

func dpkgVersionIn(r io.Reader, pkg string) (string, bool) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	var name, status, version string
	check := func() (string, bool) {
		if name == pkg && status == "install ok installed" {
			return version, true
		}
		return "", false
	}
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			if v, ok := check(); ok {
				return v, true
			}
			name, status, version = "", "", ""
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok || strings.HasPrefix(line, " ") {
			continue
		}
		switch k {
		case "Package":
			name = strings.TrimSpace(v)
		case "Status":
			status = strings.TrimSpace(v)
		case "Version":
			version = strings.TrimSpace(v)
		}
	}
	return check()
}

// fuseMounted reports whether mountinfo lists mountpoint with a fuse file
// system type ("fuse", or "fuse.<name>").
func fuseMounted(path, mountpoint string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		// "36 25 0:32 / /etc/pve rw,nosuid,nodev,relatime shared:13 - fuse /dev/fuse rw,…"
		pre, post, ok := strings.Cut(sc.Text(), " - ")
		if !ok {
			continue
		}
		fields := strings.Fields(pre)
		rest := strings.Fields(post)
		if len(fields) < 5 || len(rest) < 1 || unescapeMount(fields[4]) != mountpoint {
			continue
		}
		if rest[0] == "fuse" || strings.HasPrefix(rest[0], "fuse.") {
			return true
		}
	}
	return false
}

// unescapeMount undoes mountinfo's octal escapes (\040 for a space).
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+4 <= len(s) {
			if v, ok := octal(s[i+1 : i+4]); ok {
				b.WriteByte(v)
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func octal(s string) (byte, bool) {
	if len(s) != 3 {
		return 0, false
	}
	var v int
	for _, c := range s {
		if c < '0' || c > '7' {
			return 0, false
		}
		v = v*8 + int(c-'0')
	}
	if v > 255 {
		return 0, false
	}
	return byte(v), true
}

// shortHostname is the host name up to its first dot.
func shortHostname() string {
	h, err := os.Hostname()
	if err != nil {
		return ""
	}
	short, _, _ := strings.Cut(h, ".")
	return short
}
