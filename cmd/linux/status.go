package main

// `smartthings-pc-control status`: does the daemon answer, what is
// configured (never a secret), and is Wake-on-LAN ready.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
	"github.com/Protomothis/smartthings-pc-control/service/stapi"
)

// statusTimeout bounds the local status request.
const statusTimeout = 3 * time.Second

// queryDaemon asks the daemon on this machine for its /st/v1 status.
func queryDaemon(ctx context.Context, client *http.Client, base string, cfg config.Config) (stapi.Status, error) {
	var st stapi.Status
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/st/v1/status", nil)
	if err != nil {
		return st, err
	}
	req.Header.Set("X-PC-Secret", cfg.Secret)
	resp, err := client.Do(req)
	if err != nil {
		return st, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		if resp.StatusCode == http.StatusForbidden {
			return st, fmt.Errorf("HTTP %d (smartthings.allowed_hubs does not list 127.0.0.1?)", resp.StatusCode)
		}
		return st, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&st); err != nil {
		return st, fmt.Errorf("unreadable status: %w", err)
	}
	return st, nil
}

// onOff is "on" or "off".
func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

// printConfig is the configuration summary; secrets only as set/not set.
func printConfig(w io.Writer, dir string, cfg config.Config, readable bool) {
	fmt.Fprintf(w, "Config:    %s", filepath.Join(dir, config.FileName))
	if !readable {
		fmt.Fprint(w, " (not readable here: defaults shown; try sudo)")
	}
	fmt.Fprintln(w)
	fmt.Fprintf(w, "  port %d, secret %s, WebUI remote %s\n", cfg.Port, map[bool]string{true: "set", false: "NOT SET"}[cfg.Secret != ""], onOff(cfg.WebUIRemote))
	fmt.Fprintf(w, "  %s\n", webUISummary(cfg))
	fmt.Fprintf(w, "  grace period %s (%ds)\n", onOff(cfg.ShutdownGrace), int(cfg.GraceDuration()/time.Second))
	fmt.Fprintf(w, "  telemetry (CPU/memory/GPU usage and power) %s\n", onOff(cfg.Telemetry.Enabled))
	fmt.Fprintf(w, "  update channel %s (sudo smartthings-pc-control update --channel pre|stable)\n", cfg.UpdateChannel)
	tg := cfg.Telegram
	fmt.Fprintf(w, "  Telegram %s, bot token %s, chat id %s, commands %s\n", onOff(tg.Enabled),
		map[bool]string{true: "set", false: "not set"}[tg.BotToken != ""],
		map[bool]string{true: "set", false: "not set"}[tg.ChatID != ""], onOff(tg.ControlEnabled))
}

// printDaemon is the daemon's own answer.
func printDaemon(w io.Writer, st stapi.Status, err error, cfg config.Config) {
	switch {
	case cfg.Secret == "":
		fmt.Fprintln(w, "Daemon:    hub API off until a secret is set (sudo smartthings-pc-control setup)")
		return
	case err != nil:
		fmt.Fprintf(w, "Daemon:    not answering on 127.0.0.1:%d: %v\n", cfg.Port, err)
		fmt.Fprintln(w, "  systemctl status smartthings-pc-control; journalctl -u smartthings-pc-control")
		return
	}
	fmt.Fprintf(w, "Daemon:    answering, %s on %s, up %s\n", st.ServiceVersion, st.Platform, (time.Duration(st.UptimeSeconds) * time.Second).String())
	if st.Schedule["active"] == true {
		fmt.Fprintf(w, "  schedule: %v at %v\n", st.Schedule["command"], st.Schedule["execute_at"])
	}
	if st.Update.Available {
		fmt.Fprintf(w, "  update available: %s (%s)\n", st.Update.Latest, updateCommand)
	}
	if t := st.Telemetry; t.Enabled {
		fmt.Fprintf(w, "  telemetry: CPU %s %s, memory %s, GPU %s %s\n", figure(t.CPUPercent, "%"), figure(t.CPUWatts, " W"), figure(t.MemPercent, "%"), figure(t.GPUPercent, "%"), figure(t.GPUWatts, " W"))
	}
}

// figure is a telemetry figure with its unit, "-" when unknown.
func figure(v *float64, unit string) string {
	if v == nil {
		return "-"
	}
	return strconv.FormatFloat(*v, 'f', 1, 64) + unit
}

// printWoL is the Wake-on-LAN readiness: the daemon's choice when it
// answered, and the local scan with how to turn WoL on.
func printWoL(w io.Writer, st stapi.Status, daemonOK bool, plat platform) {
	if daemonOK {
		if sel := st.WoL.Selected; sel != nil {
			ready := map[bool]string{true: "ready", false: "NOT ready"}[st.WoL.Ready]
			if sel.WoLUnknown {
				ready = "state unknown"
			}
			fmt.Fprintf(w, "WoL:       %s (%s) %s\n", sel.Name, sel.MAC, ready)
		} else {
			fmt.Fprintln(w, "WoL:       no adapter chosen")
		}
	} else {
		fmt.Fprintln(w, "WoL:")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ifaces, err := plat.Interfaces(ctx)
	if err != nil {
		fmt.Fprintf(w, "  adapters unreadable: %v\n", err)
		return
	}
	scan := wolStatus(ifaces, plat.Addrs)
	for _, a := range scan.Adapters {
		fmt.Fprintf(w, "  %-12s %s %-4s wol %s\n", a.Name, a.MacAddress, a.Status, wolWord(a))
		if adv := wolAdvice(a); adv != "" {
			fmt.Fprintf(w, "    %s\n", adv)
		}
	}
	if scan.Warning != "" {
		fmt.Fprintf(w, "  %s\n", scan.Warning)
	}
	if scan.Error != "" {
		fmt.Fprintf(w, "  %s\n", scan.Error)
	}
}

// runStatus is `status`. The exit code is 0 when the daemon answers, 1
// otherwise.
func runStatus(dir string, plat platform, stdout io.Writer, exts ...Extension) int {
	_, statErr := os.Stat(filepath.Join(dir, config.FileName))
	readable := statErr == nil
	if readable {
		f, err := os.Open(filepath.Join(dir, config.FileName))
		readable = err == nil
		if f != nil {
			f.Close()
		}
	}
	if errors.Is(statErr, os.ErrNotExist) {
		readable = true // nothing to read: the defaults are the truth
	}
	cfg := config.Load(dir)
	printConfig(stdout, dir, cfg, readable)

	var (
		st  stapi.Status
		err = errors.New("no secret")
	)
	if cfg.Secret != "" {
		ctx, cancel := context.WithTimeout(context.Background(), statusTimeout)
		st, err = queryDaemon(ctx, &http.Client{Timeout: statusTimeout}, "http://127.0.0.1:"+strconv.Itoa(cfg.Port), cfg)
		cancel()
	}
	printDaemon(stdout, st, err, cfg)
	printWoL(stdout, st, err == nil, plat)
	// The add-ons' lines (#186: the Proxmox extension).
	for _, x := range exts {
		if c, ok := x.(CLICommand); ok {
			for _, line := range c.CLIStatus() {
				fmt.Fprintln(stdout, line)
			}
		}
	}
	if err != nil {
		return 1
	}
	return 0
}
