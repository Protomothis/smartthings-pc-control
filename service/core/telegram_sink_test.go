package core

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
	"github.com/Protomothis/smartthings-pc-control/service/notify"
)

// fakeBotAPI records the Bot API calls: token, method and chat_id.
type fakeBotAPI struct {
	mu    sync.Mutex
	calls [][3]string
}

func newFakeBotAPI(t *testing.T) (*fakeBotAPI, string) {
	f := &fakeBotAPI{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, method, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/bot"), "/")
		var body map[string]any
		raw, _ := io.ReadAll(r.Body)
		json.Unmarshal(raw, &body)
		chat, _ := body["chat_id"].(string)
		f.mu.Lock()
		f.calls = append(f.calls, [3]string{token, method, chat})
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"ok":true,"result":{"message_id":7,"chat":{"id":42,"type":"private"}}}`)
	}))
	t.Cleanup(srv.Close)
	return f, srv.URL
}

func (f *fakeBotAPI) last() [3]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		return [3]string{}
	}
	return f.calls[len(f.calls)-1]
}

// The inner sink is reused while the Telegram settings stay the same and
// rebuilt when they change, with OnSent carried over.
func TestTelegramSinkRebuildsOnConfigChange(t *testing.T) {
	f, url := newFakeBotAPI(t)
	var mu sync.Mutex
	cfg := config.Config{Telegram: config.TelegramConfig{Enabled: true, BotToken: "123:abc", ChatID: "42", Lang: "ko", Detail: "full", PCName: "TEST"}}
	s := &TelegramSink{
		Config:  func() config.Config { mu.Lock(); defer mu.Unlock(); return cfg },
		BaseURL: func() string { return url },
	}
	ev := notify.Event{Category: "system", Kind: "test", Fields: map[string]string{}}

	if err := s.Send(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	first := s.inner
	if err := s.Send(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	if s.inner != first {
		t.Error("unchanged config must reuse the inner sink")
	}

	mu.Lock()
	cfg.Telegram.BotToken, cfg.Telegram.ChatID, cfg.Telegram.Lang = "777:rotated", "99", "en"
	mu.Unlock()
	var got notify.Event
	s.SetOnSent(func(e notify.Event, _ int, _ string) { got = e })
	if err := s.Send(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	if s.inner == first {
		t.Error("token change must rebuild the inner sink")
	}
	if c := f.last(); c[0] != "777:rotated" || c[1] != "sendMessage" || c[2] != "99" {
		t.Errorf("last call = %v", c)
	}
	if got.Key() != "system.test" {
		t.Error("OnSent must be re-applied to the rebuilt sink")
	}
}

// Note (#186) puts a line into the message in the bot's language, on a
// copy: the event the other sinks get keeps its fields.
func TestTelegramSinkNote(t *testing.T) {
	var mu sync.Mutex
	var texts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		raw, _ := io.ReadAll(r.Body)
		json.Unmarshal(raw, &body)
		text, _ := body["text"].(string)
		mu.Lock()
		texts = append(texts, text)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"ok":true,"result":{"message_id":7,"chat":{"id":42,"type":"private"}}}`)
	}))
	t.Cleanup(srv.Close)
	cfg := config.Config{Telegram: config.TelegramConfig{Enabled: true, BotToken: "123:abc", ChatID: "42", Lang: "en", Detail: "simple", PCName: "TEST"}}
	var langs []string
	s := &TelegramSink{
		Config:  func() config.Config { return cfg },
		BaseURL: func() string { return srv.URL },
		Note: func(ev notify.Event, lang string) string {
			langs = append(langs, lang)
			if ev.Key() == "power.stopping" {
				return "Running guests: 101 web <vm>"
			}
			return ""
		},
	}
	stopping := notify.Event{Category: "power", Kind: "stopping", Fields: map[string]string{"reason": "shutdown"}}
	if err := s.Send(context.Background(), stopping); err != nil {
		t.Fatal(err)
	}
	if err := s.Send(context.Background(), notify.Event{Category: "power", Kind: "started", Fields: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	if _, ok := stopping.Fields["note"]; ok {
		t.Error("the note was written into the shared event")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(texts) != 2 || !strings.Contains(texts[0], "Running guests: 101 web &lt;vm&gt;") {
		t.Errorf("stopping message = %q", texts)
	}
	if strings.Contains(texts[1], "Running guests") {
		t.Errorf("note on an event it was not for: %q", texts[1])
	}
	if len(langs) != 2 || langs[0] != "en" {
		t.Errorf("Note got languages %v", langs)
	}
}
