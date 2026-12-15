package gui

import (
	"strings"
	"testing"

	"github.com/Protomothis/smartthings-pc-control/internal/appid"
	"github.com/Protomothis/smartthings-pc-control/useraction"
)

// Both toast paths must use the Start menu shortcut's AUMID: under any
// other ID Windows files the toast in the notification center without a
// banner. The grace toast goes through useraction.ShowToast, which shows
// every toast under ToastAppID.
func TestGraceToastUsesShortcutAUMID(t *testing.T) {
	if useraction.ToastAppID != appid.AUMID {
		t.Errorf("toast AppID = %q, want %q", useraction.ToastAppID, appid.AUMID)
	}
}

func TestGraceToastActions(t *testing.T) {
	got := graceToastActions(LangKo)
	if len(got) != 2 || got[0].Arguments != "stpc://runnow" || got[1].Arguments != "stpc://cancel" {
		t.Fatalf("actions = %+v", got)
	}
	for _, a := range got {
		if a.Label == "" {
			t.Errorf("action %q has no label", a.Arguments)
		}
	}
}

func TestParseToastAction(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want toastAction
	}{
		{"stpc://runnow", toastRunNow},
		{"stpc://runnow/", toastRunNow}, // Windows may add the slash
		{"STPC://Cancel", toastCancel},
		{"stpc://update", toastUpdate},
		{" stpc://update/?from=toast ", toastUpdate},
		{"stpc://", toastNone},
		{"stpc://install", toastNone},
		{"stpc://updatex", toastNone},
		{"stpc://xcancel", toastNone},
		{"https://update", toastNone},
		{"dismiss", toastNone},
		{"", toastNone},
	} {
		if got := parseToastAction(tc.raw); got != tc.want {
			t.Errorf("parseToastAction(%q) = %d, want %d", tc.raw, got, tc.want)
		}
	}
	if !IsUpdateToastAction("stpc://update/") || IsUpdateToastAction("stpc://runnow") {
		t.Error("IsUpdateToastAction")
	}
}

// fakeToastAPI records what a toast button asked of the service.
type fakeToastAPI struct{ calls []string }

func (f *fakeToastAPI) GetConfig() (Config, error) {
	f.calls = append(f.calls, "config")
	return Config{}, nil
}
func (f *fakeToastAPI) LocalLogin() error { f.calls = append(f.calls, "login"); return nil }
func (f *fakeToastAPI) GetSchedule() (Schedule, error) {
	f.calls = append(f.calls, "schedule")
	return Schedule{Active: true, Command: "shutdown"}, nil
}
func (f *fakeToastAPI) CancelSchedule(by string) error {
	f.calls = append(f.calls, "cancel:"+by)
	return nil
}
func (f *fakeToastAPI) TestCommand(name string) (string, error) {
	f.calls = append(f.calls, "run:"+name)
	return "", nil
}

// Only the grace toast's buttons reach the service; the update button
// (the app's) and anything unknown make no call at all.
func TestRunToastActionDispatch(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want string
	}{
		{"stpc://cancel", "config cancel:toast"},
		{"stpc://runnow/", "config schedule cancel:toast run:shutdown"},
		{"stpc://update", ""},
		{"stpc://shutdown", ""},
		{"stpc://xcancel", ""},
	} {
		f := &fakeToastAPI{}
		runToastAction(f, tc.raw)
		if got := strings.Join(f.calls, " "); got != tc.want {
			t.Errorf("%s: calls %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestUpdateToastActions(t *testing.T) {
	for _, l := range []Lang{LangKo, LangEn} {
		got := updateToastActions(l)
		if len(got) != 2 {
			t.Fatalf("%s: %+v", l, got)
		}
		now, later := got[0], got[1]
		if parseToastAction(now.Arguments) != toastUpdate || now.ActivationType != "" || now.Label == "" {
			t.Errorf("%s: update now = %+v", l, now)
		}
		// [나중에] is Windows' own dismiss: nothing is launched, nothing skipped.
		if later.ActivationType != "system" || later.Arguments != "dismiss" || later.Label == "" {
			t.Errorf("%s: later = %+v", l, later)
		}
	}
}
