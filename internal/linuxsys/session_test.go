package linuxsys

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestParseSessionIDs(t *testing.T) {
	// systemd 252 (five columns) and 255 (STATE, IDLE, SINCE added); a
	// name that could read as an option is dropped.
	out := "      2 1000 alice seat0 tty2\n" +
		"     c1  120 gdm   seat0 tty1  active no   -\n" +
		"\n" +
		"  -x 0 root\n" +
		"     14    0 root        pts/0 active no -\n"
	if got, want := ParseSessionIDs([]byte(out)), []string{"2", "c1", "14"}; !reflect.DeepEqual(got, want) {
		t.Errorf("ids = %q, want %q", got, want)
	}
}

func TestSessionGraphical(t *testing.T) {
	desktop := ParseSession([]byte("Id=2\nName=alice\nType=wayland\nClass=user\nSeat=seat0\nState=active\nActive=yes\nRemote=no\nLockedHint=yes\n"))
	if want := (Session{ID: "2", User: "alice", Type: "wayland", Class: "user", Seat: "seat0", State: "active", Active: true, Locked: true}); desktop != want {
		t.Fatalf("parsed %+v, want %+v", desktop, want)
	}
	for _, tc := range []struct {
		name string
		edit func(*Session)
		want bool
	}{
		{"wayland desktop", func(*Session) {}, true},
		{"x11 desktop", func(s *Session) { s.Type = "x11" }, true},
		{"tty login", func(s *Session) { s.Type = "tty" }, false},
		{"ssh", func(s *Session) { s.Type, s.Seat, s.Remote = "tty", "", true }, false},
		{"remote x11", func(s *Session) { s.Remote = true }, false},
		{"no seat", func(s *Session) { s.Seat = "" }, false},
		{"switched away", func(s *Session) { s.Active = false }, false},
		{"login greeter", func(s *Session) { s.Class = "greeter" }, false},
		{"lock screen class", func(s *Session) { s.Class = "lock-screen" }, false},
		{"user-early", func(s *Session) { s.Class = "user-early" }, true},
	} {
		s := desktop
		tc.edit(&s)
		if got := s.Graphical(); got != tc.want {
			t.Errorf("%s: Graphical = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// sessionRunner answers loginctl like a host whose sessions are given by
// id → show-session output.
type sessionRunner struct {
	list  string
	shows map[string]string
	argv  [][]string
}

func (r *sessionRunner) run(_ context.Context, argv ...string) ([]byte, error) {
	r.argv = append(r.argv, argv)
	if len(argv) >= 2 && argv[1] == "list-sessions" {
		return []byte(r.list), nil
	}
	if len(argv) >= 3 && argv[1] == "show-session" {
		if out, ok := r.shows[argv[2]]; ok {
			return []byte(out), nil
		}
		return nil, errors.New("exit status 1: Failed to get session")
	}
	return nil, errors.New("unexpected")
}

func TestGraphicalSessionPicksTheLocalDesktop(t *testing.T) {
	r := &sessionRunner{
		list: "14 0 root pts/0\n3 1000 alice seat0 tty3\ngone 1 x\nc1 120 gdm seat0 tty1\n",
		shows: map[string]string{
			"14": "Id=14\nName=root\nType=tty\nClass=user\nSeat=\nActive=yes\nRemote=yes\n",
			"c1": "Id=c1\nName=gdm\nType=wayland\nClass=greeter\nSeat=seat0\nActive=no\nRemote=no\n",
			"3":  "Id=3\nName=alice\nType=x11\nClass=user\nSeat=seat0\nActive=yes\nRemote=no\nLockedHint=no\n",
		},
	}
	s, ok, err := GraphicalSession(context.Background(), r.run)
	if err != nil || !ok || s.ID != "3" || s.User != "alice" || s.Locked {
		t.Fatalf("got %+v %v %v", s, ok, err)
	}
	show := r.argv[1]
	if strings.Join(show[:3], " ") != "loginctl show-session 14" || !strings.Contains(strings.Join(show, " "), "-p LockedHint") {
		t.Errorf("show argv = %q", show)
	}

	// A server: ssh and tty sessions only.
	r = &sessionRunner{list: "14 0 root pts/0\n", shows: map[string]string{"14": r.shows["14"]}}
	if _, ok, err := GraphicalSession(context.Background(), r.run); ok || err != nil {
		t.Errorf("server: ok=%v err=%v", ok, err)
	}
	// No session at all, and loginctl failing.
	if _, ok, err := GraphicalSession(context.Background(), (&sessionRunner{}).run); ok || err != nil {
		t.Errorf("none: ok=%v err=%v", ok, err)
	}
	f := &fakeRunner{err: errors.New("no logind")}
	if _, ok, err := GraphicalSession(context.Background(), f.run); ok || err == nil {
		t.Errorf("failing loginctl: ok=%v err=%v", ok, err)
	}
}

func TestLockSessionsRunsLoginctl(t *testing.T) {
	f := &fakeRunner{}
	if err := LockSessions(context.Background(), f.run); err != nil {
		t.Fatal(err)
	}
	if want := [][]string{{"loginctl", "--no-ask-password", "lock-sessions"}}; !reflect.DeepEqual(f.argv, want) {
		t.Errorf("argv = %q", f.argv)
	}
	f = &fakeRunner{err: errors.New("exit status 1: Access denied")}
	if err := LockSessions(context.Background(), f.run); err == nil {
		t.Error("refused lock reported success")
	}
}

// Keep-awake holds off the idle timer only (an explicit suspend from the
// hub must still work), and the held command is sleep by absolute path.
func TestIdleInhibitArgsBlockIdleOnly(t *testing.T) {
	got := idleInhibitArgs("/usr/bin/sleep", "who", "why")
	if !slices.Contains(got, "--what=idle") || !slices.Contains(got, "--mode=block") {
		t.Errorf("args = %q, want an idle block inhibitor", got)
	}
	if n := len(got); n < 2 || got[n-2] != "/usr/bin/sleep" || got[n-1] != "infinity" {
		t.Errorf("args = %q, want to end in the absolute sleep infinity", got)
	}
}
