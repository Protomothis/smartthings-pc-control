package linuxsys

import (
	"strings"
	"testing"
	"time"
)

// A Proxmox VE 8 host ships Debian's os-release unchanged.
const debianOSRelease = `PRETTY_NAME="Debian GNU/Linux 12 (bookworm)"
NAME="Debian GNU/Linux"
VERSION_ID="12"
VERSION="12 (bookworm)"
VERSION_CODENAME=bookworm
ID=debian
HOME_URL="https://www.debian.org/"
`

func TestParseOSRelease(t *testing.T) {
	f, err := ParseOSRelease(strings.NewReader(debianOSRelease))
	if err != nil {
		t.Fatal(err)
	}
	if f["PRETTY_NAME"] != "Debian GNU/Linux 12 (bookworm)" || f["ID"] != "debian" || f["VERSION_CODENAME"] != "bookworm" {
		t.Fatalf("fields = %q", f)
	}

	odd, _ := ParseOSRelease(strings.NewReader(`# comment

NAME='Single Quoted'
VERSION="say \"hi\" \\ \$x"
garbage line
BAD KEY=x
EMPTY=
`))
	for k, want := range map[string]string{"NAME": "Single Quoted", "VERSION": `say "hi" \ $x`, "EMPTY": ""} {
		if got, ok := odd[k]; !ok || got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if _, ok := odd["BAD KEY"]; ok {
		t.Error("key with a space accepted")
	}
}

func TestOSPrettyName(t *testing.T) {
	for _, tc := range []struct {
		f    map[string]string
		want string
	}{
		{map[string]string{"PRETTY_NAME": "Debian GNU/Linux 12 (bookworm)", "NAME": "Debian"}, "Debian GNU/Linux 12 (bookworm)"},
		{map[string]string{"NAME": "Alpine Linux", "VERSION": "3.20"}, "Alpine Linux 3.20"},
		{map[string]string{"NAME": "Arch Linux"}, "Arch Linux"},
		{map[string]string{}, "Linux"},
	} {
		if got := OSPrettyName(tc.f); got != tc.want {
			t.Errorf("OSPrettyName(%v) = %q, want %q", tc.f, got, tc.want)
		}
	}
}

func TestParseUptime(t *testing.T) {
	d, err := ParseUptime("350735.47 234388.90\n")
	if err != nil || d != 350735*time.Second+470*time.Millisecond {
		t.Fatalf("ParseUptime = %v, %v", d, err)
	}
	for _, bad := range []string{"", "\n", "abc 1.0", "-5.0 1.0"} {
		if _, err := ParseUptime(bad); err == nil {
			t.Errorf("ParseUptime(%q): want error", bad)
		}
	}
}
