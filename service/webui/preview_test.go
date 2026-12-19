package webui

// A preview of the pages on made-up data, for looking at them in a browser
// without the service (#193). It is skipped unless STPC_WEBUI_PREVIEW
// names an address to serve on, and then serves until the test is killed:
//
//	STPC_WEBUI_PREVIEW=127.0.0.1:5902 go test -run TestPreviewPages -timeout 0 ./service/webui
//
// The secret is "preview"; STPC_WEBUI_PREVIEW_OS=windows shows the page as
// the Windows client draws it (every command, no features list).

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
	"github.com/Protomothis/smartthings-pc-control/internal/ratelimit"
	"github.com/Protomothis/smartthings-pc-control/service/notify"
	"github.com/Protomothis/smartthings-pc-control/service/status"
	"github.com/Protomothis/smartthings-pc-control/service/telegram"
	"github.com/Protomothis/smartthings-pc-control/service/telemetry"
)

type previewStatus struct{ fakeStatus }

func (previewStatus) Hostname() string { return "pve-lab" }
func (previewStatus) Update() status.Update {
	return status.Update{Available: true, Latest: "v1.3.0"}
}
func (previewStatus) Display() string { return "on" }

type previewHub struct{ fakeHub }

func previewAdapters(cfg config.SmartThingsConfig) []status.WoLAdapter {
	ads := []status.WoLAdapter{
		{Name: "enp3s0", MAC: "A8-A1-59-12-34-56", IP: "192.168.1.55", WoLEnabled: true, WoLCapable: true},
		{Name: "enp4s0", MAC: "A8-A1-59-12-34-57", IP: "", WoLUnknown: true},
		{Name: "wlp5s0", MAC: "3C-21-9C-AA-BB-CC", IP: "192.168.1.77", WoLCapable: true},
	}
	for i := range ads {
		ads[i].Selected = (cfg.WoLMAC == "" && i == 0) || ads[i].MAC == cfg.WoLMAC
	}
	return ads
}

func (previewHub) HubLastSeen() (status.HubSeen, bool) {
	return status.HubSeen{IP: "192.168.1.20", DriverVersion: "1.3.0", At: time.Now().Add(-12 * time.Second)}, true
}
func (previewHub) WoLView(cfg config.SmartThingsConfig) (status.WoL, *status.WoLSelected) {
	ads := previewAdapters(cfg)
	pick := func(a status.WoLAdapter, src string) *status.WoLSelected {
		return &status.WoLSelected{Name: a.Name, MAC: a.MAC, IP: a.IP, WoLEnabled: a.WoLEnabled, WoLCapable: a.WoLCapable, WoLUnknown: a.WoLUnknown, Source: src}
	}
	auto := pick(ads[0], "auto")
	sel := auto
	for _, a := range ads {
		if a.Selected && cfg.WoLMAC != "" {
			sel = pick(a, "manual")
		}
	}
	return status.WoL{Ready: sel.WoLEnabled, Selected: sel, Adapters: ads}, auto
}
func (previewHub) SSDPRunning() bool { return true }
func (previewHub) LastSSDPSearch() (status.SSDPSearch, bool) {
	return status.SSDPSearch{IP: "192.168.1.20", At: time.Now().Add(-3 * time.Minute)}, true
}

type previewTelegram struct {
	fakeTelegram
	base string
}

func (p previewTelegram) Client(token string) *telegram.Client {
	return telegram.NewClient(token, telegram.WithBaseURL(p.base))
}
func (previewTelegram) Polling() bool { return true }

// fakeBotAPI answers getMe, getUpdates and sendMessage like the Bot API.
func fakeBotAPI() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var result any
		switch {
		case len(r.URL.Path) > 6 && r.URL.Path[len(r.URL.Path)-5:] == "getMe":
			result = map[string]any{"id": 1, "is_bot": true, "first_name": "PC bot", "username": "my_pc_bot"}
		case len(r.URL.Path) > 10 && r.URL.Path[len(r.URL.Path)-10:] == "getUpdates":
			result = []any{map[string]any{"update_id": 1, "message": map[string]any{"message_id": 1, "date": 0,
				"chat": map[string]any{"id": 123456789, "type": "private", "first_name": "Kim", "username": "kim"}}}}
		default:
			result = map[string]any{"message_id": 2, "date": 0, "chat": map[string]any{"id": 123456789, "type": "private"}}
		}
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
}

// previewHistory is a quarter hour of made-up readings, wobbling.
func previewHistory(since time.Time) []telemetry.Sample {
	now := time.Now().Truncate(5 * time.Second)
	var out []telemetry.Sample
	for i := telemetry.HistoryLen - 1; i >= 0; i-- {
		at := now.Add(-time.Duration(i) * 5 * time.Second)
		if !at.After(since) {
			continue
		}
		x := float64(at.Unix()) / 60
		v := func(base, amp, f float64) *float64 {
			r := math.Round((base+amp*math.Sin(x*f)+amp/3*math.Sin(x*f*3.7))*10) / 10
			return &r
		}
		out = append(out, telemetry.Sample{At: at, Telemetry: status.Telemetry{
			CPUPercent: v(28, 18, 1.3), MemPercent: v(46, 4, .2), GPUPercent: v(12, 10, .7), CPUWatts: v(24, 9, 1.3), GPUWatts: v(18, 6, .7),
		}})
	}
	return out
}

func TestPreviewPages(t *testing.T) {
	addr := os.Getenv("STPC_WEBUI_PREVIEW")
	if addr == "" {
		t.Skip("set STPC_WEBUI_PREVIEW=127.0.0.1:5902 to serve the pages on made-up data")
	}
	bot := fakeBotAPI()
	defer bot.Close()
	cfg := config.Default()
	cfg.Secret = "preview"
	cfg.WebUIRemote = true
	cfg.ShutdownGrace = true
	cfg.GraceSeconds = 30
	cfg.Telemetry.Enabled = os.Getenv("STPC_WEBUI_PREVIEW_TELEMETRY") != "off"
	cfg.SmartThings.ExposeSession = true
	cfg.Telegram = config.TelegramConfig{Enabled: true, BotToken: "123456:preview-token-abcd", ChatID: "123456789",
		ControlEnabled: true, AllowedChatIDs: []string{}, Detail: "simple", Lang: "ko",
		QuietHours: notify.QuietHours{Start: "23:00", End: "07:00", SecurityBypass: true, Digest: true}}
	cfg.Notify = notify.DefaultConfig()
	ts := &testServer{cfg: cfg}
	d := Deps{
		Config:     func() config.Config { return ts.cfg },
		SaveConfig: func(c config.Config) error { ts.cfg = c; return nil },
		Version:    func() string { return "v1.3.0-rc3" },
		Emit:       func(string, string, map[string]string) {},
		Restart:    func() {},
		Logins:     ratelimit.NewLockout(5, time.Minute, nil),
		Logs: func(context.Context, int) ([]string, error) {
			return []string{
				"2026-12-15T09:00:00+0900 pve-lab smartthings-pc-control[812]: SmartThings PC Control v1.3.0-rc3 (linux/amd64)",
				"2026-12-15T09:00:00+0900 pve-lab smartthings-pc-control[812]: /st/v1 on :5001, WebUI on :5002",
				"2026-12-15T09:00:01+0900 pve-lab smartthings-pc-control[812]: SSDP responder on enp3s0 192.168.1.55",
				"2026-12-15T09:00:12+0900 pve-lab smartthings-pc-control[812]: hub 192.168.1.20 driver 1.3.0",
			}, nil
		},
		TelemetryHistory: previewHistory,
		Status:           previewStatus{fakeStatus{ts}},
		Hub:              previewHub{},
		Commands:         fakeCommands{},
		Awake:            fakeAwake{},
		Media:            fakeMedia{},
		Presets:          fakePresets{},
		Notify:           fakeNotifier{},
		Telegram:         previewTelegram{base: bot.URL},
		Heartbeat:        fakeHeartbeat{},
	}
	goos := "linux"
	if os.Getenv("STPC_WEBUI_PREVIEW_OS") == "windows" {
		goos = "windows"
	} else {
		d.Features = func() []string { return []string{"hibernate"} }
	}
	ts.Server = New(d)
	ts.goos = goos
	ts.Uptime = func() time.Duration { return 26*time.Hour + 14*time.Minute }
	t.Logf("serving the preview on http://%s/ (secret: preview)", addr)
	if err := http.ListenAndServe(addr, ts.Routes(true)); err != nil {
		t.Fatal(err)
	}
}
