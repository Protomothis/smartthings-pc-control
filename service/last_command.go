package service

// The last remote command (status last_command, Telegram /status) and the
// notification bus the bot pauses and resumes.

import (
	"time"

	"github.com/Protomothis/smartthings-pc-control/service/core"
	"github.com/Protomothis/smartthings-pc-control/service/notify"
)

// serviceStartedAt approximates process start for the /status uptime line.
var serviceStartedAt = time.Now()

// remoteRecord is the last SmartThings command, for /status.
type remoteRecord = core.Remote

// presetRecord is the preset part of a remoteRecord.
type presetRecord = core.PresetRecord

// lastRemote is the last remote command (core.LastCommand).
var lastRemote = &core.LastCommand{}

// noteRemoteCommandBy records the last command and the path it arrived on
// (recordCommand decides which commands count).
func noteRemoteCommandBy(command, from, origin string) {
	lastRemote.Note(command, from, origin)
}

// notePresetCommand records a preset run as the last remote command.
func notePresetCommand(p Preset, from, origin, result string) {
	lastRemote.NotePreset(p.Slot, p.Name, from, origin, result)
}

func getLastRemote() remoteRecord { return lastRemote.Get() }

// currentBus returns the notification bus or nil (before startNotifier).
func currentBus() *notify.Bus { return notifier.Bus() }
