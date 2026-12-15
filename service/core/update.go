package core

// The release check (design doc §3: "서비스가 24h마다 확인") and the
// newest release the status reports. It only ever notifies: neither client
// updates itself from here.

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/Protomothis/smartthings-pc-control/internal/release"
	"github.com/Protomothis/smartthings-pc-control/service/status"
)

// Release check schedule.
const (
	UpdateCheckFirst = 10 * time.Minute
	UpdateCheckEvery = 24 * time.Hour
)

// LatestRelease caches the newest release tag the update checker has seen
// in this process, whether or not it is newer than us, and the update
// channel it was looked up on (#198). The status reports it as
// update.latest (#68); it is empty until the first check succeeds.
type LatestRelease struct {
	mu      sync.Mutex
	tag     string
	channel string
}

// Note records one successful lookup on the stable channel.
func (l *LatestRelease) Note(tag string) { l.NoteIn(tag, release.ChannelStable) }

// NoteIn records one successful lookup on channel.
func (l *LatestRelease) NoteIn(tag, channel string) {
	if tag == "" {
		return
	}
	l.mu.Lock()
	l.tag, l.channel = tag, release.NormalizeChannel(channel)
	l.mu.Unlock()
}

// Set replaces the cache, "" included (tests put back what they found).
func (l *LatestRelease) Set(tag, channel string) {
	l.mu.Lock()
	l.tag, l.channel = tag, release.NormalizeChannel(channel)
	l.mu.Unlock()
}

// Tag returns the cached tag, or "" before the first check.
func (l *LatestRelease) Tag() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.tag
}

// TagIn is Tag when the cached lookup was made on channel, else "": right
// after the channel changed the old answer is not this channel's.
func (l *LatestRelease) TagIn(channel string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.channel != release.NormalizeChannel(channel) {
		return ""
	}
	return l.tag
}

// UpdateInfo is the newest release this build knows about on channel.
// Once the checker has run on that channel latest is the real newest tag
// even when it is not newer than version; before that the only thing on
// record is the tag state.json says was announced with
// system.update_available (#60), read through notified — and on stable a
// prerelease announced while the channel was pre does not count.
func UpdateInfo(version, latest, channel string, notified func() string) status.Update {
	if latest != "" {
		return status.Update{Available: release.IsNewer(version, latest), Latest: latest}
	}
	if tag := notified(); tag != "" && release.IsNewer(version, tag) && offeredOn(tag, channel) {
		return status.Update{Available: true, Latest: tag}
	}
	return status.Update{Available: false, Latest: ""}
}

// offeredOn reports whether channel may offer tag at all: stable offers
// no prerelease tag.
func offeredOn(tag, channel string) bool {
	if release.NormalizeChannel(channel) == release.ChannelPre {
		return true
	}
	v, ok := release.ParseVersion(tag)
	return ok && v.Pre == ""
}

// UpdateChecker polls GitHub Releases and emits system.update_available
// once per newly seen tag.
type UpdateChecker struct {
	State     *StateFile
	StatePath string
	Version   string
	URL       string
	Client    *http.Client
	First     time.Duration
	Every     time.Duration
	// After replaces time.After so tests drive the schedule.
	After func(time.Duration) <-chan time.Time
	// Latest receives every successful lookup.
	Latest *LatestRelease
	// Channel is the configured update channel (config update_channel,
	// #198), read at every check; nil is stable.
	Channel func() string
	// Command, when set, is how to install the update on this client
	// (Linux: "sudo smartthings-pc-control update"); it goes into the event
	// as "command". Windows leaves it empty and its event stays as it was.
	Command string
	// Result, when set, hears every successful lookup: the newest tag and
	// whether it is newer than Version (Linux keeps its login notice by it).
	Result func(latest string, newer bool)
	Emit   EmitFunc
	Log    func(format string, args ...any)

	// kick asks Run for a check now (Kick); nil in a checker built by hand.
	kick chan struct{}
}

// NewUpdateChecker returns the production checker for version.
func NewUpdateChecker(state *StateFile, statePath, version string, latest *LatestRelease, emit EmitFunc, logf func(string, ...any)) *UpdateChecker {
	return &UpdateChecker{
		State:     state,
		StatePath: statePath,
		Version:   version,
		URL:       release.API,
		Client:    &http.Client{Timeout: 15 * time.Second},
		First:     UpdateCheckFirst,
		Every:     UpdateCheckEvery,
		After:     time.After,
		Latest:    latest,
		Emit:      emit,
		Log:       logf,
		kick:      make(chan struct{}, 1),
	}
}

// Kick has Run check now instead of at its next turn: the channel changed
// (#198). It never blocks; kicks while one is pending fold into it.
func (c *UpdateChecker) Kick() {
	select {
	case c.kick <- struct{}{}:
	default:
	}
}

// channel is the channel to check on now.
func (c *UpdateChecker) channel() string {
	if c.Channel == nil {
		return release.ChannelStable
	}
	return release.NormalizeChannel(c.Channel())
}

// Run checks first after c.First, then every c.Every, until stop closes.
// A Kick checks at once; the next check is then c.Every later.
func (c *UpdateChecker) Run(stop <-chan struct{}) {
	if !IsReleaseVersion(c.Version) {
		return
	}
	wait := c.First
	for {
		select {
		case <-stop:
			return
		case <-c.After(wait):
		case <-c.kick:
		}
		c.Check(context.Background())
		wait = c.Every
	}
}

// Check performs one release lookup and emits system.update_available
// when the latest tag on the channel is newer than c.Version and not
// announced before. Reports whether an event was emitted.
func (c *UpdateChecker) Check(ctx context.Context) bool {
	if !IsReleaseVersion(c.Version) {
		return false
	}
	channel := c.channel()
	rel, _, err := release.FetchIn(ctx, c.Client, c.URL, channel)
	if err != nil {
		c.Log("Update check failed (%s): %v", channel, err)
		return false
	}
	// Cache it either way: the status reports update.latest even when
	// this build is already the newest.
	c.Latest.NoteIn(rel.TagName, channel)
	newer := release.IsNewer(c.Version, rel.TagName)
	if c.Result != nil {
		c.Result(rel.TagName, newer)
	}
	if !newer {
		return false
	}
	emitted := false
	c.State.update(c.StatePath, "", func(st *State) bool {
		if st.LastNotifiedTag == rel.TagName {
			return false
		}
		url := rel.HTMLURL
		if url == "" {
			url = release.Page
		}
		c.Log("Update available: %s (current %s, channel %s)", rel.TagName, c.Version, channel)
		fields := map[string]string{
			"version": rel.TagName,
			"current": c.Version,
			"url":     url,
		}
		if c.Command != "" {
			fields["command"] = c.Command
		}
		c.Emit("system", "update_available", fields)
		st.LastNotifiedTag = rel.TagName
		emitted = true
		return true
	})
	return emitted
}
