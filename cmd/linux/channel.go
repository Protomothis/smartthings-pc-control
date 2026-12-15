package main

// The update channel (#198): config.json's update_channel, which `update`
// uses when no flag says otherwise. config.json is root's (0600), so the
// daemon leaves the channel it runs with in the runtime folder, next to
// webui-url and as world-readable, for a plain user's `update --check`.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
	"github.com/Protomothis/smartthings-pc-control/internal/release"
)

// updateChannelFile is the file in the runtime folder (paths.Run) holding
// the daemon's update channel while it runs: "stable" or "pre", nothing
// else.
const updateChannelFile = "update-channel"

// writeUpdateChannel leaves channel in dir/update-channel (0644).
func writeUpdateChannel(dir, channel string) error {
	return writeRunFile(dir, updateChannelFile, release.NormalizeChannel(channel))
}

// removeUpdateChannel takes the file away at a stop.
func removeUpdateChannel(dir string) {
	if dir != "" {
		os.Remove(filepath.Join(dir, updateChannelFile))
	}
}

// daemonChannel is the channel the running daemon says it uses; ok is
// false when there is no such file (no daemon) or it holds anything but a
// channel name.
func daemonChannel(dir string) (string, bool) {
	if dir == "" {
		return "", false
	}
	b, err := os.ReadFile(filepath.Join(dir, updateChannelFile))
	if err != nil {
		return "", false
	}
	switch s := strings.TrimSpace(string(b)); s {
	case release.ChannelStable, release.ChannelPre:
		return s, true
	}
	return "", false
}

// configChannel reads update_channel from dir/config.json. ok is false
// when the file exists but this user may not read it; a missing file (or
// folder) is the default channel.
func configChannel(dir string) (string, bool) {
	if dir == "" {
		return release.ChannelStable, true
	}
	b, err := os.ReadFile(filepath.Join(dir, config.FileName))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return release.ChannelStable, true
	case err != nil:
		return "", false
	}
	var doc struct {
		UpdateChannel string `json:"update_channel"`
	}
	_ = json.Unmarshal(b, &doc) // a broken file loads as the defaults, as config.Load does
	return release.NormalizeChannel(doc.UpdateChannel), true
}

// channelChoice is the channel one `update` run uses and where it came
// from, for the first output line.
type channelChoice struct {
	channel string
	source  string
	// note, when set, is a second line: why the default was used.
	note string
}

func (c channelChoice) String() string { return fmt.Sprintf("%s (%s)", c.channel, c.source) }

// chooseChannel is the channel for o (#198): --pre/--stable for this run,
// then the setting — config.json for root, the running daemon's answer
// for anyone else (config.json is root's), config.json if it happens to
// be readable — and stable when nothing says.
func (u *updater) chooseChannel(o updateOptions) channelChoice {
	switch {
	case o.saved != nil:
		return channelChoice{channel: o.channel, source: "--channel, saved to " + filepath.Join(u.configDir, config.FileName), note: *o.saved}
	case o.pre:
		return channelChoice{channel: release.ChannelPre, source: "--pre, this run only"}
	case o.stable:
		return channelChoice{channel: release.ChannelStable, source: "--stable, this run only"}
	}
	if !u.isRoot() {
		if ch, ok := daemonChannel(u.runDir); ok {
			return channelChoice{channel: ch, source: "the running service"}
		}
	}
	if ch, ok := configChannel(u.configDir); ok {
		return channelChoice{channel: ch, source: "config.json"}
	}
	return channelChoice{
		channel: release.ChannelStable, source: "default",
		note: "The service is not running and config.json is root's: checking stable releases (sudo uses the setting).",
	}
}

// saveChannel is `update --channel`: config.json gets ch (root only). The
// running daemon reads config.json at its start, so an active service is
// restarted (else a later WebUI save would write its old channel back);
// note says so, or is a restart hint when that failed and the daemon runs
// with another channel ("" otherwise).
func (u *updater) saveChannel(ctx context.Context, ch string) (note *string, err error) {
	if !u.isRoot() {
		return nil, errors.New("saving the update channel needs root: sudo smartthings-pc-control update --channel " + ch)
	}
	if u.configDir == "" {
		return nil, errors.New("no config folder")
	}
	// A config.json that does not parse loads as the defaults: saving
	// those would throw the other settings away.
	if b, err := os.ReadFile(filepath.Join(u.configDir, config.FileName)); err == nil && !json.Valid(b) {
		return nil, fmt.Errorf("%s does not parse; fix it (or run setup) first", filepath.Join(u.configDir, config.FileName))
	}
	cfg := config.Load(u.configDir)
	cfg.UpdateChannel = ch
	if _, err := config.Save(u.configDir, cfg); err != nil {
		return nil, err
	}
	if err := keepDirOwner(u.configDir, filepath.Join(u.configDir, config.FileName)); err != nil {
		fmt.Fprintf(u.stderr, "update: %s owner not kept: %v\n", config.FileName, err)
	}
	s := ""
	if u.restartForChannel(ctx) {
		s = fmt.Sprintf("Restarted %s so it uses the %s channel.", serviceName, ch)
	} else if running, ok := daemonChannel(u.runDir); ok && running != ch {
		s = fmt.Sprintf("The running service announces %s releases until it restarts: sudo systemctl restart %s", running, serviceName)
	}
	return &s, nil
}

// restartForChannel restarts the service when it is active (systemctl
// try-restart), so it reads the saved channel. false when there is no
// systemd, the service is not running, or the restart failed.
func (u *updater) restartForChannel(ctx context.Context) bool {
	if _, err := u.lookPath("systemctl"); err != nil {
		return false
	}
	if _, err := u.run(ctx, "systemctl", "is-active", "--quiet", serviceName); err != nil {
		return false
	}
	if out, err := u.run(ctx, "systemctl", "try-restart", serviceName); err != nil {
		fmt.Fprintf(u.stderr, "update: systemctl try-restart %s: %v: %s\n", serviceName, err, strings.TrimSpace(string(out)))
		return false
	}
	return true
}
