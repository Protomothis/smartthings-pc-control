package linuxsys

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// ethtool 6.1 (Debian 12) on an Intel I226-V with magic packet enabled.
const ethtoolIgc = `Settings for enp1s0:
	Supported ports: [  ]
	Supported link modes:   10baseT/Half 10baseT/Full
	                        100baseT/Half 100baseT/Full
	                        1000baseT/Full
	                        2500baseT/Full
	Supported pause frame use: Symmetric
	Supports auto-negotiation: Yes
	Advertised link modes:  10baseT/Half 10baseT/Full
	                        2500baseT/Full
	Speed: 2500Mb/s
	Duplex: Full
	Auto-negotiation: on
	Port: Twisted Pair
	PHYAD: 0
	Transceiver: internal
	MDI-X: off (auto)
	Supports Wake-on: pumbg
	Wake-on: g
        Current message level: 0x00000007 (7)
                               drv probe link
	Link detected: yes
`

// Same NIC after a boot that reset WoL.
const ethtoolDisabled = `Settings for enp2s0:
	Speed: 1000Mb/s
	Supports Wake-on: pumbg
	Wake-on: d
	Link detected: yes
`

// A NIC without magic-packet support.
const ethtoolOnlyD = `Settings for eno1:
	Supports Wake-on: d
	Wake-on: d
	Link detected: no
`

// virtio-net in a VM: the driver has no WoL, so there are no Wake-on lines
// (an unprivileged old ethtool looks the same; the reason goes to stderr).
const ethtoolVirtio = `Settings for ens18:
	Speed: Unknown!
	Duplex: Unknown! (255)
	Link detected: yes
`

func TestParseEthtoolWoL(t *testing.T) {
	for _, tc := range []struct {
		name               string
		out                string
		known, can, active bool
	}{
		{"pumbg/g", ethtoolIgc, true, true, true},
		{"pumbg/d", ethtoolDisabled, true, true, false},
		{"d/d", ethtoolOnlyD, true, false, false},
		{"no lines", ethtoolVirtio, false, false, false},
		{"ethtool missing", "", false, false, false},
	} {
		w := ParseEthtoolWoL([]byte(tc.out))
		if w.Known() != tc.known || w.MagicSupported() != tc.can || w.MagicEnabled() != tc.active {
			t.Errorf("%s: %+v known=%v can=%v active=%v", tc.name, w, w.Known(), w.MagicSupported(), w.MagicEnabled())
		}
	}
	if w := ParseEthtoolWoL([]byte(ethtoolIgc)); w.Supported != "pumbg" || w.Enabled != "g" {
		t.Errorf("modes = %+v", w)
	}
}

// A Proxmox host: enp1s0 is the physical port of vmbr0, which holds the
// host address; tap/veth/bridge/loopback are not reported, a second NIC
// without ethtool output is reported with unknown WoL.
func TestListInterfacesProxmox(t *testing.T) {
	root := t.TempDir()
	mk := func(iface string, files map[string]string, dirs ...string) {
		for _, d := range append(dirs, "") {
			os.MkdirAll(filepath.Join(root, iface, d), 0o755)
		}
		for f, v := range files {
			os.WriteFile(filepath.Join(root, iface, f), []byte(v+"\n"), 0o644)
		}
	}
	mk("lo", map[string]string{"address": "00:00:00:00:00:00", "operstate": "unknown"})
	mk("enp1s0", map[string]string{"address": "58:47:CA:00:11:22", "operstate": "up"}, "device")
	mk("enp2s0", map[string]string{"address": "58:47:ca:00:11:23", "operstate": "down"}, "device")
	mk("wlp3s0", map[string]string{"address": "aa:bb:cc:00:00:01", "operstate": "dormant"}, "device", "phy80211")
	mk("vmbr0", map[string]string{"address": "58:47:ca:00:11:22", "operstate": "up"}, "bridge", "brif/enp1s0", "brif/tap100i0")
	mk("tap100i0", map[string]string{"address": "fe:00:00:00:01:00", "operstate": "unknown"}, "tun_flags")
	mk("veth101i0", map[string]string{"address": "fe:00:00:00:02:00", "operstate": "up"})

	outputs := map[string]string{"enp1s0": ethtoolIgc}
	got, err := listInterfaces(root, func(name string) []byte { return []byte(outputs[name]) })
	if err != nil {
		t.Fatal(err)
	}
	want := []NetInterface{
		{Name: "enp1s0", MAC: "58:47:ca:00:11:22", OperState: "up", Bridge: "vmbr0", WoL: WoL{Supported: "pumbg", Enabled: "g"}},
		{Name: "enp2s0", MAC: "58:47:ca:00:11:23", OperState: "down"},
		{Name: "wlp3s0", MAC: "aa:bb:cc:00:00:01", OperState: "dormant", Wireless: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}

	if _, err := listInterfaces(filepath.Join(root, "missing"), nil); err == nil {
		t.Error("missing root: want error")
	}
}
