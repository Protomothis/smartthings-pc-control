package linuxsys

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// HostInfo is what the client reports about the host.
type HostInfo struct {
	Hostname string
	OSName   string    // os-release PRETTY_NAME, e.g. "Debian GNU/Linux 12 (bookworm)"
	Boot     time.Time // now minus Uptime
	Uptime   time.Duration
}

// ParseOSRelease reads an os-release(5) file into its KEY=value pairs.
// Values may be unquoted or in single or double quotes; inside double
// quotes a backslash escapes ", \, $ and `. Comments, blank lines and
// malformed lines are skipped.
func ParseOSRelease(r io.Reader) (map[string]string, error) {
	out := map[string]string{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || k == "" || strings.ContainsAny(k, " \t") {
			continue
		}
		out[k] = unquoteOSRelease(v)
	}
	return out, sc.Err()
}

func unquoteOSRelease(v string) string {
	if len(v) < 2 {
		return v
	}
	switch q := v[0]; {
	case q == '\'' && v[len(v)-1] == '\'':
		return v[1 : len(v)-1]
	case q == '"' && v[len(v)-1] == '"':
		v = v[1 : len(v)-1]
		var b strings.Builder
		for i := 0; i < len(v); i++ {
			if v[i] == '\\' && i+1 < len(v) && strings.IndexByte("\"\\$`", v[i+1]) >= 0 {
				i++
			}
			b.WriteByte(v[i])
		}
		return b.String()
	}
	return v
}

// OSPrettyName picks the display name from os-release fields:
// PRETTY_NAME, else "NAME VERSION", else NAME, else "Linux" (the
// os-release(5) default).
func OSPrettyName(f map[string]string) string {
	if s := f["PRETTY_NAME"]; s != "" {
		return s
	}
	if n := f["NAME"]; n != "" {
		if v := f["VERSION"]; v != "" {
			return n + " " + v
		}
		return n
	}
	return "Linux"
}

// ParseUptime reads /proc/uptime ("12345.67 23456.78") and returns the
// first field, the time since boot.
func ParseUptime(s string) (time.Duration, error) {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return 0, errors.New("uptime: empty")
	}
	sec, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || sec < 0 {
		return 0, fmt.Errorf("uptime: bad value %q", fields[0])
	}
	return time.Duration(sec * float64(time.Second)), nil
}
