package session

import (
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// flappingWTS is a locked console (2) next to a session (3) that is
// unlocked while it is connected; connected says whether it is now.
func flappingWTS(s *Settler, connected *bool, loggedOn map[uint32]bool) WTS {
	return WTS{
		ConsoleSession: func() uint32 { return 2 },
		QueryUserToken: func(id uint32) (windows.Token, error) {
			if !loggedOn[id] {
				return 0, windows.ERROR_NO_TOKEN
			}
			return windows.Token(windows.CurrentProcess()), nil
		},
		Sessions: func() ([]Row, error) {
			state := uint32(windows.WTSDisconnected)
			if *connected {
				state = windows.WTSActive
			}
			return []Row{{ID: 2, State: windows.WTSActive}, {ID: 3, State: state}}, nil
		},
		Locked: func(id uint32) (bool, error) { return id == 2, nil },
		Settle: s,
	}
}

func lookup(t *testing.T, w WTS) uint32 {
	t.Helper()
	id, err := w.ActiveUserID()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// #183: a session that connects for 9 seconds and drops for 7 never holds
// out for TargetSettle, so the target stays on the console; one that stays
// connected becomes the target once it has.
func TestSettlerHoldsThroughAFlappingSession(t *testing.T) {
	now := time.Date(2026, 12, 5, 13, 0, 0, 0, time.UTC)
	s := NewSettler(TargetSettle)
	s.now = func() time.Time { return now }
	connected := false
	w := flappingWTS(s, &connected, map[uint32]bool{2: true, 3: true})

	if got := lookup(t, w); got != 2 {
		t.Fatalf("first lookup %d, want the console", got)
	}
	for cycle := 0; cycle < 10; cycle++ {
		connected = true
		for i := 0; i < 2; i++ { // 2 lookups 5s apart while connected
			now = now.Add(5 * time.Second)
			if got := lookup(t, w); got != 2 {
				t.Fatalf("cycle %d: target moved to %d while session 3 flaps", cycle, got)
			}
		}
		connected = false
		now = now.Add(6 * time.Second)
		if got := lookup(t, w); got != 2 {
			t.Fatalf("cycle %d: target %d", cycle, got)
		}
	}

	connected = true
	var got uint32
	for i := 0; i < 5; i++ {
		now = now.Add(5 * time.Second)
		got = lookup(t, w)
	}
	if got != 3 {
		t.Fatalf("session 3 connected for 25s: target %d, want 3", got)
	}
	// And back: the console wins once 3 drops, after the same wait.
	connected = false
	now = now.Add(5 * time.Second)
	if got := lookup(t, w); got != 3 {
		t.Fatalf("target left session 3 at once: %d", got)
	}
	now = now.Add(TargetSettle)
	if got := lookup(t, w); got != 2 {
		t.Fatalf("target %d, want the console back", got)
	}
}

// A held target whose user logged off is replaced at once.
func TestSettlerFollowsALogoff(t *testing.T) {
	now := time.Date(2026, 12, 5, 13, 0, 0, 0, time.UTC)
	s := NewSettler(TargetSettle)
	s.now = func() time.Time { return now }
	connected := true
	loggedOn := map[uint32]bool{2: true, 3: true}
	w := flappingWTS(s, &connected, loggedOn)
	if got := lookup(t, w); got != 3 {
		t.Fatalf("first lookup %d, want the unlocked session", got)
	}
	loggedOn[3] = false
	now = now.Add(time.Second)
	if got := lookup(t, w); got != 2 {
		t.Fatalf("target %d after session 3 logged off, want 2", got)
	}
}

// Nobody logged in forgets the target: the next login is taken at once.
func TestSettlerForgetsWhenNobodyIsLoggedIn(t *testing.T) {
	s := NewSettler(time.Hour)
	connected := false
	loggedOn := map[uint32]bool{2: true}
	w := flappingWTS(s, &connected, loggedOn)
	if got := lookup(t, w); got != 2 {
		t.Fatalf("target %d", got)
	}
	loggedOn[2] = false
	if _, err := w.ActiveUserID(); err == nil {
		t.Fatal("nobody logged in, yet a session")
	}
	connected, loggedOn[3] = true, true
	if got := lookup(t, w); got != 3 {
		t.Fatalf("target %d, want the new login at once", got)
	}
}
