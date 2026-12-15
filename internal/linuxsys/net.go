package linuxsys

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"strings"
)

// NetInterface is a physical network interface and its Wake-on-LAN state.
type NetInterface struct {
	Name      string // kernel name, e.g. "enp1s0"
	MAC       string // lowercase "aa:bb:cc:dd:ee:ff"
	OperState string // /sys operstate: "up", "down", "dormant", "unknown"…
	// Bridge is the bridge this NIC is a port of, e.g. "vmbr0" on a
	// Proxmox host where the host's address lives on the bridge. Magic
	// packets still go to this NIC's MAC.
	Bridge   string
	Wireless bool
	WoL      WoL
}

// WoL is what ethtool says about Wake-on-LAN. The mode letters are
// ethtool's: p(hy) u(nicast) m(ulticast) b(roadcast) a(rp) g (magic
// packet) s(ecureon) f(ilter) d(isabled).
type WoL struct {
	Supported string // "Supports Wake-on:", e.g. "pumbg"; "" if unknown
	Enabled   string // "Wake-on:", e.g. "g" or "d"; "" if unknown
}

// Known reports whether ethtool told us anything (it is missing, the
// driver has no WoL support at all, as with virtio, or the read was not
// permitted otherwise).
func (w WoL) Known() bool { return w.Supported != "" || w.Enabled != "" }

// MagicSupported reports whether the NIC can wake on a magic packet.
func (w WoL) MagicSupported() bool { return strings.ContainsRune(w.Supported, 'g') }

// MagicEnabled reports whether waking on a magic packet is switched on now.
// It is often reset at boot; making it stick is distro-specific.
func (w WoL) MagicEnabled() bool { return strings.ContainsRune(w.Enabled, 'g') }

// ParseEthtoolWoL reads the Wake-on lines of `ethtool <if>` output.
func ParseEthtoolWoL(out []byte) WoL {
	var w WoL
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if v, ok := strings.CutPrefix(line, "Supports Wake-on:"); ok {
			w.Supported = strings.TrimSpace(v)
		} else if v, ok := strings.CutPrefix(line, "Wake-on:"); ok {
			w.Enabled = strings.TrimSpace(v)
		}
	}
	return w
}

// listInterfaces lists the physical interfaces under a /sys/class/net
// style root. An interface is physical when it has a "device" link;
// loopback, bridges (vmbr0), taps (tap100i0), veth pairs, bonds and VLANs
// have none. ethtool returns `ethtool <name>` output (nil if unavailable).
func listInterfaces(root string, ethtool func(name string) []byte) ([]NetInterface, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	has := func(name, sub string) bool {
		_, err := os.Stat(filepath.Join(root, name, sub))
		return err == nil
	}
	read := func(name, sub string) string {
		b, _ := os.ReadFile(filepath.Join(root, name, sub))
		return strings.TrimSpace(string(b))
	}

	// Bridge ports are listed under <bridge>/brif/.
	bridgeOf := map[string]string{}
	for _, e := range entries {
		ports, _ := os.ReadDir(filepath.Join(root, e.Name(), "brif"))
		for _, p := range ports {
			bridgeOf[p.Name()] = e.Name()
		}
	}

	var out []NetInterface
	for _, e := range entries {
		name := e.Name()
		if name == "lo" || !has(name, "device") || has(name, "bridge") || has(name, "tun_flags") {
			continue
		}
		ni := NetInterface{
			Name:      name,
			MAC:       strings.ToLower(read(name, "address")),
			OperState: read(name, "operstate"),
			Bridge:    bridgeOf[name],
			Wireless:  has(name, "wireless") || has(name, "phy80211"),
		}
		if ethtool != nil {
			ni.WoL = ParseEthtoolWoL(ethtool(name))
		}
		out = append(out, ni)
	}
	return out, nil
}
