package linuxsys

import (
	"context"
	"errors"
)

// Interfaces lists the physical NICs with their Wake-on-LAN state from
// ethtool, run through run (ExecRunner in production). Without ethtool
// the list is still returned with WoL unknown.
func Interfaces(ctx context.Context, run Runner) ([]NetInterface, error) {
	if run == nil {
		return nil, errors.New("linuxsys: nil runner")
	}
	return listInterfaces("/sys/class/net", func(name string) []byte {
		// ethtool exits non-zero when one of its reads fails but still
		// prints the rest, so the output is used either way.
		out, _ := run(ctx, "ethtool", name)
		return out
	})
}
