package core

import (
	"context"
	"fmt"
	"os"
	"sync"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
	"github.com/Protomothis/smartthings-pc-control/service/notify"
	"github.com/Protomothis/smartthings-pc-control/service/secret"
	"github.com/Protomothis/smartthings-pc-control/service/telegram"
)

// NewTelegramClient builds a Bot API client for a plaintext token at
// baseURL. Callers must secret.Unprotect the stored config value first
// (LiveBotToken).
func NewTelegramClient(token, baseURL string, logf func(string, ...any)) *telegram.Client {
	cli := telegram.NewClient(token, telegram.WithBaseURL(baseURL))
	cli.Log = logf
	return cli
}

// LiveBotToken returns the usable bot token from a TelegramConfig.
// config.json stores it DPAPI-protected on Windows (issue #65); every
// consumer — the sink, the WebUI endpoints, the poller — must go through
// here (or secret.Unprotect) rather than using BotToken directly.
func LiveBotToken(tg config.TelegramConfig) (string, error) {
	return secret.Unprotect(tg.BotToken)
}

// TelegramPCName is the footer name: telegram.pc_name or the hostname.
func TelegramPCName(tg config.TelegramConfig) string {
	if tg.PCName != "" {
		return tg.PCName
	}
	if h, err := os.Hostname(); err == nil && h != "" {
		return h
	}
	return "PC"
}

// TelegramConfigured reports whether the channel can deliver at all.
func TelegramConfigured(tg config.TelegramConfig) bool {
	return tg.Enabled && tg.BotToken != "" && tg.ChatID != ""
}

// liveSinkKey is everything the inner telegram.Sink is built from; a change
// in any field rebuilds it on the next Send.
type liveSinkKey struct {
	token  string // plaintext
	chatID string
	lang   string
	detail string
	pcName string
}

// TelegramSink is the notify.Sink behind the bus. It re-reads the
// Telegram settings on every Send so enabling Telegram, changing the token
// or the language takes effect without a service restart. Events arriving
// while Telegram is disabled or incomplete are dropped silently (one log
// line per state change).
type TelegramSink struct {
	// Config is the live configuration.
	Config func() config.Config
	// BaseURL is where the Bot API clients point (telegram.DefaultBaseURL;
	// the tests use a fake server).
	BaseURL func() string
	Log     func(format string, args ...any)
	// Note, when set, may add a line to an event in the bot's language
	// (telegram.lang): an add-on lists what a host power-off takes with it
	// (the Proxmox guests, #186). The line goes into Fields["note"] of a
	// copy, for Telegram only, and the power.stopping, grace and schedule
	// templates show it. It runs on the bus worker and must answer from
	// memory: power.stopping is sent while the service stops.
	Note func(ev notify.Event, lang string) string

	mu       sync.Mutex
	key      liveSinkKey
	inner    *telegram.Sink
	onSent   func(ev notify.Event, msgID int, html string)
	disabled bool // last observed state, for the one-time log line
	started  bool
}

func (s *TelegramSink) logf(format string, args ...any) {
	if s.Log != nil {
		s.Log(format, args...)
	}
}

// SetOnSent forwards to telegram.Sink.OnSent (issue #62 records the message
// id and rendered HTML of remote.grace_scheduled with it). The callback
// survives inner-sink rebuilds caused by config changes. It runs on the
// notify.Bus worker goroutine, so it must be quick and non-blocking.
func (s *TelegramSink) SetOnSent(fn func(ev notify.Event, msgID int, html string)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onSent = fn
	if s.inner != nil {
		s.inner.OnSent = fn
	}
}

// Send implements notify.Sink. Errors from the inner sink — including
// *telegram.RateLimitError — are returned as-is so the bus throttle can
// back off.
func (s *TelegramSink) Send(ctx context.Context, ev notify.Event) error {
	tg := s.Config().Telegram
	if !TelegramConfigured(tg) {
		s.noteState(true)
		return nil
	}
	token, err := LiveBotToken(tg)
	if err != nil {
		return fmt.Errorf("telegram sink: bot token: %w", err)
	}
	inner, err := s.sinkFor(liveSinkKey{
		token:  token,
		chatID: tg.ChatID,
		lang:   tg.Lang,
		detail: tg.Detail,
		pcName: TelegramPCName(tg),
	})
	if err != nil {
		return err
	}
	s.noteState(false)
	if s.Note != nil {
		ev = withNote(ev, s.Note(ev, tg.Lang))
	}
	return inner.Send(ctx, ev)
}

// sinkFor returns the cached inner sink for key, rebuilding it when the
// key differs from the one it was built with.
func (s *TelegramSink) sinkFor(key liveSinkKey) (*telegram.Sink, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inner != nil && s.key == key {
		return s.inner, nil
	}
	r, err := telegram.NewRenderer(key.lang, key.detail)
	if err != nil {
		return nil, fmt.Errorf("telegram sink: %w", err)
	}
	inner := telegram.NewSink(NewTelegramClient(key.token, s.BaseURL(), s.Log), key.chatID, r, key.pcName)
	inner.OnSent = s.onSent
	s.inner = inner
	s.key = key
	s.logf("Telegram sink ready (chat_id=%s, lang=%s, detail=%s)", key.chatID, key.lang, key.detail)
	return inner, nil
}

// noteState logs once whenever the configured/unconfigured state flips.
func (s *TelegramSink) noteState(disabled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started && s.disabled == disabled {
		return
	}
	s.started = true
	s.disabled = disabled
	if disabled {
		s.logf("Telegram notifications are off or incomplete (enabled/bot_token/chat_id); events are dropped")
	}
}

// withNote is ev with Fields["note"] = note on a copy of its fields, ev
// itself when note is empty: the bus hands the same event to every sink.
func withNote(ev notify.Event, note string) notify.Event {
	if note == "" {
		return ev
	}
	fields := make(map[string]string, len(ev.Fields)+1)
	for k, v := range ev.Fields {
		fields[k] = v
	}
	fields["note"] = note
	ev.Fields = fields
	return ev
}
