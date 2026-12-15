package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
)

// webCall sends one logged-in GET to the agent's WebUI.
func webCall(t *testing.T, a *agent, path string) map[string]any {
	t.Helper()
	a.web.SetSessionToken("web-session")
	r := httptest.NewRequest("GET", "http://127.0.0.1:5002"+path, nil)
	r.AddCookie(&http.Cookie{Name: "session", Value: "web-session"})
	w := httptest.NewRecorder()
	a.web.LoopbackHandler(5002).ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s = %d %s", path, w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// journalctl runs with a fixed argument list for this unit only: no shell,
// nothing from the request (#193).
func TestJournalArgs(t *testing.T) {
	got := journalArgs(100)
	want := []string{"journalctl", "--unit", "smartthings-pc-control.service", "--lines", "100",
		"--output", "short-iso", "--no-pager", "--quiet"}
	if !slices.Equal(got, want) {
		t.Errorf("journalArgs = %q", got)
	}
}

// /api/logs on Linux is the unit's journal: the newest lines, markers and
// blanks dropped, and an error the page can show when nothing is readable.
func TestWebUILogsReadTheJournal(t *testing.T) {
	plat := newFakePlatform()
	plat.journal = "-- Boot 1234 --\n2026-12-15T09:00:00+0900 pve smartthings-pc-control[1]: started\n\n2026-12-15T09:00:05+0900 pve smartthings-pc-control[1]: hub 10.0.0.20\n"
	a := newTestAgent(t, plat, config.Config{})

	out := webCall(t, a, "/api/logs")
	lines, _ := out["lines"].([]any)
	if out["source"] != "journal" || len(lines) != 2 || !strings.HasSuffix(lines[1].(string), "hub 10.0.0.20") || out["error"] != nil {
		t.Errorf("logs = %v", out)
	}
	if plat.journalLines != 100 {
		t.Errorf("asked journalctl for %d lines", plat.journalLines)
	}

	plat.journal = "" // the --user drop-in without the systemd-journal group
	if out := webCall(t, a, "/api/logs"); out["error"] == nil || len(out["lines"].([]any)) != 0 {
		t.Errorf("empty journal = %v, want an error and no lines", out)
	}
	plat.journalErr = errors.New("journalctl: executable file not found")
	if out := webCall(t, a, "/api/logs"); !strings.Contains(out["error"].(string), "not found") {
		t.Errorf("journalctl missing = %v", out)
	}
}

func TestSplitJournalKeepsTheNewest(t *testing.T) {
	got := splitJournal([]byte("a\r\nb\n-- No entries --\nc\n"), 2)
	if !slices.Equal(got, []string{"b", "c"}) {
		t.Errorf("splitJournal = %q", got)
	}
}

// The page's status carries the same platform and features as /st/v1, so
// it hides what the driver hides (#193): on a server without a graphical
// session and without suspend, only hibernate is listed.
func TestWebUIStatusFeaturesMatchTheDriver(t *testing.T) {
	plat := newFakePlatform() // no suspend, hibernate allowed, no session
	a := newTestAgent(t, plat, config.Config{})
	out := webCall(t, a, "/api/status")
	if f, _ := out["features"].([]any); out["platform"] == "" || len(f) != 1 || f[0] != "hibernate" {
		t.Errorf("status platform %v features %v, want [hibernate]", out["platform"], out["features"])
	}
	plat.setSession(desktopSession())
	out = webCall(t, a, "/api/status")
	if f, _ := out["features"].([]any); !slices.Contains(f, any("lock")) {
		t.Errorf("with a desktop session features = %v, want lock", f)
	}
}
