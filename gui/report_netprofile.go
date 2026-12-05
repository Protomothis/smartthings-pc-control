package gui

// The Windows network profile of each connected network, for the problem
// report's SmartThings section (#180). A network Windows calls Public keeps
// the hub's search out whatever the firewall rule says, and the report is
// the only place a user's PC tells us so.

import (
	"context"
	"strings"
	"syscall"
	"time"

	"github.com/Protomothis/smartthings-pc-control/internal/systool"
)

// NetProfile is one connected network: the adapter's name and what
// Windows calls the network.
type NetProfile struct {
	Alias string
	// Category is "Public", "Private" or "DomainAuthenticated".
	Category string
}

// netProfileTimeout bounds the PowerShell call; the report goes without
// the profiles rather than wait.
const netProfileTimeout = 8 * time.Second

// netProfileScript prints "alias<TAB>category" per connected network, in
// UTF-8 so a Korean adapter name ("이더넷") survives the pipe.
const netProfileScript = `[Console]::OutputEncoding=[Text.Encoding]::UTF8; ` +
	`Get-NetConnectionProfile | ForEach-Object { "$($_.InterfaceAlias)` + "`t" + `$($_.NetworkCategory)" }`

// readNetProfiles asks PowerShell for the profiles; nil when it cannot.
// It runs as the signed-in user: Get-NetConnectionProfile needs no admin.
func readNetProfiles() []NetProfile {
	ctx, cancel := context.WithTimeout(context.Background(), netProfileTimeout)
	defer cancel()
	cmd := systool.CommandContext(ctx, systool.PowerShell, "-NoProfile", "-NonInteractive", "-Command", netProfileScript)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	return parseNetProfiles(string(out))
}

// utf8BOM is what PowerShell may put in front of UTF-8 output.
const utf8BOM = "\xef\xbb\xbf"

// parseNetProfiles reads readNetProfiles' lines.
func parseNetProfiles(out string) []NetProfile {
	var ps []NetProfile
	for ln := range strings.SplitSeq(strings.TrimPrefix(out, utf8BOM), "\n") {
		alias, cat, ok := strings.Cut(strings.TrimRight(ln, "\r"), "\t")
		alias, cat = strings.TrimSpace(alias), strings.TrimSpace(cat)
		if !ok || alias == "" || cat == "" {
			continue
		}
		ps = append(ps, NetProfile{Alias: alias, Category: cat})
	}
	return ps
}
