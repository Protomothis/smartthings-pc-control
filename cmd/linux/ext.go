package main

// What an Extension (agent.go) may bring besides catalogue commands
// (#186, linux-agent.md §7). Each is an optional interface the client
// finds by type assertion, so an add-on implements only what it uses and
// the client still knows no add-on: main.go registers them.

import (
	"bufio"
	"flag"
	"io"

	"github.com/Protomothis/smartthings-pc-control/service/notify"
	"github.com/Protomothis/smartthings-pc-control/service/tgcontrol"
	"github.com/Protomothis/smartthings-pc-control/service/webui"
)

// Attacher is told, before Start, how to reach the client: emit raises a
// notification, lang is the bot's language ("ko" or "en"), and changed
// says the add-on turned on or off (the bot's command menu follows).
type Attacher interface {
	Attach(emit func(category, kind string, fields map[string]string), lang func() string, changed func())
}

// StatusBlock puts a block under the status "extensions", keyed by the
// add-on's Name; ok false leaves it out. A memory read: the power.stopping
// push builds its status from it.
type StatusBlock interface {
	StatusBlock() (block any, ok bool)
}

// TelegramCommands are the add-on's slash commands and its /status lines.
type TelegramCommands interface {
	TelegramCommands() []tgcontrol.ExtCommand
	TelegramStatus(lang string) []string
}

// WebUIExtension is the add-on's cards on the WebUI page.
type WebUIExtension interface {
	WebUI() webui.Extension
}

// EventNote may add a line to a Telegram notification (core.TelegramSink.Note):
// from memory, it runs while the service stops.
type EventNote interface {
	EventNote(ev notify.Event, lang string) string
}

// SetupStep is the add-on's part of `setup`: its flags, a question in the
// interview, and its lines in "Next:".
type SetupStep interface {
	// SetupFlags registers its flags on the `setup` flag set.
	SetupFlags(fs *flag.FlagSet)
	// SetupGiven reports whether one of its flags was given.
	SetupGiven() bool
	// SetupRun applies its flags, or with interactive asks through yesNo
	// (Enter keeps def). It runs after config.json is saved.
	SetupRun(interactive bool, yesNo func(question string, def bool) bool, stdout, stderr io.Writer) error
	// NextLines are its lines in setup's "Next:" (may be none).
	NextLines() []string
}

// CLICommand is a subcommand of its own (`smartthings-pc-control proxmox …`)
// and its lines in `status`.
type CLICommand interface {
	CLIName() string
	// CLIUsage is its line in the usage text.
	CLIUsage() string
	RunCLI(args []string, stdin *bufio.Reader, stdout, stderr io.Writer) int
	// CLIStatus are its lines in `status` (none when it has nothing to say).
	CLIStatus() []string
}

// extStatusBlocks is stapi's Deps.Extensions.
func extStatusBlocks(exts []Extension) func() map[string]any {
	return func() map[string]any {
		var out map[string]any
		for _, x := range exts {
			if sb, ok := x.(StatusBlock); ok {
				if b, ok := sb.StatusBlock(); ok {
					if out == nil {
						out = map[string]any{}
					}
					out[x.Name()] = b
				}
			}
		}
		return out
	}
}

// extTelegram is tgcontrol's Deps.Extra and Deps.ExtraStatus.
func extTelegram(exts []Extension) ([]tgcontrol.ExtCommand, func(lang string) []string) {
	var cmds []tgcontrol.ExtCommand
	var tcs []TelegramCommands
	for _, x := range exts {
		if tc, ok := x.(TelegramCommands); ok {
			cmds = append(cmds, tc.TelegramCommands()...)
			tcs = append(tcs, tc)
		}
	}
	if len(tcs) == 0 {
		return nil, nil
	}
	return cmds, func(lang string) []string {
		var out []string
		for _, tc := range tcs {
			out = append(out, tc.TelegramStatus(lang)...)
		}
		return out
	}
}

// extWebUI is webui's Deps.Extensions.
func extWebUI(exts []Extension) []webui.Extension {
	var out []webui.Extension
	for _, x := range exts {
		if w, ok := x.(WebUIExtension); ok && w.WebUI() != nil {
			out = append(out, w.WebUI())
		}
	}
	return out
}

// extNote is core.TelegramSink's Note: every add-on's line, one per line.
func extNote(exts []Extension) func(ev notify.Event, lang string) string {
	var notes []EventNote
	for _, x := range exts {
		if n, ok := x.(EventNote); ok {
			notes = append(notes, n)
		}
	}
	if len(notes) == 0 {
		return nil
	}
	return func(ev notify.Event, lang string) string {
		out := ""
		for _, n := range notes {
			if s := n.EventNote(ev, lang); s != "" {
				if out != "" {
					out += "\n"
				}
				out += s
			}
		}
		return out
	}
}

// extCLI is the add-on subcommand name, nil when there is none.
func extCLI(exts []Extension, name string) CLICommand {
	for _, x := range exts {
		if c, ok := x.(CLICommand); ok && c.CLIName() == name {
			return c
		}
	}
	return nil
}
