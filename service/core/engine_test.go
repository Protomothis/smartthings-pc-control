package core

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
	"github.com/Protomothis/smartthings-pc-control/service/notify"
	"github.com/Protomothis/smartthings-pc-control/service/power"
)

type recorder struct {
	mu     sync.Mutex
	events []string
}

func (r *recorder) emit(cat, kind string, _ map[string]string, _ ...notify.Action) {
	r.mu.Lock()
	r.events = append(r.events, cat+"."+kind)
	r.mu.Unlock()
}

func (r *recorder) got() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.events...)
}

// The grace rule, last_command and the notifications of one dispatch, the
// way both clients run them (§3.3).
func TestEngineDispatch(t *testing.T) {
	ran := make(chan string, 4)
	commands := map[string]Command{
		"shutdown":      {Execute: func() { ran <- "shutdown" }},
		"forceshutdown": {Execute: func() { ran <- "forceshutdown" }},
		"ping":          {},
	}
	cfg := config.Config{ShutdownGrace: true, GraceSeconds: 30}
	var scheduled []string
	rec := &recorder{}
	e := &Engine{
		Commands: commands,
		Config:   func() config.Config { return cfg },
		Schedule: func(c string, d time.Duration, o Origin) error {
			scheduled = append(scheduled, c+" "+d.String()+" "+o.String())
			return nil
		},
		Emit: rec.emit,
		Log:  func(string, ...any) {},
		Last: &LastCommand{},
	}

	cases := []struct {
		name, from string
		origin     Origin
		mode       Mode
		deferred   bool
		runs       string
		last       string
	}{
		{"shutdown", "10.0.0.5", power.OriginSmartThings, ModeDefault, true, "", "smartthings"},
		{"shutdown", "10.0.0.5", power.OriginSmartThings, ModeImmediate, false, "shutdown", "smartthings"},
		{"forceshutdown", "10.0.0.5", power.OriginSmartThings, ModeGrace, false, "forceshutdown", "smartthings"},
		{"shutdown", "telegram", power.OriginTelegram, ModeImmediate, false, "shutdown", ""},
	}
	for _, c := range cases {
		e.Last.Swap(Remote{})
		deferred, ok := e.Dispatch(c.name, c.from, c.origin, c.mode)
		if !ok || (deferred > 0) != c.deferred {
			t.Fatalf("%+v: deferred %v ok %v", c, deferred, ok)
		}
		if c.runs != "" {
			select {
			case got := <-ran:
				if got != c.runs {
					t.Errorf("%+v: ran %s", c, got)
				}
			case <-time.After(2 * time.Second):
				t.Fatalf("%+v: nothing ran", c)
			}
		}
		if got := e.Last.Get().Origin; got != c.last {
			t.Errorf("%+v: last_command origin %q", c, got)
		}
	}
	if len(scheduled) != 1 || scheduled[0] != "shutdown 30s remote" {
		t.Errorf("scheduled = %v", scheduled)
	}
	want := []string{"remote.grace_scheduled", "remote.received", "remote.force"}
	if got := rec.got(); len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("events = %v, want %v", got, want)
	}
	if _, ok := e.Dispatch("lock", "x", power.OriginUI, ModeDefault); ok {
		t.Error("a command outside the catalogue was accepted")
	}
}

// state.json across a restart: the clean-shutdown flag is read once, and
// a saved schedule comes back armed.
func TestStateFileCleanShutdownAndSchedule(t *testing.T) {
	path := filepath.Join(t.TempDir(), StateFileName)
	f := &StateFile{}
	if f.TakeCleanShutdown(path) {
		t.Fatal("a missing file reported a clean shutdown")
	}
	f.MarkCleanShutdown(path)
	if !f.TakeCleanShutdown(path) || f.TakeCleanShutdown(path) {
		t.Fatal("the flag must be read exactly once")
	}

	at := time.Now().Add(time.Hour).Truncate(time.Second)
	f.SaveSchedule(path, &power.Task{Command: "restart", ExecuteAt: at, Origin: power.OriginTelegram})
	s := &power.Scheduler{Lookup: LookupIn(map[string]Command{"restart": {}})}
	f.RestoreSchedule(path, s)
	defer s.End("test", false)
	cur, ok := s.Current()
	if !ok || cur.Command != "restart" || !cur.ExecuteAt.Equal(at) || cur.Origin != power.OriginTelegram {
		t.Fatalf("restored %+v %v", cur, ok)
	}
	if v := ScheduleView(s); v["active"] != true || v["command"] != "restart" || v["origin"] != "telegram" {
		t.Errorf("view = %v", v)
	}
}
