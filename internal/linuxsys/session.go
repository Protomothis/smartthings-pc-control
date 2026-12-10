package linuxsys

import (
	"context"
	"fmt"
	"strings"
)

// Session is one logind session as `loginctl show-session` reports it.
type Session struct {
	ID     string
	User   string // Name=
	Type   string // x11, wayland, tty, mir, unspecified
	Class  string // user, greeter, lock-screen, background, …
	Seat   string // "" for a session without a seat (ssh, cron)
	State  string // online, active, closing
	Active bool
	Remote bool
	Locked bool // LockedHint=, set by the desktop's screen locker
}

// Graphical reports whether s is a local graphical session someone sits
// at: Type x11 or wayland, on a seat, active, not remote, and a user's
// (not the login greeter's). This is what makes the Linux client a desktop
// for lock and keep-awake (#185); a server has no such session.
func (s Session) Graphical() bool {
	return (s.Type == "x11" || s.Type == "wayland") &&
		s.Active && !s.Remote && s.Seat != "" &&
		strings.HasPrefix(s.Class, "user")
}

// sessionProps are the properties GraphicalSession asks loginctl for.
var sessionProps = []string{"Id", "Name", "Type", "Class", "Seat", "State", "Active", "Remote", "LockedHint"}

// ParseSessionIDs reads `loginctl list-sessions --no-legend`: the session
// id is the first column whatever else a systemd version prints (older
// ones stop at TTY, newer ones add STATE, IDLE, SINCE). Ids that are not
// plain names are left out: they become an argument of the next call.
func ParseSessionIDs(out []byte) []string {
	var ids []string
	for line := range strings.Lines(string(out)) {
		fields := strings.Fields(line)
		if len(fields) == 0 || !validSessionID(fields[0]) {
			continue
		}
		ids = append(ids, fields[0])
	}
	return ids
}

// validSessionID accepts logind's session names: letters, digits, '_' and
// '-', not starting with '-' (so it can never read as an option).
func validSessionID(id string) bool {
	if id == "" || len(id) > 64 || id[0] == '-' {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
		default:
			return false
		}
	}
	return true
}

// ParseSession reads `loginctl show-session <id> -p …`: Key=Value lines.
// Unknown keys are ignored; yes/no are the booleans.
func ParseSession(out []byte) Session {
	var s Session
	for line := range strings.Lines(string(out)) {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch key {
		case "Id":
			s.ID = value
		case "Name":
			s.User = value
		case "Type":
			s.Type = value
		case "Class":
			s.Class = value
		case "Seat":
			s.Seat = value
		case "State":
			s.State = value
		case "Active":
			s.Active = value == "yes"
		case "Remote":
			s.Remote = value == "yes"
		case "LockedHint":
			s.Locked = value == "yes"
		}
	}
	return s
}

// GraphicalSession returns the first local graphical session (Graphical)
// in logind's list; ok is false when there is none — a server, or a
// desktop sitting at its login screen.
func GraphicalSession(ctx context.Context, run Runner) (s Session, ok bool, err error) {
	out, err := run(ctx, "loginctl", "list-sessions", "--no-legend", "--no-pager")
	if err != nil {
		return Session{}, false, fmt.Errorf("loginctl list-sessions: %w", err)
	}
	for _, id := range ParseSessionIDs(out) {
		argv := []string{"loginctl", "show-session", id}
		for _, p := range sessionProps {
			argv = append(argv, "-p", p)
		}
		out, err := run(ctx, argv...)
		if err != nil {
			// The session may have ended between the two calls.
			continue
		}
		if s := ParseSession(out); s.Graphical() {
			if s.ID == "" {
				s.ID = id
			}
			return s, true, nil
		}
	}
	return Session{}, false, nil
}

// LockSessions asks logind to lock every session (LockSessions, what
// `loginctl lock-sessions` does); each desktop's screen locker answers the
// Lock signal. Like the Windows client's lock, it is not limited to one
// session. logind checks polkit's org.freedesktop.login1.lock-sessions,
// which root always passes; without polkitd it needs CAP_SYS_ADMIN, which
// the unit does not keep (packaging/linux/README.md).
func LockSessions(ctx context.Context, run Runner) error {
	if _, err := run(ctx, "loginctl", "--no-ask-password", "lock-sessions"); err != nil {
		return fmt.Errorf("loginctl lock-sessions: %w", err)
	}
	return nil
}
