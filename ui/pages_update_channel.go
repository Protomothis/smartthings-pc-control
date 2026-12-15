package ui

// The update channel (#198) on the update page: 정식만 / 시험판 포함. It is
// config.json's update_channel, shared with the service's update notice
// and the WebUI, so the page is a form (forms.go) for that one key and
// saves through the save bar; the page's own checks and the shell's daily
// one use the saved channel.

import (
	"gioui.org/layout"

	"github.com/Protomothis/smartthings-pc-control/gui"
	"github.com/Protomothis/smartthings-pc-control/internal/release"
)

// updateChannels are the choices in chip order.
var updateChannels = []string{release.ChannelStable, release.ChannelPre}

// channelIndex is ch's chip; unknown values are stable.
func channelIndex(ch string) int {
	if release.NormalizeChannel(ch) == release.ChannelPre {
		return 1
	}
	return 0
}

// channelOf is the channel s says the service has: its config once read,
// tray.json before that (the start-up check runs before the login).
func channelOf(s snapshot) string {
	if s.cfgSet && s.cfg.UpdateChannel != "" {
		return release.NormalizeChannel(s.cfg.UpdateChannel)
	}
	return gui.LocalUpdateChannel()
}

// updateChannel is the channel the app's checks use now.
func (u *UI) updateChannel() string { return channelOf(u.current()) }

// channelLabel names the channel in use, for the line under the version.
func (u *UI) channelLabel() string { return u.t("ui.update.channel." + u.updateChannel() + ".short") }

func (p *updatePage) fill(_ *UI, cfg gui.Config) { p.channelSel = channelIndex(cfg.UpdateChannel) }

func (p *updatePage) dirty(_ *UI, base gui.Config) bool {
	return updateChannels[p.channelSel] != release.NormalizeChannel(base.UpdateChannel)
}

func (p *updatePage) apply(_ *UI, cfg *gui.Config) error {
	cfg.UpdateChannel = updateChannels[p.channelSel]
	return nil
}

// saved checks again on the channel just saved; the service does the same
// for its own notice.
func (p *updatePage) saved(u *UI, _ gui.SaveReply) {
	if !p.checking && !p.running {
		p.startCheck(u)
	}
}

// channelRow is the setting under 업데이트 확인: the two chips and why
// going back to stable never downgrades.
func (p *updatePage) channelRow(gtx C, u *UI) D {
	th := u.th
	labels := make([]string, len(updateChannels))
	for i, ch := range updateChannels {
		labels[i] = u.t("ui.update.channel." + ch)
	}
	return column(gtx,
		layout.Rigid(titled(th, u.t("ui.update.channel"), u.t("ui.update.channel.hint"))),
		vspace(gapS),
		layout.Rigid(func(gtx C) D { return p.channelChips.Layout(gtx, th, labels, p.channelSel) }),
	)
}
