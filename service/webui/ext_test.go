package webui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
)

// fakeExt is an add-on with one card that records what reached it.
type fakeExt struct {
	show    bool
	actions []ExtAction
	setups  []map[string]string
}

func (*fakeExt) ID() string { return "pve" }
func (f *fakeExt) View(lang string) (ExtView, bool) {
	return ExtView{Cards: []ExtCard{{ID: "guests", Tab: "control", Title: lang + " guests",
		Items: []ExtItem{{ID: "101", Name: "web", Actions: []ExtButton{{ID: "start", Label: "Start"}}}}}}}, f.show
}
func (f *fakeExt) Action(_ context.Context, _ string, a ExtAction) (string, error) {
	f.actions = append(f.actions, a)
	if a.Action == "shutdown" {
		return "", &ExtError{Status: http.StatusForbidden, Code: "forbidden", Message: "no VM.PowerMgmt"}
	}
	return "started", nil
}
func (f *fakeExt) Setup(_ context.Context, _ string, _ string, v map[string]string) (string, error) {
	f.setups = append(f.setups, v)
	return "saved", nil
}

// The add-on routes sit behind the same session, method and CSRF checks
// as every other /api route, reach only the add-on named, and pass its
// refusals on with their status and code.
func TestExtRoutes(t *testing.T) {
	ts := newTestServer(t, config.Config{Secret: "hunter2hunter2"})
	f := &fakeExt{show: true}
	ts.d.Extensions = []Extension{f}
	ts.SetSessionToken("tok")
	h := ts.Handler(5002, false)
	do := func(method, path, body string, login, csrf bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1:5002"+path, strings.NewReader(body))
		req.Host = "127.0.0.1:5002"
		if login {
			req.AddCookie(&http.Cookie{Name: "session", Value: "tok"})
		}
		if csrf {
			req.Header.Set("X-Requested-With", "XMLHttpRequest")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	cases := []struct {
		name, method, path, body string
		login, csrf              bool
		want                     int
	}{
		{"list needs a login", "GET", "/api/ext", "", false, false, http.StatusUnauthorized},
		{"action needs a login", "POST", "/api/ext/pve/action", `{"item":"101","action":"start"}`, false, true, http.StatusUnauthorized},
		{"action needs the CSRF header", "POST", "/api/ext/pve/action", `{"item":"101","action":"start"}`, true, false, http.StatusForbidden},
		{"setup needs the CSRF header", "POST", "/api/ext/pve/setup", `{"form":"token","values":{}}`, true, false, http.StatusForbidden},
		{"action is POST only", "GET", "/api/ext/pve/action", "", true, true, http.StatusMethodNotAllowed},
		{"unknown add-on", "POST", "/api/ext/nope/action", `{"action":"start"}`, true, true, http.StatusNotFound},
		{"no action", "POST", "/api/ext/pve/action", `{}`, true, true, http.StatusBadRequest},
		{"refusal keeps its status", "POST", "/api/ext/pve/action", `{"item":"101","action":"shutdown"}`, true, true, http.StatusForbidden},
		{"action", "POST", "/api/ext/pve/action", `{"item":"101","action":"start"}`, true, true, http.StatusOK},
		{"setup", "POST", "/api/ext/pve/setup", `{"form":"token","values":{"token_id":"a@pve!b"}}`, true, true, http.StatusOK},
		{"list", "GET", "/api/ext?lang=en", "", true, false, http.StatusOK},
		{"one", "GET", "/api/ext/pve", "", true, false, http.StatusOK},
	}
	for _, c := range cases {
		if rec := do(c.method, c.path, c.body, c.login, c.csrf); rec.Code != c.want {
			t.Errorf("%s: %d, want %d (%s)", c.name, rec.Code, c.want, rec.Body.String())
		}
	}
	if len(f.actions) != 2 || f.actions[1].Item != "101" || f.actions[1].Action != "start" {
		t.Errorf("actions reaching the add-on: %+v", f.actions)
	}
	if len(f.setups) != 1 || f.setups[0]["token_id"] != "a@pve!b" {
		t.Errorf("setups: %v", f.setups)
	}

	var list struct {
		Extensions []ExtView `json:"extensions"`
	}
	if err := json.Unmarshal(do("GET", "/api/ext?lang=en", "", true, false).Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Extensions) != 1 || list.Extensions[0].ID != "pve" || list.Extensions[0].Cards[0].Title != "en guests" {
		t.Errorf("list = %+v", list)
	}
	if rec := do("POST", "/api/ext/pve/action", `{"item":"101","action":"shutdown"}`, true, true); !strings.Contains(rec.Body.String(), `"error":"forbidden"`) {
		t.Errorf("refusal body %s", rec.Body.String())
	}

	// Nothing to show (Proxmox VE absent): an empty list, and 404 for it.
	f.show = false
	if rec := do("GET", "/api/ext", "", true, false); !strings.Contains(rec.Body.String(), `"extensions":[]`) {
		t.Errorf("hidden add-on listed: %s", rec.Body.String())
	}
	if rec := do("GET", "/api/ext/pve", "", true, false); rec.Code != http.StatusNotFound {
		t.Errorf("hidden add-on view: %d", rec.Code)
	}
}
