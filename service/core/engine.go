package core

// One path for every catalogue command (#127): the legacy
// /{secret}/{command} URL, POST /st/v1/command, POST /api/command (the app,
// tray, toast and WebUI) and the Telegram bot all end in Engine.Dispatch,
// so the grace rule, last_command and the notifications cannot drift apart
// between them — on either client.

import (
	"slices"
	"sync"
	"time"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
	"github.com/Protomothis/smartthings-pc-control/service/notify"
	"github.com/Protomothis/smartthings-pc-control/service/power"
	"github.com/Protomothis/smartthings-pc-control/service/status"
)

// EmitFunc raises a catalogue event on the notification bus
// (Notifier.Emit). Field values must already be human-readable.
type EmitFunc func(cat, kind string, fields map[string]string, actions ...notify.Action)

// Command is one catalogue entry: the reply of the legacy URL and what
// runs. A nil Execute (ping) runs nothing.
type Command struct {
	Response string // HTTP response message
	Execute  func()
}

// Origin is the path a command or a schedule came by (power.Origin).
type Origin = power.Origin

// Mode says whether a command may wait out the grace period.
type Mode int

const (
	// ModeDefault defers a grace command while shutdown_grace is on.
	ModeDefault Mode = iota
	// ModeGrace defers a grace command even with shutdown_grace off: the
	// driver's mode "grace" (edge-driver doc §3.3).
	ModeGrace
	// ModeImmediate never defers: the person asking is at the PC, has
	// confirmed it already (Telegram), or the driver said "immediate".
	ModeImmediate
)

// GraceCommands are the commands the grace period defers. forceshutdown
// is the escape hatch and always runs immediately; lock and screen off
// are harmless.
var GraceCommands = map[string]bool{
	"shutdown":  true,
	"restart":   true,
	"suspend":   true,
	"hibernate": true,
}

// GraceCommandList is GraceCommands sorted (the bot's confirmation
// prompts and the help).
func GraceCommandList() []string {
	names := make([]string, 0, len(GraceCommands))
	for name := range GraceCommands {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// Engine runs the catalogue for every caller. The func fields are read on
// every call, so a saved setting or a test's stub takes effect at once.
type Engine struct {
	// Commands is the catalogue. The map is read on each dispatch, so a
	// test may swap one entry.
	Commands map[string]Command
	// Config is the live configuration (shutdown_grace, grace_seconds).
	Config func() config.Config
	// Schedule arms a grace deferral (origin OriginRemote); the Windows
	// client also wakes the tray app there for the toast.
	Schedule func(command string, delay time.Duration, origin Origin) error
	// GraceActions are the buttons on remote.grace_scheduled.
	GraceActions func() []notify.Action
	Emit         EmitFunc
	Log          func(format string, args ...any)
	// Last is the last remote command store.
	Last *LastCommand
}

// Known reports whether name is a catalogue command.
func (e *Engine) Known(name string) bool {
	_, ok := e.Commands[name]
	return ok
}

// Record remembers name as last_command (status, Telegram /status), under
// origin's wire name: "remote" for the legacy URL, "smartthings", "ui".
// ping is never recorded, and neither are the bot's own commands — the
// bot reports those itself.
func (e *Engine) Record(name, from string, origin Origin) {
	if name == "ping" || origin == power.OriginTelegram {
		return
	}
	e.Last.Note(name, from, origin.String())
}

// NotifiesCommand reports whether a command that runs now is announced as
// remote.received / remote.force. Commands from the network are; of the
// UIs on this PC only the WebUI can be another device — telling the person
// at the PC on Telegram what they just pressed is noise — and the bot does
// not announce its own commands.
func NotifiesCommand(name, from string, origin Origin) bool {
	switch {
	case name == "ping": // ping is never notified
		return false
	case origin == power.OriginUI:
		return from == "webui"
	}
	return origin == power.OriginRemote || origin == power.OriginSmartThings
}

// Dispatch runs the catalogue command name for a caller: from is who
// asked (an address, a UI name), origin the path it came by. It records
// the command (Record), then either defers it by the grace period — a
// remote grace schedule, so the tray toast appears and
// remote.grace_scheduled carries the cancel buttons — or announces it and
// starts it in the background.
//
// deferred is the grace period when the command was scheduled, 0 when it
// runs now; ok is false for a name the catalogue does not have.
// forceshutdown is never deferred.
func (e *Engine) Dispatch(name, from string, origin Origin, mode Mode) (deferred time.Duration, ok bool) {
	cmd, ok := e.Commands[name]
	if !ok {
		return 0, false
	}
	e.Record(name, from, origin)

	cfg := e.Config()
	if mode != ModeImmediate && name != "forceshutdown" && GraceCommands[name] &&
		(cfg.ShutdownGrace || mode == ModeGrace) {
		grace := cfg.GraceDuration()
		// OriginRemote whoever asked: this deferral exists so the tray
		// toast appears, and the app words it as SmartThings.
		if err := e.Schedule(name, grace, power.OriginRemote); err == nil {
			e.Log("Command: %s from %s deferred %s (grace period — cancel from the app or tray)", name, from, power.FormatDelay(grace))
			var actions []notify.Action
			if e.GraceActions != nil {
				actions = e.GraceActions()
			}
			e.Emit("remote", "grace_scheduled", map[string]string{
				"command":    name,
				"from":       from,
				"delay":      power.FormatDelay(grace),
				"execute_at": time.Now().Add(grace).Format("15:04:05"),
			}, actions...)
			return grace, true
		}
		e.Log("WARNING: grace scheduling failed for %s, executing immediately", name)
	}

	e.Log("Command: %s from %s (%s)", name, from, origin)
	if NotifiesCommand(name, from, origin) {
		if name == "forceshutdown" {
			e.Emit("remote", "force", map[string]string{"from": from})
		} else {
			e.Emit("remote", "received", map[string]string{"command": name, "from": from})
		}
	}
	if cmd.Execute != nil {
		go cmd.Execute()
	}
	return 0, true
}

// ---- last_command ----------------------------------------------------------

// Remote is the last remote command (status last_command, Telegram
// /status).
type Remote struct {
	Command string
	From    string
	// Origin is the path it arrived on: "remote" for the legacy
	// /{secret}/{command} URL, "smartthings" for /st/v1/command (#67).
	Origin string
	At     time.Time
	// Preset is set for a "preset" command (#109): which slot ran, under
	// which name, and the outcome ("started" or an error code).
	Preset *PresetRecord
}

// PresetRecord is the preset part of a Remote.
type PresetRecord struct {
	Slot   int
	Name   string
	Result string
}

// LastCommand holds the last remote command; the zero value is empty.
type LastCommand struct {
	mu sync.Mutex
	r  Remote
}

// Note records a command and the path it arrived on.
func (l *LastCommand) Note(command, from, origin string) {
	l.Swap(Remote{Command: command, From: from, Origin: origin, At: time.Now()})
}

// NotePreset records a preset run.
func (l *LastCommand) NotePreset(slot int, name, from, origin, result string) {
	l.Swap(Remote{Command: "preset", From: from, Origin: origin, At: time.Now(),
		Preset: &PresetRecord{Slot: slot, Name: name, Result: result}})
}

// Get returns the record; Command is "" before one.
func (l *LastCommand) Get() Remote {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.r
}

// Swap replaces the record and returns the one before (tests restore it).
func (l *LastCommand) Swap(r Remote) (prev Remote) {
	l.mu.Lock()
	defer l.mu.Unlock()
	prev, l.r = l.r, r
	return prev
}

// Block is the record as the status reports it, nil before one.
func (l *LastCommand) Block() *status.LastCommand {
	lr := l.Get()
	if lr.Command == "" {
		return nil
	}
	out := &status.LastCommand{
		Command: lr.Command,
		Origin:  lr.Origin,
		At:      lr.At.Format(time.RFC3339),
	}
	if p := lr.Preset; p != nil {
		out.Preset = &status.PresetRef{Slot: p.Slot, Name: p.Name}
		out.Result = p.Result
	}
	return out
}
