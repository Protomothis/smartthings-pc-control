package webui

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
)

// The browser's update channel select (#198): a secret login saves it
// through POST /api/config with the CSRF header, the page and GET show it
// back, the other settings and the secret are left alone, and an unknown
// value is stored as stable.
func TestUpdateChannelRoundTrip(t *testing.T) {
	const pcSecret = "pc-secret-channel-0123456789"
	ts := newTestServer(t, config.Config{Port: 5001, Secret: pcSecret, WebUIRemote: true, GraceSeconds: 60}.WithDefaults())
	ts.SetSessionToken("browser")
	h := ts.Routes(true)
	browser := func(method, path, body string, csrf bool) *httptest.ResponseRecorder {
		var rd io.Reader
		if body != "" {
			rd = strings.NewReader(body)
		}
		r := httptest.NewRequest(method, path, rd)
		r.RemoteAddr = "192.168.1.20:50000"
		r.Host = "192.168.1.10:5002"
		r.AddCookie(&http.Cookie{Name: "session", Value: "browser"})
		if csrf {
			r.Header.Set("X-Requested-With", "XMLHttpRequest")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	if w := browser("POST", "/api/config", `{"update_channel":"pre"}`, false); w.Code == http.StatusOK || ts.cfg.UpdateChannel != "stable" {
		t.Fatalf("POST without the CSRF header: %d, channel %q", w.Code, ts.cfg.UpdateChannel)
	}
	if w := browser("POST", "/api/config", `{"update_channel":"pre"}`, true); w.Code != http.StatusOK {
		t.Fatalf("POST: %d %s", w.Code, w.Body.String())
	}
	if ts.cfg.UpdateChannel != "pre" || ts.cfg.Secret != pcSecret || ts.cfg.GraceSeconds != 60 || !ts.cfg.WebUIRemote {
		t.Errorf("saved %+v", ts.cfg)
	}
	w := browser("GET", "/api/config", "", true)
	var got struct {
		UpdateChannel string `json:"update_channel"`
		Secret        string `json:"secret"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.UpdateChannel != "pre" || got.Secret != "" {
		t.Errorf("GET /api/config = %+v %v", got, err)
	}
	page := browser("GET", "/", "", false).Body.String()
	if !strings.Contains(page, `<option value="pre" data-i18n="chPre" selected>`) || strings.Contains(page, `data-i18n="chStable" selected`) {
		t.Errorf("the page does not select pre")
	}
	if strings.Contains(page, pcSecret) {
		t.Error("the page carries the secret")
	}
	if w := browser("POST", "/api/config", `{"update_channel":"nightly"}`, true); w.Code != http.StatusOK || ts.cfg.UpdateChannel != "stable" {
		t.Errorf("unknown channel: %d, stored %q", w.Code, ts.cfg.UpdateChannel)
	}
}
