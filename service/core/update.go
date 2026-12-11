package core

// The release check (design doc §3: "서비스가 24h마다 확인") and the
// newest release the status reports. It only ever notifies: neither client
// updates itself from here.

import (
	"context"
	"net/http"
	"sync/atomic"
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
// in this process, whether or not it is newer than us. The status reports
// it as update.latest (#68); it is empty until the first check succeeds.
type LatestRelease struct{ atomic.Value }

// Note records one successful release lookup.
func (l *LatestRelease) Note(tag string) {
	if tag != "" {
		l.Store(tag)
	}
}

// Tag returns the cached tag, or "" before the first check.
func (l *LatestRelease) Tag() string {
	tag, _ := l.Load().(string)
	return tag
}

// UpdateInfo is the newest release this build knows about. Once the
// checker has run latest is the real newest tag even when it is not newer
// than version; before the first check the only thing on record is the
// tag state.json says was announced with system.update_available (#60),
// read through notified.
func UpdateInfo(version, latest string, notified func() string) status.Update {
	if latest != "" {
		return status.Update{Available: release.IsNewer(version, latest), Latest: latest}
	}
	if tag := notified(); tag != "" && release.IsNewer(version, tag) {
		return status.Update{Available: true, Latest: tag}
	}
	return status.Update{Available: false, Latest: ""}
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
	// Command, when set, is how to install the update on this client
	// (Linux: "sudo smartthings-pc-control update"); it goes into the event
	// as "command". Windows leaves it empty and its event stays as it was.
	Command string
	// Result, when set, hears every successful lookup: the newest tag and
	// whether it is newer than Version (Linux keeps its login notice by it).
	Result func(latest string, newer bool)
	Emit   EmitFunc
	Log    func(format string, args ...any)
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
	}
}

// Run checks first after c.First, then every c.Every, until stop closes.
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
		}
		c.Check(context.Background())
		wait = c.Every
	}
}

// Check performs one release lookup and emits system.update_available
// when the latest tag is newer than c.Version and not announced before.
// Reports whether an event was emitted.
func (c *UpdateChecker) Check(ctx context.Context) bool {
	if !IsReleaseVersion(c.Version) {
		return false
	}
	rel, err := release.Fetch(ctx, c.Client, c.URL)
	if err != nil {
		c.Log("Update check failed: %v", err)
		return false
	}
	// Cache it either way: the status reports update.latest even when
	// this build is already the newest.
	c.Latest.Note(rel.TagName)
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
		c.Log("Update available: %s (current %s)", rel.TagName, c.Version)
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
