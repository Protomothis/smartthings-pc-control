package core

// The process-wide notification pipeline (design doc §4): the bus, the
// device-state taps and the grace buttons.

import (
	"context"
	"sync"
	"time"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
	"github.com/Protomothis/smartthings-pc-control/service/notify"
)

// Notifier owns the notification bus. It is nil until Start runs (and in
// most tests), which makes Emit a no-op.
type Notifier struct {
	// Config is the live configuration: the notify and quiet-hours
	// settings are read on every event (hot reload).
	Config func() config.Config
	Log    func(format string, args ...any)
	// Debug makes the sink-less bus log every event it would have
	// delivered (STPC_NOTIFY_DEBUG=1).
	Debug bool

	mu  sync.RWMutex
	bus *notify.Bus
}

// Bus returns the bus or nil (before Start, after Stop).
func (n *Notifier) Bus() *notify.Bus {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return n.bus
}

// Emit queues a catalogue event next to the log line that reports it.
// Field values must already be human-readable (power.FormatDelay,
// 15:04:05). Safe to call before Start or after Stop.
func (n *Notifier) Emit(cat, kind string, fields map[string]string, actions ...notify.Action) {
	b := n.Bus()
	if b == nil {
		return
	}
	b.Emit(notify.Event{
		Category: cat,
		Kind:     kind,
		At:       time.Now(),
		Fields:   fields,
		Actions:  actions,
	})
}

// EmitDevice reports a device-state change (display.changed,
// session.locked/unlocked, awake.changed, battery.changed) to the bus taps
// only — the SmartThings push sink in practice. Device state is not a
// notification (edge-driver doc §3.5), so it never reaches Telegram and
// has no catalogue entry.
func (n *Notifier) EmitDevice(cat, kind string, fields map[string]string) {
	b := n.Bus()
	if b == nil {
		return
	}
	b.TapOnly(notify.Event{
		Category: cat,
		Kind:     kind,
		At:       time.Now(),
		Fields:   fields,
	})
}

// Start builds the bus on top of sink, reading the notify and quiet-hours
// settings from the live config on every event. A nil sink installs a
// debug sink so the pipeline still runs. Each tap is attached raw — the
// SmartThings hub push (#68) rides on one so device state reaches the
// Edge driver unfiltered. Calling it again replaces (and closes) the
// previous bus.
func (n *Notifier) Start(sink notify.Sink, taps ...func(notify.Event)) {
	if sink == nil {
		sink = debugSink{n}
	}
	b := notify.New(notify.Options{
		Sink:   sink,
		Config: func() notify.Config { return n.Config().Notify },
		Quiet:  func() notify.QuietHours { return n.Config().Telegram.QuietHours },
		Log:    n.Log,
	})
	for _, tap := range taps {
		b.Tap(tap)
	}
	n.mu.Lock()
	old := n.bus
	n.bus = b
	n.mu.Unlock()
	old.Close()
}

// Stop closes the bus (delivering what is already queued) and turns Emit
// back into a no-op.
func (n *Notifier) Stop() {
	n.mu.Lock()
	old := n.bus
	n.bus = nil
	n.mu.Unlock()
	old.Close()
}

// debugSink stands in for a real channel while none is configured.
type debugSink struct{ n *Notifier }

func (d debugSink) Send(_ context.Context, ev notify.Event) error {
	if d.n.Debug && d.n.Log != nil {
		d.n.Log("notify(debug): %s %v", ev.Key(), ev.Fields)
	}
	return nil
}

// notifyLabels are the inline-button captions, ko then en.
var notifyLabels = map[string][2]string{
	"run_now": {"바로 실행", "Run now"},
	"cancel":  {"취소", "Cancel"},
}

// notifyLabel picks the caption for telegram.lang.
func notifyLabel(key, lang string) string {
	l := notifyLabels[key]
	if lang == "en" {
		return l[1]
	}
	return l[0]
}

// GraceActions are the buttons on remote.grace_scheduled (design doc §8)
// in the language lang (telegram.lang); tgcontrol handles their payloads
// (#62).
func GraceActions(lang string) []notify.Action {
	return []notify.Action{
		{Label: notifyLabel("run_now", lang), Data: "runnow:"},
		{Label: notifyLabel("cancel", lang), Data: "cancel:"},
	}
}
