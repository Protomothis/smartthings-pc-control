package ui

import (
	"strings"
	"testing"

	"github.com/Protomothis/smartthings-pc-control/gui"
)

// #198: the update page checks on the service's channel, says which under
// the version, ignores the shell's answer from another channel, and edits
// the channel as a form (the save bar posts update_channel).
func TestUpdatePageChannel(t *testing.T) {
	list := sampleReleases("v1.2.5")
	f := &fakeUpdater{chk: gui.NewChannelCheck(&list[0], list, "pre")}
	u, p, _ := updateUI(t, "v1.2.4", f)
	u.lang = gui.LangKo
	u.setConfig(gui.Config{Port: 5001, UpdateChannel: "pre"})
	u.syncForms(u.current())
	// A stable answer the shell had before the switch is not this channel's.
	u.update(func(s *snapshot) { s.updateTag, s.updateCheck = "v1.2.3", sampleCheck("v1.2.3") })
	u.open(pageUpdate)
	settle(t, u, func() bool { return !p.checking })
	f.mu.Lock()
	asked := strings.Join(f.channels, " ")
	f.mu.Unlock()
	if asked != "pre" {
		t.Errorf("checked on %q, want pre", asked)
	}
	if p.latest.Tag() != "v1.2.5" || p.latest.Channel() != "pre" {
		t.Errorf("latest = %s on %s", p.latest.Tag(), p.latest.Channel())
	}
	if h := p.hero(u); !strings.Contains(h.sub, "시험판 채널") {
		t.Errorf("hero sub %q does not name the channel", h.sub)
	}

	base := *u.formSt.base
	if p.channelSel != 1 || p.dirty(u, base) {
		t.Fatalf("filled sel %d, dirty %v", p.channelSel, p.dirty(u, base))
	}
	p.channelSel = 0
	if !p.dirty(u, base) || !u.formDirty(p) {
		t.Error("choosing stable is not an unsaved change")
	}
	sent := base
	if err := p.apply(u, &sent); err != nil || sent.UpdateChannel != "stable" {
		t.Errorf("apply = %q, %v", sent.UpdateChannel, err)
	}
	if wire := gui.WireConfig(sent, false); wire.UpdateChannel != "stable" || wire.Port != 5001 {
		t.Errorf("wire = %+v", wire)
	}
	// After the save the page checks again, on the saved channel.
	u.setConfig(sent)
	p.saved(u, gui.SaveReply{})
	settle(t, u, func() bool { return !p.checking })
	f.mu.Lock()
	asked = strings.Join(f.channels, " ")
	f.mu.Unlock()
	if asked != "pre stable" {
		t.Errorf("checks on %q, want pre then stable", asked)
	}
}

// On pre the release notes list the rc releases since this version too.
func TestUpdateNotesChannel(t *testing.T) {
	list := sampleReleases("v1.3.0-rc2")
	list[0].Prerelease = true
	pre := gui.NewChannelCheck(&list[0], list, "pre")
	if got := gui.UpdateNotes(pre, "v1.2.2"); len(got) != 2 || got[0].TagName != "v1.3.0-rc2" {
		t.Errorf("pre notes = %v", got)
	}
	stable := gui.NewChannelCheck(&list[1], list, "stable")
	if got := gui.UpdateNotes(stable, "v1.2.2"); len(got) != 1 || got[0].TagName != "v1.2.3" {
		t.Errorf("stable notes = %v", got)
	}
}
