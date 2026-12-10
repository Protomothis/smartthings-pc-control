// Package session finds the interactive user's Windows session and gets
// things done in it. The service runs in session 0, which has no desktop,
// no audio endpoint and no toasts, so everything that must happen where
// the user is — volume, media keys, toasts, presets, the screen commands —
// goes through here: a WTS lookup for the session, then a job for the tray
// app running there (broker.go) and its reply (run.go). Starting the tray
// app itself — for a grace toast, or where it is missing (launch.go, #167)
// — is the one CreateProcessAsUser left (exec.go).
//
// The WTS half is Windows only (*_windows.go). On Linux (#185) the package
// builds for its shared types and the broker, and there is never a user
// session (session_linux.go).
package session

import "errors"

// ErrNoUserSession means nobody is logged in interactively: neither the
// console session nor any other active session has a user token (#103).
// Callers test for it with errors.Is and answer 409 no_user_session.
var ErrNoUserSession = errors.New("no_user_session")

// ErrNoConsoleSession means the session attached to the physical console
// has nobody logged in: the logon screen, or the console between sessions.
// Only the console-pinned lookup (FindConsoleUser) returns it.
var ErrNoConsoleSession = errors.New("no_console_session")

// Info is what WTS can tell the status endpoint about a session. The idle
// time is not part of it (#77): it arrives by heartbeat from the tray app.
type Info struct {
	Locked bool
	User   string
}

// Target says which session a user-session command runs in.
type Target int

const (
	// ActiveUser is FindUser's choice: the target every command, the
	// heartbeat filter and the status follow.
	ActiveUser Target = iota
	// Console is FindConsoleUser's: the session on the physical monitor,
	// for the screen commands only.
	Console
)
