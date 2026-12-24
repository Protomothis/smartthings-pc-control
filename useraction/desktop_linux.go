package useraction

// Linux (#185) has no user-session desktop for these actions: the Linux
// client is a headless daemon. The package still builds so the service
// packages can share its protocol types (Request, Audio, NowPlaying, the
// codes and the preset rules). Only the audio handler stays registered,
// and it answers "unsupported"; the media, notify, preset and screen
// handlers are Windows files, so those actions answer "unsupported" too.

import "strings"

// openDefaultEndpoint has no playback device to open on Linux; withAudio
// answers "unsupported" for it.
func openDefaultEndpoint() (audioEndpoint, error) {
	return nil, errNoPlaybackDevice
}

// withCOM just runs f: there is no COM apartment to set up.
func withCOM(f func() error) error { return f() }

// newSessionManager has no media session API on Linux; the readers
// answer "unsupported" for it.
func newSessionManager() (sessionManager, error) {
	return nil, errNoMediaSessionAPI
}

// enterMTA has nothing to set up on the media thread.
func enterMTA() error { return nil }

// windowsBase is the last element of a Windows path, as filepath.Base
// splits it on Windows: trailing backslashes dropped, then what follows
// the last one (or a drive's colon).
func windowsBase(p string) string {
	p = strings.TrimRight(p, `\`)
	if i := strings.LastIndexAny(p, `\:`); i >= 0 {
		p = p[i+1:]
	}
	if p == "" {
		return `\`
	}
	return p
}

// displayLanguageKorean is false: the Windows display language is the only
// one this name localisation follows.
func displayLanguageKorean() bool { return false }
