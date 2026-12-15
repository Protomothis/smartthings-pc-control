package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
	"github.com/Protomothis/smartthings-pc-control/service/telegram"
)

// refusedTelegram is fakeTelegram against a port nothing listens on, so
// /api/telegram/me and /chats fail at once with a transport error — the
// kind that carries the request URL, and with it /bot<token>/.
type refusedTelegram struct{ fakeTelegram }

func (refusedTelegram) Client(token string) *telegram.Client {
	return telegram.NewClient(token, telegram.WithBaseURL("http://127.0.0.1:1"))
}

// No authenticated GET hands out the PC secret or the bot token (#196).
// The secret also authenticates the hub (X-PC-Secret), so a browser
// session — on the LAN when remote access is on — must not be able to read
// it back. Only the desktop app's local trusted session, whose user can
// read config.json anyway, gets the secret, and only from /api/config.
func TestNoSecretInGETResponses(t *testing.T) {
	const pcSecret = "pc-secret-0123456789abcdef"
	const botToken = "123456789:AAleakCheckTokenValue9876"
	ts := newTestServer(t, config.Config{
		Port: 5001, Secret: pcSecret, WebUIRemote: true,
		Telegram: config.TelegramConfig{Enabled: true, BotToken: botToken, ChatID: "42", Lang: "ko", Detail: "simple"},
	}.WithDefaults())
	ts.d.Telegram = refusedTelegram{}
	ts.SetSessionToken("browser")
	h := ts.Routes(true)

	browser := func(path string) *http.Request {
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr = "192.168.1.20:50000"
		r.Host = "192.168.1.10:5002"
		r.AddCookie(&http.Cookie{Name: "session", Value: "browser"})
		r.Header.Set("X-Requested-With", "XMLHttpRequest")
		return r
	}
	local := func(path string) *http.Request { return localRequest(ts, httptest.NewRequest("GET", path, nil)) }

	routes := []string{
		"/", "/login",
		"/api/status", "/api/config", "/api/st/hub",
		"/api/awake", "/api/battery", "/api/media",
		"/api/telegram/me", "/api/telegram/chats", "/api/telegram/state",
		"/api/logs", "/api/telemetry", "/api/wol-status", "/api/schedule",
		"/api/processes", "/api/diag/process",
	}
	for _, caller := range []struct {
		name string
		req  func(string) *http.Request
		// secretAt is the one route that may carry the secret.
		secretAt string
	}{
		{"browser", browser, ""},
		{"local app", local, "/api/config"},
	} {
		for _, path := range routes {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, caller.req(path))
			body := w.Body.String()
			if w.Code == http.StatusUnauthorized || w.Code == http.StatusForbidden && !strings.Contains(body, "local_only") {
				t.Errorf("%s GET %s: %d %s — the request did not get through", caller.name, path, w.Code, body)
			}
			if strings.Contains(body, botToken) || strings.Contains(body, "AAleakCheckToken") {
				t.Errorf("%s GET %s: the bot token is in the body: %s", caller.name, path, body)
			}
			if path != caller.secretAt && strings.Contains(body, pcSecret) {
				t.Errorf("%s GET %s: the secret is in the body: %s", caller.name, path, body)
			}
		}
	}

	// The shape that replaces it: secret_set, and secret only for the app.
	for _, c := range []struct {
		name   string
		req    *http.Request
		secret string
	}{
		{"browser", browser("/api/config"), ""},
		{"local app", local("/api/config"), pcSecret},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, c.req)
		var got struct {
			Secret    string `json:"secret"`
			SecretSet bool   `json:"secret_set"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("%s GET /api/config: %v %s", c.name, err, w.Body.String())
		}
		if got.Secret != c.secret || !got.SecretSet {
			t.Errorf("%s GET /api/config: secret=%q secret_set=%v, want %q true", c.name, got.Secret, got.SecretSet, c.secret)
		}
	}
}

// POST /api/config: the browser never had the secret, so an empty or
// missing one keeps it and "-" clears it, like the bot token (#196).
// Clearing it with remote access on is refused.
func TestConfigPostSecretRules(t *testing.T) {
	for _, c := range []struct {
		name, body string
		remote     bool
		code       int
		want       string
	}{
		{"omitted keeps", `{"port":5001}`, false, http.StatusOK, "old-secret"},
		{"empty keeps", `{"port":5001,"secret":""}`, false, http.StatusOK, "old-secret"},
		{"new replaces", `{"port":5001,"secret":"new-secret"}`, false, http.StatusOK, "new-secret"},
		{"dash clears", `{"port":5001,"secret":"-"}`, false, http.StatusOK, ""},
		{"empty keeps with remote", `{"port":5001,"secret":"","webui_remote":true}`, true, http.StatusOK, "old-secret"},
		{"dash refused with remote", `{"port":5001,"secret":"-","webui_remote":true}`, true, http.StatusBadRequest, "old-secret"},
	} {
		t.Run(c.name, func(t *testing.T) {
			ts := newTestServer(t, config.Config{Port: 5001, Secret: "old-secret", WebUIRemote: c.remote}.WithDefaults())
			r := localRequest(ts, httptest.NewRequest("POST", "/api/config", strings.NewReader(c.body)))
			w := httptest.NewRecorder()
			ts.Routes(false).ServeHTTP(w, r)
			if w.Code != c.code || ts.cfg.Secret != c.want {
				t.Errorf("%s: %d secret=%q, want %d %q (%s)", c.body, w.Code, ts.cfg.Secret, c.code, c.want, w.Body.String())
			}
		})
	}
}
