package webui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
	"github.com/Protomothis/smartthings-pc-control/service/status"
	"github.com/Protomothis/smartthings-pc-control/service/telemetry"
)

// getJSON sends one GET through the whole handler (Host check, apiAuth)
// with the browser login's session when cookie is set.
func getJSON(t *testing.T, ts *testServer, path string, cookie bool) (int, map[string]any) {
	t.Helper()
	ts.SetSessionToken("page-session")
	r := httptest.NewRequest("GET", "http://127.0.0.1:5002"+path, nil)
	if cookie {
		r.AddCookie(&http.Cookie{Name: "session", Value: "page-session"})
	}
	w := httptest.NewRecorder()
	ts.Handler(5002, true).ServeHTTP(w, r)
	var out map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// The usage graphs' readings (#193): only while telemetry is on, only what
// is newer than since, behind the login like every /api route.
func TestTelemetryAPI(t *testing.T) {
	ts := newTestServer(t, config.Config{Secret: "s", Telemetry: config.TelemetryConfig{Enabled: true}})
	base := time.UnixMilli(1_765_000_000_000)
	cpu := func(v float64) *float64 { return &v }
	var asked time.Time
	ts.d.TelemetryHistory = func(since time.Time) []telemetry.Sample {
		asked = since
		var out []telemetry.Sample
		for i := range 3 {
			at := base.Add(time.Duration(i) * 5 * time.Second)
			if at.After(since) {
				out = append(out, telemetry.Sample{At: at, Telemetry: status.Telemetry{CPUPercent: cpu(float64(10 * i)), MemPercent: cpu(41.5)}})
			}
		}
		return out
	}

	if code, _ := getJSON(t, ts, "/api/telemetry", false); code != http.StatusUnauthorized {
		t.Errorf("without a session = %d, want 401", code)
	}
	code, out := getJSON(t, ts, "/api/telemetry", true)
	samples, _ := out["samples"].([]any)
	if code != http.StatusOK || out["enabled"] != true || out["every_seconds"] != float64(5) || len(samples) != 3 {
		t.Fatalf("all = %d %v", code, out)
	}
	first := samples[0].(map[string]any)
	if first["at"] != float64(base.UnixMilli()) || first["cpu_percent"] != float64(0) || first["mem_percent"] != 41.5 || first["gpu_percent"] != nil {
		t.Errorf("first sample = %v", first)
	}
	_, out = getJSON(t, ts, "/api/telemetry?since=1765000000000", true)
	if s, _ := out["samples"].([]any); len(s) != 2 || !asked.Equal(base) {
		t.Errorf("since = %v (asked %v)", out, asked)
	}
	if code, _ := getJSON(t, ts, "/api/telemetry?since=soon", true); code != http.StatusBadRequest {
		t.Errorf("bad since = %d, want 400", code)
	}

	ts.cfg.Telemetry.Enabled = false
	_, out = getJSON(t, ts, "/api/telemetry", true)
	if s, ok := out["samples"].([]any); out["enabled"] != false || !ok || len(s) != 0 {
		t.Errorf("off = %v, want enabled false and samples []", out)
	}
}

// The status card names the platform and passes Deps.Features through;
// without Deps.Features (Windows) features is null and the page offers
// everything (#193).
func TestStatusCardPlatformAndFeatures(t *testing.T) {
	ts := newTestServer(t, config.Config{Secret: "s"})
	_, out := getJSON(t, ts, "/api/status", true)
	if out["platform"] == "" || out["features"] != nil || out["telemetry"] != false {
		t.Errorf("without Deps.Features: platform %v features %v telemetry %v", out["platform"], out["features"], out["telemetry"])
	}
	ts.d.Features = func() []string { return []string{"hibernate"} }
	ts.cfg.Telemetry.Enabled = true
	_, out = getJSON(t, ts, "/api/status", true)
	if f, _ := out["features"].([]any); len(f) != 1 || f[0] != "hibernate" || out["telemetry"] != true {
		t.Errorf("with Deps.Features: %v, telemetry %v", out["features"], out["telemetry"])
	}
}

// Deps.Logs replaces the log file (the Linux journal); its error reaches
// the page with no lines.
func TestLogsAPIUsesDepsLogs(t *testing.T) {
	ts := newTestServer(t, config.Config{Secret: "s"})
	ts.d.Logs = func(_ context.Context, n int) ([]string, error) {
		if n != logLines {
			t.Errorf("asked for %d lines", n)
		}
		return []string{"one", "two"}, nil
	}
	_, out := getJSON(t, ts, "/api/logs", true)
	if l, _ := out["lines"].([]any); out["source"] != "journal" || len(l) != 2 {
		t.Errorf("logs = %v", out)
	}
	ts.d.Logs = func(context.Context, int) ([]string, error) { return nil, errors.New("no journal") }
	_, out = getJSON(t, ts, "/api/logs", true)
	if l, ok := out["lines"].([]any); out["error"] != "no journal" || !ok || len(l) != 0 {
		t.Errorf("logs error = %v", out)
	}
}
